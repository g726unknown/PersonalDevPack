package observer

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"strings"
)

// defaultOSReleasePath 是 freedesktop os-release 的规范位置，
// SystemInfo 以它作为生产路径。
// readOSRelease 按参数取路径而不是写死，测试才能用不存在的
// 路径单独打读路径（解析规则另由 parseOSRelease + testdata 验证）。
const defaultOSReleasePath = "/etc/os-release"

// PackageManagerInfo 是检测到的原生后端事实。
// Name 为空表示没有受支持后端；Available=false 是合法状态：
// 没有包管理器的机器上 system_info 仍要能回答其余问题。
type PackageManagerInfo struct {
	Name      string // 后端 id："pacman" / "apt" / "dnf"；无后端时为空
	Version   string // 后端 --version 的版本横幅
	Available bool
}

// SystemInfo 是 pdp_system_info 的全部观察性事实。
// 信封里的 paths.state_dir 与 capabilities[] 不在其中：
// 它们来自装配层（main 解析 PDP_HOME、注册工具），
// 不是观察来的——观察者只报事实。
type SystemInfo struct {
	OSID           string // os-release 的 ID: "arch"
	OSPrettyName   string // PRETTY_NAME: "Arch Linux"
	OSVersionID    string // VERSION_ID；滚动发行版为空——空是事实，不是错误
	Kernel         string // uname -r
	Arch           string // uname -m
	UserName       string
	Home           string
	PackageManager PackageManagerInfo
	Warnings       []string // 检测过程需要解释时非空（回退探测、多后端歧义）
}

// SystemInfo 组合四条取数路线：
//
//	os-release → 读文件 + 纯解析，不起子进程（比跑命令少一个依赖）
//	detectManager → 按 ID/ID_LIKE 选后端，Probe 确认可用性（如 pacman --version）
//	uname -r / uname -m → 走 Execer
//	os/user.Current → stdlib 直调，不注入
//
// os/user 不注入是刻意的：为它造假实现属于“为可测而可测”——
// stdlib 稳定、单一事实源。代价要诚实记录：组合层因此无法
// 完全 stub 测试，OS 与用户字段的测试断言放宽为非空，
// 完整验收靠真机探针。
func (o *Observer) SystemInfo(ctx context.Context) (SystemInfo, error) {
	raw, err := readOSRelease(o.osReleasePath)
	if err != nil {
		return SystemInfo{}, err
	}
	return o.systemInfo(ctx, raw)
}

// systemInfo 从已读入的 os-release 组装系统事实。
// 拆出参数是为了让检测能在测试里用假 os-release：生产路径恒为
// defaultOSReleasePath，测试不能、也不该改真实机器的发行版身份。
func (o *Observer) systemInfo(ctx context.Context, osRelease []byte) (SystemInfo, error) {
	id, _, pretty, versionID := parseOSRelease(osRelease)

	// 不合并成 uname -rm：单字段输出没有解析歧义，
	// 也不依赖对“flag 顺序如何影响输出顺序”的记忆。
	krOut, _, err := o.exec.Run(ctx, "uname", "-r")
	if err != nil {
		return SystemInfo{}, fmt.Errorf("uname -r: %w", err)
	}
	kmOut, _, err := o.exec.Run(ctx, "uname", "-m")
	if err != nil {
		return SystemInfo{}, fmt.Errorf("uname -m: %w", err)
	}

	sel, err := detectManager(ctx, o.exec, osRelease)
	if err != nil {
		return SystemInfo{}, err
	}
	pm := PackageManagerInfo{Version: sel.Version, Available: sel.Available}
	var warnings []string
	if sel.Manager != nil {
		pm.Name = sel.Manager.ID()
	}
	if sel.Warning != "" {
		warnings = []string{sel.Warning}
	}

	u, err := user.Current()
	if err != nil {
		return SystemInfo{}, fmt.Errorf("current user: %w", err)
	}

	return SystemInfo{
		OSID:           id,
		OSPrettyName:   pretty,
		OSVersionID:    versionID,
		Kernel:         strings.TrimSpace(string(krOut)),
		Arch:           strings.TrimSpace(string(kmOut)),
		UserName:       u.Username,
		Home:           u.HomeDir,
		PackageManager: pm,
		Warnings:       warnings,
	}, nil
}

// readOSRelease 读取 path 的 os-release 内容。
// 文件缺失必须报错：目标环境恒有此文件，静默降级会让 system_info
// 的输出看起来正常、其实缺了核心事实。
func readOSRelease(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return raw, nil
}

// parseOSRelease 解析 freedesktop KEY=VALUE 格式，纯函数、零 IO：
// 按行拆、首个 = 分割（值里可以有 =）、剥离首尾引号；
// # 注释行与无 = 的畸形行忽略。
// ID_LIKE 保留原串（检测层按空格拆成家族集合）。
func parseOSRelease(raw []byte) (id, idLike, pretty, versionID string) {
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "ID":
			id = unquote(val)
		case "ID_LIKE":
			idLike = unquote(val)
		case "PRETTY_NAME":
			pretty = unquote(val)
		case "VERSION_ID":
			versionID = unquote(val)
		}
	}
	return id, idLike, pretty, versionID
}

// unquote 剥离 os-release 规范允许的首尾双引号（恰好一对）。
func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}

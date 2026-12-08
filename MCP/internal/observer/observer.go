package observer

import "context"

// Execer 是命令执行的抽象：生产用 OSExecer（os/exec），测试用假实现。
//
// Run 把 stderr 一并交出，是因为退出码语义不够用：
// pacman -Q 遇到有包未找到时退出码是 1——这个 1 不是故障，
// 必须靠 stderr 内容区分“部分未安装”与真实错误，
// 二值 err 装不下这个信息。
type Execer interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

// Observer 持有一个 Execer，所有查询经由它执行命令。
type Observer struct {
	exec          Execer
	osReleasePath string // 生产固定 /etc/os-release；测试与容器场景可注入
}

// New 返回使用 ex 执行命令的 Observer；发行版身份读 /etc/os-release。
func New(ex Execer) *Observer {
	return &Observer{exec: ex, osReleasePath: defaultOSReleasePath}
}

// NewWithOSRelease 返回使用 path 作为发行版身份的 Observer。
// 生产装配用 New；测试与容器回归用这个，让“宿主发行版”与
// “被测发行版”分离——Ubuntu runner 不能代表 archlinux 容器。
func NewWithOSRelease(ex Execer, path string) *Observer {
	return &Observer{exec: ex, osReleasePath: path}
}

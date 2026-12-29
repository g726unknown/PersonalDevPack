# Personal DevPack（PDP）

**简体中文** | [English](README.en.md)

PDP 是一个本地的 **MCP server**，让现有 agent 帮你维护 Linux 开发环境：记录想保留的软件、确认哪些配置值得备份、创建配置快照，并在迁移或文件丢失时提供恢复所需的清单与校验信息。

它通过 stdio 接入 opencode、Claude CLI 等 MCP 客户端，在运行时检测本机的原生包管理器：**pacman**（Arch 系）、**apt**（Debian/Ubuntu 系）、**dnf**（Fedora/RHEL 系）。所有数据都保存在本地的可读 JSON 和普通目录中，不需要数据库或远端服务。

建议直接将项目链接或这份 README 发给 LLM 协助安装。

## 两个例子

### 例 1：先让 agent 拟一份清单

你对 agent 说：

> 检查本机环境，列一份建议加入 PDP 的备份清单。

agent 通常会这样走：

1. `pdp_system_info` 读取发行版和本机检测到的包管理器；
2. 把候选软件交给 `pdp_package_query` 批量核对安装状态和来源；
3. 用 `pdp_path_inspect` 取证候选配置目录（只看元数据，不读文件内容）；
4. 把“软件 + 配置位置 + 理由”的清单拿给你过目，等你逐项确认后才 `pdp_list_add`。

PDP 不会自己扫出整机软件：候选来自 agent 对环境的了解，最终只有你确认过的条目才进清单。

### 例 2：备份一个软件的配置

你对 agent 说：

> 把 ghostty 记进清单，并备份它的配置。

agent 可以通过 PDP 完成：

1. `pdp_list_add` 记录 ghostty 的版本、来源和保留意图；
2. agent 先推测配置文件位置，再使用 `pdp_path_inspect` 检查 `~/.config/ghostty` 的元数据，不用 agent 自带工具读取文件内容；
3. 与你确认范围后，用 `pdp_scope_set` 保存备份路径和理由；
4. `pdp_backup_sync` 先预览变化，再创建真实快照。

问 “上次备份后有东西变过吗”，agent 使用同一个工具的 dry_run 就能回答，不必自己拼接文件比较流程。

## 全部能力

| 工具 | 用途 |
|---|---|
| `pdp_system_info` | 查看系统、架构、检测到的本机包管理器、当前用户和 PDP 状态目录 |
| `pdp_package_query` | 经本机包管理器批量查询安装状态、版本与来源（pacman 的 foreign 包标为 AUR）；只查系统，不改清单 |
| `pdp_list_add` | 添加或更新一个保留条目；未安装的软件也可记录；重新添加可恢复软删除条目 |
| `pdp_list_remove` | 软删除清单条目，保留历史和备份范围；不会卸载软件 |
| `pdp_list_check` | 逐项比较清单记录与系统实际版本、来源和安装状态；只读，不自动改清单 |
| `pdp_list_show` | 查看活动条目、分类统计、备份范围和清单 revision |
| `pdp_path_inspect` | 检查候选路径的存在性、类型、权限、目录第一层条目和敏感标记；只读元数据 |
| `pdp_scope_set` | 保存某个软件的备份范围：包含、排除或明确不备份；每项决定必须带理由 |
| `pdp_backup_verify` | 只读核验快照里的文件、目录权限与链接目标，无需原机器 |
| `pdp_backup_sync` | 按已确认范围创建快照；`dry_run` 预览新增、修改和删除，不写文件 |

PDP 只维护你明确指定的软件，不会自动扫描整台机器。记录软件不等于自动备份其配置，备份范围需要单独决定。

## 支持的发行版

| 后端 | 覆盖发行版 |
|---|---|
| `pacman` | Arch Linux、Manjaro、EndeavourOS、CachyOS、Garuda 等 Arch 系 |
| `apt` | Debian、Ubuntu、Linux Mint、Pop!_OS、Kali、Raspberry Pi OS 等 Debian 系 |
| `dnf` | Fedora、RHEL、CentOS Stream、Rocky、AlmaLinux、Nobara 等 Fedora/RHEL 系 |

后端由 `/etc/os-release` 的 `ID` / `ID_LIKE` 在运行时检测，一台机器只使用一个原生后端。没有受支持的包管理器时，系统查询、清单核对与记录会返回明确错误；配置范围与备份能力不受影响。

PDP 不做跨发行版包名映射：换发行版后包名可能不同，由 agent 用 `pdp_package_query` 核对、与你商量替代，并如实报告。`rpm-ostree`（Silverblue/Kinoite）、NixOS、Gentoo 等形态不同的系统不在当前支持范围。

## 备份范围与快照

- **包含与排除**：路径使用绝对路径或 `~/` 前缀。不能选择整个 Home、系统根目录或与 `PDP_HOME` 重叠的路径。`exclude` 必须位于某个 `include` 内，每条路径都保存理由和决定时间。
- **三种状态**：未设置范围表示“尚未讨论”，备份时会提醒；`include: false` 表示明确不备份；`include: true` 才进入快照。
- **变化检测**：`dry_run` 报告相比旧快照的 `added`、`modified`、`deleted` 和警告，可用于日常检查。
- 预览也会按 manifest 检查现有快照。文件权限、链接目标或断链状态变化会计入 `modified`。快照核验异常单列在 `verification_errors`。
- 显式源文件缺失或复制失败会返回 `partial`，不提交新快照。清单缺失或为空时拒绝真实同步。如需清空已有快照，先用 `dry_run` 预览，确认删除后把 `previous_snapshot_id` 作为 `empty_base_id` 传入。
- **单快照**：每次成功的真实同步替换上一份快照；新快照完整构建后才替换，失败或中断不破坏旧快照。
- **忠实复制**：目录递归复制并减去排除项，保留空目录和权限；symlink 按链接保存，不跟随目标内容。
- **可核对账本**：`manifest.json` 记录每个文件的原路径、大小、权限、mtime、SHA-256、链接信息和来源清单 revision。
- **敏感命中会报告**：SSH 私钥、`.pem`、`.netrc`、`.pgpass`、AWS credentials 等命中内置底线时会被标记；范围内非显式点名的命中会进入 `floor_included[]`，由你决定保留或排除。

快照只按 **机器 → PDP 备份** 的方向同步，不会写回机器配置。快照是本地普通文件，不加密，也不保留历史版本。

## 恢复与迁移

PDP 不提供自动安装或覆盖配置的恢复工具。恢复由 agent 按 `pdp://guide` 中的流程，使用宿主 shell 和审批界面执行：

1. 将整个 `PDP_HOME` 带到新机器，先用 `pdp_backup_verify` 核验快照。若失败，先处理异常，避免覆盖旧备份。
2. 用 `pdp_system_info` 确认目标机后端，用 `pdp_package_query` 核对安装状态。旧机的 `source` 仅供参考。未安装的软件还需核对目标仓库是否提供。
3. 先只读预演，列出安装计划、配置写入、冲突和手工事项，等用户确认。
4. 对已核实的包按目标机后端选择 `sudo pacman -S`、`sudo apt install` 或 `sudo dnf install`。AUR、手动来源或包名不明确的条目单独处理。
5. 用 `cp -a` 逐项恢复获批的配置。用 `sha256sum` 对照 manifest，另行核对权限和链接目标，报告恢复、跳过和失败的项目。

范围路径推荐使用 `~`，同名用户迁移最方便；更换用户名或保存过绝对路径时，需要检查目标路径和快照中的旧路径。

## MCP 资源

| URI | 内容 |
|---|---|
| `pdp://state/inventory` | 原始清单 JSON，包含软删除条目和范围存档 |
| `pdp://system/profile` | 系统概览 JSON，与 `pdp_system_info` 同源 |
| `pdp://backup/manifest` | 当前快照的完整文件账本；首次备份前不存在 |
| `pdp://guide` | 给 agent 的能力地图、标准操作流程和恢复流程 |

资源在每次读取时返回当前状态，不支持订阅推送。不支持资源的客户端仍可通过对应工具读取清单和系统信息。

## 数据存储

状态目录按以下优先级确定：

1. `PDP_HOME`；
2. `$XDG_DATA_HOME/pdp`；
3. `~/.local/share/pdp`。

默认布局：

```text
~/.local/share/pdp/
├── list.json                  # 软件清单、备份范围、理由和 revision
└── backups/
    └── <快照 ID>/
        ├── manifest.json      # 文件清单、SHA-256 和快照元数据
        └── home/...           # 按原绝对路径组织的镜像目录树
```

例如，`/home/alice/.config/ghostty/config.ghostty` 会保存在：

```text
PDP_HOME/backups/<快照 ID>/home/alice/.config/ghostty/config.ghostty
```

整个 `PDP_HOME` 可以直接拷贝用于迁移，也可以用编辑器检查其中的 JSON 和快照文件。

## 安全边界

- PDP 只写 `list.json` 和 `PDP_HOME/backups/`，不安装、卸载或升级软件，不修改机器配置。
- `pdp_path_inspect` 永不读取文件内容；备份时的文件字节只用于复制和哈希，不进入 PDP 的工具结果或日志。
- 删除清单条目是软删除；备份范围决定保留理由和时间戳，方便审查和修改。
- 不备份整个系统或 Home，不做多机器双向同步，不内置远端存储、定时同步、压缩加密或自动恢复。

宿主 agent 自带的 shell/read 能力不受 PDP 控制；恢复等系统修改仍应经过宿主审批和用户确认。

## 构建与接入

建议直接将项目链接或这份 README 发给 LLM 协助安装。

需要 Go 1.27 或兼容版本。在仓库根目录执行：

```bash
cd MCP
go build -o pdp ./cmd/pdp
install -Dm755 pdp ~/.local/bin/pdp
```

PDP 没有交互式 CLI，由 MCP 客户端通过 stdio 启动。

按使用的客户端选择注册命令。

**Codex**

```bash
codex mcp add pdp -- "$HOME/.local/bin/pdp"
codex mcp get pdp
```

**OpenCode v2**

```bash
opencode mcp add --global pdp -- "$HOME/.local/bin/pdp"
opencode mcp list
```

手动编辑时，将 PDP 放在 [OpenCode v2 的 `mcp.servers.pdp`](https://opencode.ai/docs/mcp-servers/) 下。

Claude CLI：

```bash
claude mcp add pdp -- "$HOME/.local/bin/pdp"
```

替换为实际二进制路径。更新二进制后，需要让客户端重新启动 PDP 进程。

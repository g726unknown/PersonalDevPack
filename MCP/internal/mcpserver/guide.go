package mcpserver

// guideMarkdown 是资源 pdp://guide 的内容：
// 给 agent 的使用说明，只描述已实现的能力。
const guideMarkdown = `# PDP 使用指南

## PDP 是什么

PDP 帮你维护本机开发环境的软件清单（list.json）：记录想保留哪些软件、
核对清单与系统是否一致、查看与移除条目，并存档每个软件的备份范围判断，
把判断快照成真实备份。恢复不走 PDP 工具——照"在新系统恢复"一节
用宿主 shell 执行，PDP 提供账本与核对。

包管理器在运行时检测：pacman（Arch 系）、apt（Debian/Ubuntu 系）、
dnf（Fedora/RHEL 系）；一台机器只用一个原生后端。

## 能力地图

状态类问题先想到 PDP 的工具——它们是权威通道；
不要用自己的 shell 从原始文件拼答案。

| 用户会问 | 你的工具 |
|---|---|
| 我的清单里有什么 | pdp_list_show |
| 清单和系统一致吗、软件变没变 | pdp_list_check |
| 某包装没装、什么版本、哪来的 | pdp_package_query |
| 备份范围怎么定、这目录里有什么 | pdp_path_inspect → pdp_scope_set |
| 备份之后有东西变过吗 | pdp_backup_sync（dry_run 就是干这个的） |
| 快照里的文件是否完好 | pdp_backup_verify（无需原始配置） |
| 备份里到底存了哪些文件 | 资源 pdp://backup/manifest |
| 文件丢了 / 换新机器 | 见"在新系统恢复"一节 |

## 标准流程

1. 调 pdp_system_info 了解环境（发行版、本机检测到的包管理器是否可用）。
2. 用户提到想保留的软件时，调 pdp_list_add 记录
   （需要先 pdp_list_show 读一次清单拿 base_revision）。
3. 怀疑清单与系统脱节时，调 pdp_list_check 比对事实。
4. 用户不再需要某软件时，调 pdp_list_remove 软删除。

## 备份范围判断（阶段二）

用户想备份某软件的配置时，按三步走：

1. 调 pdp_path_inspect 探查候选路径的元数据（存在性、类型、
   目录第一层采样、敏感底线标记）。它**永不读取文件内容**——
   这是 PDP 的证据通道，优于你自己的 shell/read，
   秘密因此不进入模型上下文。
2. 与用户讨论范围。采样里的 sensitive_floor / sensitive_entries
   是讨论的起点（私钥、.pem 之类永不该静默进入备份）；
   探查失败的条目要如实转告用户。
3. 达成一致后调 pdp_scope_set 存档：每条路径必填 reason，
   exclude 必须落在某个 include 之下，include=false 需要顶层
   reason 且不带路径。decided_at 自动写入。调用前先告诉用户
   将记录什么。只用绝对路径或 ~/ 开头的路径。不要选整个 Home、
   文件系统根目录或与 PDP_HOME 重叠的路径。

## 自行决断与询问的分界

PDP 让自主变安全：每个判断都带理由和 decided_at 存档，且一切
可逆——重调 pdp_scope_set 即改主意，软删除可撤销。所以：

- **自行决断并报告**：软件的标准配置目录（如 ~/.config/<pkg>）、
  分类、例行的清单核对。
- **先问再存档**：排除任何看起来私密或含密的东西、include=false
  这个判断本身、元数据无法确定含义的路径。
- **主动开口**：用户说"备份 X"时，同一轮对话里就该把配置范围的
  问题提出来——path_inspect 探查 ~/.config/<x>、提出带理由的
  范围、确认隐私敏感的部分、然后存档，而不是等用户来问。

无论自行决断还是先问，写前告知始终生效：自主省去的是"要不要做"
的问询，不省"我要写了"的告知。

## 备份同步（阶段三）

1. 新范围第一次真跑之前，先 pdp_backup_sync 的 dry_run 预览
   将发生的 diff——不写任何文件。
2. pdp_backup_sync 把存档范围快照到 PDP_HOME/backups
   （单快照，每次顶掉上一份；方向固定：机器 → 备份，
   永不写机器侧）。pdp_list_show 里没有 config 的条目
   会在 warnings 里点名——那是"该和用户谈谈范围"的信号。
3. 结果里 floor_included[] 点名的底线命中要如实转告用户，
   由用户决断：保留即视为接受，或 pdp_scope_set 补一条
   exclude 后再 sync。skipped_error 与 warnings 一并转达。
4. 预览会核对旧快照。verification_errors 表示快照与账本不符。
   若返回 partial，先处理原因。显式源路径缺失或复制失败时不会发布新快照，
   此时 diff 也不完整。需要移除显式路径时先与用户核对并修改存档。
5. 如果即将清空已有快照，向用户展示删除数及 previous_snapshot_id。
   用户明确同意后才能将这个 ID 作为 empty_base_id 重试。旧 ID 无效。
   清单丢失时先找回清单。

## 在新系统恢复

1. 将旧机的 PDP_HOME 整目录拷入新机。先用 pdp_backup_verify 检查快照，
   再读 pdp://backup/manifest。核验失败时停止恢复并报告异常，切勿先同步。
2. 调 pdp_system_info 确认目标机后端。用 pdp_list_show 和 pdp_package_query
   盘点已有软件。旧机 source 仅供参考，未安装不代表目标仓库没有该包。
   另行核对仓库与包名，aur/manual、来源不明或无法确认的条目列为手工事项。
3. 先做只读预演，列出拟安装软件、将写入的路径、冲突、跳过项与手工事项。
   按 manifest 里的旧绝对路径查找镜像，将目标映射到新用户目录。
   已存在的文件和链接（含断链）均要检查，不静默覆盖。等待用户确认。
4. 获批后用宿主 shell 和目标机的包管理器安装已核实的包
   （sudo pacman -S、sudo apt install 或 sudo dnf install）。
   用 cp -a 从快照逐项恢复已确认的配置，不把内容输出到对话。
5. 对照 manifest 的 sha256、权限和链接目标核验恢复结果。报告成功、
   跳过、失败和手工事项，重试前再次检查目标状态。

## 写操作边界

pdp_list_add / pdp_list_remove / pdp_scope_set 只修改 PDP 自己的
list.json，不安装、不卸载、不读取或修改任何系统文件。
执行前向用户说明将写入什么。

## 数据位置

清单落在 PDP_HOME/list.json（默认 ~/.local/share/pdp/list.json），
纯文本 JSON，可随时手动查看与检查。
`

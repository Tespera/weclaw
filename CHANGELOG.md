# Changelog

本仓库自 v0.9.0 起独立维护，不再跟随 [fastclaw-ai/weclaw](https://github.com/fastclaw-ai/weclaw)。更早的版本见上游。

## v0.11.0 — 2026-12-08

### 新增
- Claude 额度预热：在配置的时间（如每天 09:00）用 haiku 发一句 Hi，让订阅的 5 小时额度窗口从那时开始算，到点重置。调用关掉 CLAUDE.md、插件、Skill、hooks、MCP 和内置工具，约 800 个输入 token。配置项 `warmup`（`times` / `timezone` / `model` / `command` / `enabled`），每分钟重读，改完不用重启；Mac 睡眠错过时 30 分钟内补发，失败每 5 分钟重试

## v0.10.1 — 2026-11-21

### 新增
- `/renew`：随时手动续期微信推送窗口，回一句"已续上……（到几点）"，不转给 AI，也不会被当成 Agent 名。之前只有回复到期提醒时才能这样续期，平时发"1"会交给 AI

## v0.10.0 — 2026-11-21

### 修复
- 主动推送（`weclaw send`、HTTP API）经常报 `ret=-2 errmsg=prepare failed`，而且不止"超过 24 小时"一种情况。对照 6 周的收发记录查清：① 距用户上次给机器人发消息超过约 24 小时，必被拒；② 用户不回复时连发约 10 条后被拒；③ 24 小时内也偶发被拒——主动推送一直不带 context token（bridge 只把它存在内存里，独立进程拿不到）；④ 网络抖动（DNS 失败、连接被重置、EOF）时一次失败就放弃，看起来和被拒一样。现在 bridge 把每条入站消息的 context token 落盘（`~/.weclaw/state/`），主动推送带上它，被拒时再不带令牌试一次；发送遇到网络错误在约 40 秒内自动重试
- 被拒或网络不通的消息不再丢失：存进待发箱（本地附件复制一份，不怕临时目录被清），用户下次发消息时先补发（多条文字合并成一条，带原始时间），网络恢复且窗口还开着时后台每 5 分钟补发；同一条重复提交只存一份，7 天后丢弃。bridge 自己的回复发送失败也进待发箱
- `weclaw send` 出错时会把整段命令帮助一起打印出来，淹没真正的错误；现在只输出一句中文原因（被拒还是网络、距上次消息多久、是否已进待发箱），退出码区分：3 被拒、4 网络、1 其他。HTTP API 返回 503 和 `status`/`reason`

### 新增
- 窗口到期提醒：用户上次发消息约 20 小时后（窗口关闭前约 4 小时），机器人提醒回一句；落在免打扰时段（默认 23:00–08:00，北京时间）就提前到前一晚 22:30，每个窗口最多提醒一次。提醒发出后，用户回复的 4 个字以内短消息只用来续期并回一句"已续上"，不会转给 AI。配置项 `reminder`（`enabled` / `timezone` / `quiet_hours`）
- 给 Agent 的微信会话说明里加了一句：send 退出码 3/4 表示已进待发箱，不要反复重发

## v0.9.9 — 2026-11-04

### 修复
- 微信里发文件，Agent 收不到：文件消息在入口就被当成"非文本"丢掉，日志只记一行 skipping。现在图片、文件、视频统一下载到 `~/.weclaw/workspace/inbox/<日期>/`，先回"已收到……接着说说要我做什么"（连发多个合并成一条），再随用户下一条消息把本地路径交给 Agent；超过 200 MB、下载或保存失败都会明确告诉用户。图片不再自动以"请描述这张图片"发给 Agent，和文件一样等用户说明意图
- 报错里出现 `[session/create] ... phase=register` 这类无关内容：ACP 请求失败时，用 Agent stderr 的"最后一行"覆盖了真实错误，而那一行常是几分钟前的调试输出。现在以 Agent 返回的错误为准，stderr 只收真正的错误行、作为补充
- 语音没转出文字、表情等不支持的消息不再静默丢弃，会回复说明

### 改进
- 报错改为中文说明：网络中断、额度用完（附恢复时间，如"16:10 恢复"）、限流、服务器繁忙/出错、登录失效、会话过长、模型不可用、Agent 未启动/进程退出、空回复（按拒答/截断/取消区分）等；无法识别的报错保留精简后的原因。原始报错照旧写日志
- 默认 Agent 未启动时不再回显 `[echo] 原文`，改为提示重启 weclaw；`/cwd`、切换 Agent、链接保存等失败提示改为中文

## v0.9.8 — 2026-10-07

### 修复
- 回复生成到一半时 weclaw 重启（更新、`weclaw restart`，包括在微信里让 Agent 执行），这条回复会悄无声息地丢掉：Agent 这一轮被取消，连报错都发不出去，用户只看到没反应。现在停止时记下被打断的聊天（`~/.weclaw/interrupted.json`），新实例启动后给每个聊天发一条"weclaw 已重启（版本）……需要的话请重新发送"，发完即删；超过一天的记录不再提示，保存的 context token 失效时改为普通发送

## v0.9.7 — 2026-10-06

### 修复
- 更新 weclaw（`make install` / `weclaw update`）后重启，新进程总被系统杀掉一次，微信要断约 10 秒才恢复：launchd 把启动约束绑在任务首次拉起时的二进制上，重编译后签名变了，`launchctl kickstart -k` 拉起的新二进制被判为违反启动约束（`OS_REASON_CODESIGNING`），要等 launchd 10 秒后重试。现在 `weclaw restart` 改为重新注册任务（bootout 后 bootstrap），新二进制一次拉起
- 从服务内部执行 `weclaw restart`（比如在微信里让 Agent 跑 `weclaw update`）时，bootout 会先杀掉发起者，任务卸载后就没人重新注册。这种情况改由脱离会话的后台进程完成重载，输出写入服务日志

## v0.9.6 — 2026-10-06

### 修复
- `/new`、`/clear`、`/cwd` 换会话后，旧会话的 Claude Code 进程一直留在后台（每个几百 MB），直到 weclaw 重启才释放：weclaw 只丢掉了本地映射，从没通知 claude-agent-acp 关闭旧会话。现在换会话时发 `session/close` 结束旧进程；旧会话上还有回复在生成时，等它回完再关，不打断。仅在 Agent 声明支持 `sessionCapabilities.close` 时发送
- 停止 weclaw 时直接强杀 Agent 进程，claude-agent-acp 来不及关闭各会话。现在先关闭 stdin 让它自行清理退出，5 秒内没退出再强杀

## v0.9.5 — 2026-10-01

### 修复
- 同一聊天的上一条还没回完时再发消息，两条都会报 `agent returned empty response`：两个请求共用一个会话的回复通道，后一条覆盖了前一条，前一条结束时又把它删掉。现在同一会话的消息排队依次处理，每条各自拿到回复
- 同一聊天的几条消息同时到达会各建一个会话；首个会话还在创建时发 `/new`，随后的消息仍落进旧会话。现在同一聊天的建会话与 `/new` 串行执行
- 空回复报错附带 `stopReason`，便于排查
- Agent 回复里写 `[旺柴]` 这类微信表情代码，微信只显示成文字。会话说明里告诉 Agent 改用 Unicode emoji

### 新增
- `/new <消息>`（及 `/clear <消息>`）：新建会话后直接把消息发给新会话。此前整句会原样发给旧会话

### 文档
- 公开发布到 GitHub（Tespera/weclaw）：README 改为英文（`README.md`）+ 中文（`README_CN.md`），新增与上游的差异对照和迁移步骤

## v0.9.4 — 2026-09-30

### 修复
- ACP Agent 的 `system_prompt` 配置此前被读取但从未使用，现在追加到会话系统提示

### 新增
- 每个 ACP 会话自动附带微信会话说明（用户微信 ID、用 `weclaw send --media` 发本地文件），Agent 不再临时起 HTTP 服务来发文件

## v0.9.3 — 2026-09-30

### 新增
- `weclaw send --media` 支持本地路径（任意文件类型；`~`、相对路径、`file://`），可重复传多个；发送前先校验全部媒体，避免只发出一半
- HTTP `/api/send` 新增 `media` 字段（网址或本地绝对路径），`media_url` 保留兼容；本地路径仅接受来自本机的请求

## v0.9.2 — 2026-09-30

### 修复
- `/cwd` 切换后当前会话仍在旧目录工作（会话的工作目录创建时即固定），现在切换后立即为该用户新建会话
- `/cwd` 只作用于已启动的 Agent，之后按需启动的 Agent 仍用旧目录；现在对所有已配置的 Agent 生效
- 不带参数的 `/cwd` 只回"(check agent config)"，现在显示实际工作区

### 新增
- `/cwd` 写回配置文件（只改对应 Agent 的 `cwd` 字段，保留其余内容），重启后不丢

## v0.9.1 — 2026-09-30

### 修复
- `/new` 回复里的 Agent 名显示成了 ACP 适配器的命令路径（如 `/opt/homebrew/bin/claude-agent-acp`），现在显示配置名（如 `claude`）

### 新增
- `/new` 回复和 `/info` 显示当前工作区（主目录缩写为 `~`）

## v0.9.0 — 2026-09-30

基于上游 v0.7.1。

### 从上游合入
- Codex app-server 的 `/new` 正确重置会话（上游 `main` 12b2086）
- 微信图片消息下载后转发给支持图片的 ACP Agent（上游 `dev` 140b1ed）
- 切换 Agent 时不再覆盖外部修改过的配置（上游 `dev` fd558f8，#38）

未合入上游 `dev` 的 Web 配置界面（需要 Next.js 构建链）和 shell Agent 类型。

### 修复
- ACP 自动审批按协议选择 `allow_once` / `allow_always`。此前只认 `kind == "allow"`，配合官方 `@agentclientprotocol/claude-agent-acp` 时所有需要审批的工具都会被拒绝（`Permission option was not offered: allow`）
- 图片消息回复与附件回复的函数签名不一致导致无法编译

### 新增
- ACP Agent 的 `model` 配置生效：新会话通过标准的 `session/set_config_option` 设置模型（此前只对 Codex 生效）
- 自动探测到的 Claude（ACP/CLI）默认模型由 `sonnet` 改为 `opus`
- ACP Agent 新增 `mode` 配置（如 `bypassPermissions`，等价于 `claude --dangerously-skip-permissions`），与 `model` 同样通过 `session/set_config_option` 应用到新会话
- 退出时停止 Agent 子进程；首次运行之后不再为未安装的 Agent 逐个启动登录 shell 探测（此前每次启动要多花约 10 秒）
- 单实例锁：`~/.weclaw/weclaw.lock` 上的 `flock`，防止两个 bridge 抢同一个微信消息队列
- `weclaw service install|uninstall`：生成并管理 launchd LaunchAgent（PATH 取自安装时的 shell，剔除临时目录、不存在的目录和重复项）；注册后 `start/stop/restart/status` 走 `launchctl`
- `weclaw update` 改为从本地源码仓库重新编译安装（有远程时先 `git pull --ff-only`）
- `make install` 默认安装到 `~/.local/bin`，以改名方式替换二进制

### 移除
- 下载上游发布包的 `update` 实现、`install.sh`、GitHub Actions 发布流程、`service/` 下的静态模板（其 plist/systemd 配置未带 `--foreground`，会反复重启）

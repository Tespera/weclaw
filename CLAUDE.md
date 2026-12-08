# weclaw（独立维护版）

微信 ClawBot/iLink → AI Agent（Claude via ACP、Codex app-server 等）的桥接器。Go 单二进制。
fork 自 fastclaw-ai/weclaw v0.7.1，**不再跟随上游**，不要加回 upstream remote，也不要提议"同步上游"。
公开仓库：github.com/Tespera/weclaw（`origin`）。`README.md`（英文）与 `README_CN.md`（中文）内容保持一致，改一份必须同步另一份。

## 构建与发布

- `make build` / `make test` / `make install`（装到 `~/.local/bin/weclaw`，并重启运行中的实例）。
- 版本号来自 `git describe`，经 ldflags 注入 `weclaw/cmd.Version`；`weclaw/cmd.SourceDir` 记录源码目录供 `weclaw update` 使用。不要手写版本字符串。
- 发版：CHANGELOG.md 把"未发布"改成 `## vX.Y.Z — 日期` → 提交 → `git tag vX.Y.Z` → `git push origin main vX.Y.Z` → `gh release create vX.Y.Z`（标题即版本号，正文取 CHANGELOG 该版本段）→ `make install`（打 tag 后再装，版本号才不带 `-dirty`）。
- 安装必须"写临时文件再 mv"。macOS 上原地覆盖正在运行（或运行过）的二进制可能导致进程被 SIGKILL。

## 运行时约定

- 本机以 launchd 服务运行：`com.weclaw.bridge`，plist 由 `weclaw service install` 生成，不要手改。
- 服务模式下只用 `weclaw start/stop/restart`（它们会走 launchctl），不要直接 `kill` 或另起 `weclaw start -f`，单实例锁会拒绝第二个实例。
- `restart` 必须重新注册任务（bootout 后 bootstrap），不要改回 `kickstart -k`：launchd 会把启动约束绑在任务首次拉起时的二进制上，weclaw 是 ad-hoc 签名，重编译后 cdhash 变了，`kickstart -k` 拉起的新二进制会被 AMFI 以 `OS_REASON_CODESIGNING`（Launch Constraint Violation）杀掉，要等 ThrottleInterval 才恢复。在服务内部调用 restart 时由脱离会话的 `weclaw service reload` 代办，否则 bootout 会先杀掉调用者。
- 配置 `~/.weclaw/config.json`；Claude 走 ACP（`claude-agent-acp`，npm `@agentclientprotocol/claude-agent-acp`）。`model`/`mode` 字段在新会话上通过 `session/set_config_option` 生效，不要用 `ANTHROPIC_MODEL` 环境变量代替；`env` 会合并进 Agent 子进程的环境变量。
- 微信会话说明在 `cmd/start.go` 的 `wechatSessionContext`，经 `_meta.systemPrompt.append` 追加；必须用对象形式（`append`），字符串会替换掉 claude_code 预设。
- 本机 claude 配置了 `mode: bypassPermissions`；即使没设，ACP 模式也会自动放行权限请求（兜底）。
- 额度预热（`warmup` 包）每分钟重读配置的 `warmup` 段，直接调用 `claude` CLI 而不是 ACP。调用参数必须保持 `--safe-mode` + `--tools ""` + 一句话 `--system-prompt`，否则会带上 CLAUDE.md、插件、MCP 等整套上下文，一次预热就不再是几百 token。

## 测试

- `go test ./...` 全绿是提交前提。
- **修 bug 先写一条能复现它的失败测试，再修，修完它变绿**，和修复放同一个提交。写不了测试的（真实 launchd、微信端表现），在提交正文写明怎么验的。为什么：没被测试钉住的修复，下次改动会悄悄复发。
- `WECLAW_ACP_E2E=1 go test ./agent -run TestACPModelE2E -v` 会真实调用 claude-agent-acp，并在 Claude 会话记录中核对模型。改动 ACP 会话或模型逻辑后要跑。
- `WECLAW_WARMUP_E2E=1 go test ./warmup -run TestPingE2E -v` 会真实调用一次 `claude`（haiku），输入超过 3000 token 即失败。改动预热调用参数后要跑。
- launchd 相关逻辑在 `cmd/service_darwin_test.go` 里用假的 launchctl 测试，不要在测试中调用真实 launchctl。

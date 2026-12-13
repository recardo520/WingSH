# 参与 WingSH 开发

欢迎修复问题、改进文档或提交新功能。**如果问题可能导致越权、凭据泄露或隐私保护失效，请先按[安全策略](SECURITY.md)私下报告，不要公开提交 Issue 或 PR。**

## 提交问题

- **Bug**：先搜索已有 Issue，再提供 WingSH 版本、操作系统和架构、复现步骤、预期与实际结果。涉及 AI 工具时，请注明工具、CLI 和 Skill 版本或来源。
- **功能建议**：说明你想完成的任务、目前卡在哪里。涉及权限模型、数据格式或跨平台行为的大改动，建议先开 Issue 讨论。
- **示例数据**：使用虚构主机和测试账号，例如 `web-01`、`192.0.2.10`。检查截图、终端输出和文件路径，删除真实服务器信息、凭据及个人信息。

## 本地开发

从 `main` 创建分支，在仓库根目录执行以下命令。Go 工具链以 [go.mod](go.mod) 为准，前端使用 Node.js 22 和 npm。平台依赖见[源码构建](README.md#源码构建)。

```sh
npm --prefix frontend ci
npm --prefix frontend run build
npm --prefix frontend test
go vet ./...
go test ./...
(cd third_party/vt && go test ./...)
```

Go 桌面端会嵌入 `frontend/dist`，首次运行 Go 测试前必须构建前端。`third_party/vt` 是独立 Go 模块，根目录的测试不会覆盖它。Windows 上可以在 Git Bash 中执行上述前端构建命令；部分 Go 测试依赖 POSIX 环境，Windows 原生检查范围见 [CI](.github/workflows/ci.yml)。

按改动选择额外检查：

- **界面交互**：在 macOS 上将 `WINGSH_CHROME` 设为 Chrome 可执行文件路径，再运行 `npm --prefix frontend run test:ui`。Playwright 已锁定为开发依赖。测试使用模拟桌面接口，不需要真实 SSH 主机。
- **并发与生命周期**：运行 `go test -race ./internal/core ./internal/desktop ./internal/ipc`，重点覆盖取消、断连、退出与恢复。
- **桌面接口**：修改 Go 定义后运行 `npm --prefix frontend run contracts:generate`，检查并提交生成的 TypeScript 差异。公开契约变更还须核对 [Go 契约基线](internal/architecture/testdata/contracts.json)，在 PR 中说明兼容性影响。

## 提交 PR

1. 一个 PR 解决一个问题。保持 [Go 模块边界](internal/architecture/architecture_test.go) 和[前端分层](frontend/tests/unit/architecture.test.mjs)，不要让 CLI 或界面绕过 Core 的授权与审批。CLI 行为变更时同步核对 [Skill](skills/wingsh/SKILL.md) 示例。
2. 修复 Bug 时尽量补充能复现原问题的回归用例。不要提交构建产物、真实凭据、私钥、本地数据库或未经脱敏的日志。
3. 在 PR 中说明改动原因、影响范围、已验证的平台与命令，以及未验证的部分。界面变更可附脱敏截图。确认你有权按项目的 [GPL-3.0-only 许可证](LICENSE) 提交贡献，并保留第三方声明。

<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH Logo">

# WingSH

**简体中文** | [English](README.md)

**让 AI 自主操作服务器，让你始终掌握控制权。**

WingSH 是专为 AI Agent 设计的开源桌面 SSH 客户端。<br>
你决定 AI 能访问哪些服务器、哪些操作需要审批，随时可以接管终端。

[![CI 状态](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![版本](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=%E7%89%88%E6%9C%AC&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![安装包下载量](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=%E5%AE%89%E8%A3%85%E5%8C%85%E4%B8%8B%E8%BD%BD%E9%87%8F&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![支持的 AI 工具](https://img.shields.io/badge/AI%20%E5%B7%A5%E5%85%B7-26-blue?style=flat-square)](#支持的-ai-工具) [![许可证](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![支持平台](https://img.shields.io/badge/%E5%B9%B3%E5%8F%B0-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#下载安装)

**[下载 WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [支持的 AI 工具](#支持的-ai-工具) · [常见问题](#常见问题) · [安全边界](#安全边界)

</div>

https://github.com/user-attachments/assets/39945825-8281-4bdf-8e03-59362df7135d

## 为什么选择 WingSH？

### 按项目隔离，按主机授权

WingSH 根据工作目录识别项目，AI 会话只能访问该项目授权的服务器。每台主机都可以选择自动执行、逐条审批或禁止 AI 操作。

![主机库：按项目管理 10 台主机的连接状态与 AI 执行策略](docs/images/wingsh-hosts.zh-CN.png)

### 从执行到验证，不用来回复制命令

部署失败时，AI 可以通过 WingSH 查看日志、检查配置，在授权范围内修复问题，再验证服务是否恢复。

### 集中审批，随时接管

在「AI 审批」中统一处理请求，在终端里实时查看执行过程。你可以接管终端，再交还给 AI，也可以独立使用多标签 SSH 终端、SFTP 和资源监控。

![AI 终端：Codex 检查服务状态、请求日志和磁盘用量，可随时人工接管](docs/images/wingsh-terminal.zh-CN.png)

### 让 AI 按键名使用机密

项目保险库在本机加密保存账号密码、API 密钥和私钥，AI 只需传递键名。“账号密码”条目将账号与密码一起保存、更新和撤销，HTTPS Basic 和 PostgreSQL 认证可以直接引用整组凭据，无需先写文件或单独传入账号。主机设为自动执行、机密设为跟随主机时，新路径和新操作无需逐项审批。sudo、HTTPS 和 PostgreSQL 认证通过受控内存使用机密，配置部署可写入指定文件。你无需把密码贴进对话。通用命令的机密环境变量和业务标准输入注入尚未支持。

### 在本机脱敏，再把输出交给 AI

开启隐私防护后，WingSH 将识别到的敏感信息替换为代号。AI 可以在后续命令中使用 IP 代号，由 WingSH 核验权限后还原地址。

| 服务器输出 | AI 看到的内容 |
| --- | --- |
| 服务器 IP：`10.24.8.15` | `sx-ip4p-i44r4cpkftxh` |
| 数据库密码：`ExamplePass789` | `sx-sec-k3v6x2mq7n4p` |

![隐私防护：本地脱敏引擎传递安全代号，展示近 7 天的脱敏趋势和敏感类别分布](docs/images/wingsh-privacy-overview.zh-CN.png)

## WingSH 与常见做法的对比

WingSH 由本机桌面 SSH 客户端、`wingsh` CLI 和一个 Agent Skill 组成，不是 MCP 服务器。下表比较这种设计与开发者常见的服务器接入方式。

| 能力 | WingSH | AI 终端里直接 SSH | 通用 MCP SSH 服务 | 传统 SSH 客户端（Termius、Tabby） |
| --- | --- | --- | --- | --- |
| 按项目限定主机 | 支持。会话绑定到当前项目已授权的主机。 | 通常不支持。AI 继承当前 Shell 的 SSH 权限。 | 取决于具体服务。不少实现会暴露该进程能访问的主机。 | 面向人工管理主机，不是面向 Agent 的项目会话。 |
| 人工审批与实时接管 | 支持。每台主机可选自动执行、逐条审批或禁止 AI，并可随时接管终端。 | 取决于该 AI 工具自身的命令审批，没有 WingSH 这种实时交接。 | 取决于具体服务。审批和接管不是 MCP SSH 的标准能力。 | 面向坐在键盘前的人。 |
| 本机输出脱敏 / 隐私防护 | 开启后支持。识别到的敏感值会先在本机替换为代号，再交给 AI。 | 不支持。命令输出按 Shell 返回内容进入 AI 上下文。 | 较少见。通常按远端命令的原始输出转发。 | 不涉及 Agent 上下文。 |
| 本机加密机密注入 | 支持。项目保险库在本机保存机密。AI 按键名申请，授权后由 WingSH 写入。 | 机密常被贴进对话、从文件读取，或导出到环境变量。 | 取决于具体服务。凭据常常配置在 MCP 进程中。 | 客户端为人工登录保存凭据，不处理按键名的 Agent 机密申请。 |
| 多工具支持 | 一个 Skill 支持 26 款编程工具，包括 Claude Code、Codex、Cline、Zed、Warp 和 OpenClaw。 | 能运行 Shell 的 Agent 都可以尝试 SSH，控制能力留在该工具自身。 | 配置好服务后，MCP 客户端可以连接。 | 不是面向 Agent 的集成。 |

## 支持的 AI 工具

一个 [Skill](skills/wingsh/SKILL.md) 支持 [26 款 AI 工具](internal/desktop/skill_targets.go)。沿用已有账号，无需为 WingSH 另配模型 API 密钥。

<table>
<tr>
<td align="center" width="33%"><img src="docs/images/ai-tools/claude-code.svg" width="22" height="22" alt="" align="absmiddle"> <strong>Claude Code</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/codex.svg" width="22" height="22" alt="" align="absmiddle"> <strong>Codex</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/gemini-cli.svg" width="22" height="22" alt="" align="absmiddle"> <strong>Gemini CLI</strong></td>
</tr>
<tr>
<td align="center" width="33%"><img src="docs/images/ai-tools/opencode.svg" width="22" height="22" alt="" align="absmiddle"> <strong>OpenCode</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/copilot-cli.svg" width="22" height="22" alt="" align="absmiddle"> <strong>GitHub Copilot</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/kimi-code.svg" width="22" height="22" alt="" align="absmiddle"> <strong>Kimi Code</strong></td>
</tr>
</table>

可直接安装 Skill 的工具：

Claude Code、Codex、Gemini CLI、Grok Build、OpenCode、GitHub Copilot、Kimi Code、Amp、Antigravity、Cline、CodeBuddy、DeepSeek Harness、Goose、Hermes、Kilo Code、Kiro、MiniMax Code、OpenClaw、Pi、Qoder、Qwen Code、TRAE、Warp、WorkBuddy、ZCode、Zed。

WingSH 也可以把 Skill 安装到共享的 Agent Skills 目录（`~/.agents/skills/wingsh`）。豆包提供插件导入指引；导入该 Skill 不会连接本机 CLI，因此豆包不计入上述 26 款工具。Grok Build 的 Skill 安装在 `.cursor` 下。Cursor 不是单独的 Skill 安装目标。

## 下载安装

[下载最新版本](https://github.com/recardo520/WingSH/releases/latest)

| 平台 | 安装包 | 说明 |
| --- | --- | --- |
| macOS 13+ · Apple Silicon | `.dmg` | 临时签名，未经 Apple 公证 |
| Windows · x64 | `Setup.exe` | — |
| Linux · x86-64 | `.deb`、`.rpm`、`.AppImage` | 需要 GTK 4 和 WebKitGTK 6.0 |

## 常见问题

### 如何让 Claude Code、Codex 或其他编程 Agent 安全地 SSH 到服务器？

安装 WingSH，添加服务器，并把它们关联到项目。在「AI 接入」中为所用工具安装 WingSH Skill，并确认内置 CLI 可用。让 Agent 留在该项目目录中，WingSH 才能按工作目录匹配已授权主机。每台主机可选自动执行、逐条审批或禁止 AI。待处理请求在「AI 审批」中查看；需要自己输入时，随时接管终端。

### WingSH 会把 SSH 密钥或凭据发到云端吗？

不会。WingSH 在本机完成 SSH 认证。已保存的密码、口令、托管私钥和项目保险库机密都用本机 `master.key` 加密保存。CLI 不提供导出 SSH 凭据的接口。官方安装包会检查带签名的更新，并可能通过 Cloudflare 或 GitHub 下载更新清单和安装包。更新检查与 SSH 登录、保险库存储相互独立。

### 隐私防护如何工作？

隐私防护默认关闭。开启后，WingSH 会在本机处理即将返回给 AI 的命令输出、文件内容和终端屏幕。识别到的敏感值会替换为 `sx-ip4p-i44r4cpkftxh` 这类代号。AI 可以在后续命令中继续使用 IP 代号；WingSH 核验主机、权限和用途后，在本机还原地址。内置规则无需下载模型。可选的本地模型可以识别更多敏感内容。识别可能遗漏，未被替换的内容仍会到达你使用的 AI 工具。

### 审批和实时接管如何工作？

每台主机单独设置 AI 策略。「逐条审批」会把目标、命令或文件差异送到桌面审批列表。「自动执行」允许已授权操作直接进行。「禁止 AI」会阻止 Agent 访问，桌面终端和 SFTP 仍可手动使用。实时会话中可以点击「我来处理」。此时 AI 不能继续输入，也不能读取被隐藏的终端历史。完成后点击「让 AI 继续」，AI 需要重新读取屏幕，之前被拦截的输入不会自动重放。

### 不用 AI 也能使用 WingSH 吗？

可以。桌面端提供多标签 SSH 终端、历史回放、SFTP 文件夹传输、资源监控、文件差异对比和脱敏报告导出。这些功能不需要 AI 账号。

### 支持哪些平台和 AI 工具？

官方安装包覆盖 macOS 13+ Apple Silicon、Windows x64 和 Linux x86-64。Intel Mac 和 ARM64 Linux 可以从源码构建。可直接安装 Skill 的工具包括 Claude Code、Codex、Gemini CLI、Grok Build、OpenCode、GitHub Copilot、Kimi Code、Amp、Antigravity、Cline、CodeBuddy、DeepSeek Harness、Goose、Hermes、Kilo Code、Kiro、MiniMax Code、OpenClaw、Pi、Qoder、Qwen Code、TRAE、Warp、WorkBuddy、ZCode 和 Zed。详见[支持的 AI 工具](#支持的-ai-工具)。

### WingSH 是 MCP 服务器吗？

不是。Agent 使用 WingSH Skill 和本机 `wingsh` CLI，由 CLI 与桌面端通信。WingSH 不需要单独的模型 API 密钥。

### AI 能否在看不到机密原文的情况下部署机密？

可以，但需要你先授权。AI 按项目保险库的键名提出申请。你在桌面端输入或确认该值。之后 WingSH 可以把机密写到已授权的服务器路径，例如 `.env` 中的某个字段，而不会把原文放进对话。

## 安全边界

> [!IMPORTANT]
> 新建主机默认允许按需自动连接和自动执行。**隐私防护默认关闭**，绑定项目不会自动开启脱敏。

- 项目授权只约束通过 WingSH 发起的操作，不限制其他工具。
- 隐私防护未识别的内容仍可能传给 AI。
- 机密写入服务器后，谁能读取它取决于服务器上的权限和安全配置。

## 参与项目

[源码构建](docs/build.zh-CN.md) · [使用指南](docs/guide.zh-CN.md) · [llms.txt](llms.txt) · [贡献指南](CONTRIBUTING.md) · [提交问题](https://github.com/recardo520/WingSH/issues) · [私下报告安全漏洞](SECURITY.md)

### 贡献者

[![WingSH 贡献者](https://contrib.rocks/image?repo=recardo520/WingSH)](https://github.com/recardo520/WingSH/graphs/contributors)

### 许可证

Copyright (c) 2026 WingSH contributors

WingSH 采用 [GPL-3.0-only](LICENSE) 许可证。第三方依赖和素材遵循各自的许可证。

### 致谢

感谢以下项目及其作者与贡献者：

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

感谢 [Steve Krug](https://sensible.com/) 与 [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/)。

## 友情链接

- [LINUX DO](https://linux.do/)

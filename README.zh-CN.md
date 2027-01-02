<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH Logo">

# WingSH

**简体中文** | [English](README.md)

**让 AI 自主操作服务器，让你始终掌握控制权。**

WingSH 是专为 AI Agent 设计的开源桌面 SSH 客户端。<br>
你决定 AI 能访问哪些服务器、哪些操作需要审批，随时可以接管终端。

[![CI 状态](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![版本](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=%E7%89%88%E6%9C%AC&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![安装包下载量](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=%E5%AE%89%E8%A3%85%E5%8C%85%E4%B8%8B%E8%BD%BD%E9%87%8F&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![支持的 AI 工具](https://img.shields.io/badge/AI%20%E5%B7%A5%E5%85%B7-26-blue?style=flat-square)](#支持的-ai-工具) [![许可证](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![支持平台](https://img.shields.io/badge/%E5%B9%B3%E5%8F%B0-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#下载安装)

**[下载 WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [支持的 AI 工具](#支持的-ai-工具) · [安全边界](#安全边界)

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

<details>
<summary><strong>查看其余 20 个工具</strong></summary>

- Amp、Antigravity、Cline、CodeBuddy、DeepSeek Harness、Goose、Grok Build
- Hermes、Kilo Code、Kiro、MiniMax Code、OpenClaw、Pi
- Qoder、Qwen Code、TRAE、Warp、WorkBuddy、ZCode、Zed

</details>

## 下载安装

[下载最新版本](https://github.com/recardo520/WingSH/releases/latest)

| 平台 | 安装包 | 说明 |
| --- | --- | --- |
| macOS 13+ · Apple Silicon | `.dmg` | 临时签名，未经 Apple 公证 |
| Windows · x64 | `Setup.exe` | — |
| Linux · x86-64 | `.deb`、`.rpm`、`.AppImage` | 需要 GTK 4 和 WebKitGTK 6.0 |

## 安全边界

> [!IMPORTANT]
> 新建主机默认允许按需自动连接和自动执行。**隐私防护默认关闭**，绑定项目不会自动开启脱敏。

- 项目授权只约束通过 WingSH 发起的操作，不限制其他工具。
- 隐私防护未识别的内容仍可能传给 AI。
- 机密写入服务器后，谁能读取它取决于服务器上的权限和安全配置。

## 参与项目

[源码构建](docs/build.zh-CN.md) · [贡献指南](CONTRIBUTING.md) · [提交问题](https://github.com/recardo520/WingSH/issues) · [私下报告安全漏洞](SECURITY.md)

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

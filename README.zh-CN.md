<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH Logo">

# WingSH

**简体中文** | [English](README.md)

**让 AI 自动、安全地操作服务器。**

WingSH 是一款开源桌面 SSH 客户端。<br>
装一个 Skill，让 AI 自动完成任务。你决定它能访问哪些服务器、哪些信息需要脱敏。

[![CI 状态](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![版本](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=%E7%89%88%E6%9C%AC&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![安装包下载量](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=%E5%AE%89%E8%A3%85%E5%8C%85%E4%B8%8B%E8%BD%BD%E9%87%8F&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![支持的 AI 工具](https://img.shields.io/badge/AI%20%E5%B7%A5%E5%85%B7-26-blue?style=flat-square)](#支持的-ai-工具) [![许可证](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![支持平台](https://img.shields.io/badge/%E5%B9%B3%E5%8F%B0-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#安装)

**[下载 WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [快速开始](#快速开始) · [安全与隐私](#安全与隐私) · [使用指南](docs/guide.zh-CN.md)

</div>

https://github.com/user-attachments/assets/39945825-8281-4bdf-8e03-59362df7135d

## AI 如何在授权范围内工作

### 从执行到验证，AI 全程自动完成

你只需要说出目标。开启自动执行后，AI 即可通过 WingSH 操作授权的服务器，根据每一步的结果自主决定下一步，并验证目标是否达成。无需在聊天窗口和终端之间反复复制命令和日志。

![你说出目标，AI 通过 WingSH 执行命令、检查结果，按需继续操作，最后向你汇报。](docs/images/auto-run.zh-CN.svg)

### 服务器敏感信息脱敏，AI 用代号照常操作

开启**隐私防护**后，WingSH 在本机检查服务器输出，把识别到的数据库密码、API 密钥、登录凭证、服务器 IP 和客户手机号等替换成代号，再交给 AI。

| 服务器返回的值 | AI 看到的代号 |
| --- | --- |
| 数据库密码：`ExamplePass789` | `sx-sec-k3v6x2mq7n4p` |
| 服务器 IP：`10.24.8.15` | `sx-ip4p-i44r4cpkftxh` |

**AI 下一条命令可以直接用这个 IP 代号。** WingSH 核对目标主机、权限和用途后，在本机还原真实地址再执行。你不用把原文补发给 AI，也不用交出 SSH 密码或私钥。

### 服务器按项目隔离

你为每个项目指定服务器。WingSH 根据工作目录自动识别当前项目，将 AI 会话限定在这个项目授权的主机内。

![商城项目的 AI 会话可以访问 web-01 和 api-01，不能访问账务项目的 billing-01。](docs/images/project-access.zh-CN.svg)

在商城项目里，AI 即使中途切换目录也不能通过 WingSH 访问 `billing-01`。如果你把同一台主机分配给两个项目，它们也会共享这台主机的任务和终端。

## 随时接管，也可以自己操作

- **实时查看。** 在终端里看 AI 执行到哪一步。需要时点「我来处理」，完成后点「让 AI 继续」。
- **按主机授权。** 每台服务器都可以单独选择自动执行、逐条审批或禁止 AI 操作。
- **手动连接。** 不开 AI，也能用多标签 SSH 终端、SFTP 文件传输和资源监控。

![WingSH 工作区：查看 SSH 终端、AI 执行过程和服务器资源状态](docs/images/wingsh-workspace.png)

[查看更多界面：AI 接入、隐私防护、文件传输与编辑](docs/guide.zh-CN.md#界面预览)

## 支持的 AI 工具

在 WingSH 的「AI 接入」里，可以为 [26 款工具](internal/desktop/skill_targets.go) 安装或更新同一个 [Skill](skills/wingsh/SKILL.md)。沿用原来的 AI 账号，无需为 WingSH 另配 API 密钥。

<table>
<tr>
<td align="center" width="33%"><img src="docs/images/ai-tools/claude-code.svg" width="36" height="36" alt=""><br><strong>Claude Code</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/codex.svg" width="36" height="36" alt=""><br><strong>Codex</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/gemini-cli.svg" width="36" height="36" alt=""><br><strong>Gemini CLI</strong></td>
</tr>
<tr>
<td align="center" width="33%"><img src="docs/images/ai-tools/opencode.svg" width="36" height="36" alt=""><br><strong>OpenCode</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/copilot-cli.svg" width="36" height="36" alt=""><br><strong>GitHub Copilot</strong></td>
<td align="center" width="33%"><img src="docs/images/ai-tools/kimi-code.svg" width="36" height="36" alt=""><br><strong>Kimi Code</strong></td>
</tr>
</table>

<details>
<summary><strong>查看其余 20 个工具</strong></summary>

- Amp、Antigravity、Cline、CodeBuddy、DeepSeek Harness、Goose、Grok Build
- Hermes、Kilo Code、Kiro、MiniMax Code、OpenClaw、Pi
- Qoder、Qwen Code、TRAE、Warp、WorkBuddy、ZCode、Zed

</details>

## 快速开始

### 安装

[下载安装包](https://github.com/recardo520/WingSH/releases/latest)，或查看[安装与更新说明](docs/guide.zh-CN.md#安装与更新)。

- **macOS 13+ · Apple Silicon**：`.dmg`，临时签名，未经 Apple 公证。
- **Windows · x64**：`Setup.exe`。
- **Linux · x86-64**：`.deb`、`.rpm` 或 `.AppImage`，需要 GTK 4 和 WebKitGTK 6.0。

### 连接第一台服务器

> [!IMPORTANT]
> 新建主机默认允许 AI 自动执行和按需自动连接。**隐私防护默认关闭**，绑定项目不会自动开启脱敏。

1. **添加测试机。** 在「主机 → 添加主机」录入服务器，或从「设置 → SSH 配置导入」导入。手动连接一次，核对 SSH 指纹。
2. **绑定项目。** 在「项目 → 新建项目」选择本地项目目录，首次尝试只绑定这台测试机。
3. **确认权限。** 如需每次确认，选择「逐条审批」，关闭按需自动连接，取消「只读检查自动放行」中的所有勾选项。
4. **开启隐私防护。** 在「隐私 → 规则与模型」选择「内置规则」，确认保护范围包含测试机并保存。
5. **接入 AI。** 在「AI 接入」勾选常用工具，点击「安装到所选工具」。保持 WingSH 运行，在项目目录里新开一个 AI 对话。

<details>
<summary>查看 Skill 安装界面</summary>

![AI 接入：选择工具并安装 Skill](docs/images/wingsh-ai-setup.png)

</details>

**先核对授权范围：**

> 用 WingSH 列出当前项目能访问的服务器。先不要连接，也不要执行远程命令。

如果列表与绑定的测试机不一致，先[检查项目授权](docs/guide.zh-CN.md#项目授权)。确认一致后，再做一次只读检查：

> 用 WingSH 只读检查这台测试机的磁盘使用情况，列出主机名和磁盘用量。不要修改或删除文件。

核对 AI 返回的主机名和磁盘用量，并在 WingSH 的「任务」中查看执行记录。

## 安全与隐私

- **能访问哪台服务器？** [项目授权](docs/guide.zh-CN.md#项目授权)只约束通过 WingSH 发起的操作，不限制其他工具的访问。
- **谁能执行命令？** 允许连接和允许执行是两项独立权限。输入验证码时可勾选「协助时隐藏屏幕」再[接管终端](docs/guide.zh-CN.md#权限与人工接管)。
- **AI 能看到什么？** [隐私防护](docs/guide.zh-CN.md#隐私防护)按主机生效。请在「替换明细」核对效果，未识别的内容仍会传给 AI。SSH 认证由 WingSH 在本机完成。

## 使用指南

[连接与 Skill 自检](docs/guide.zh-CN.md#连接自检) · [提示词示例](docs/guide.zh-CN.md#提示词示例) · [账号与 SSH 凭据](docs/guide.zh-CN.md#账号与-ssh-凭据) · [任务恢复](docs/guide.zh-CN.md#任务恢复) · [文件备份与回滚](docs/guide.zh-CN.md#文件备份与回滚)

## 参与项目

[源码构建](docs/build.zh-CN.md) · [贡献指南](CONTRIBUTING.md) · [提交问题](https://github.com/recardo520/WingSH/issues) · [私下报告安全漏洞](SECURITY.md)

### 贡献者

感谢每一位为 WingSH 贡献代码、文档、问题反馈和建议的朋友。

[![WingSH 贡献者](https://contrib.rocks/image?repo=recardo520/WingSH)](https://github.com/recardo520/WingSH/graphs/contributors)

## 友情链接

- [LINUX DO](https://linux.do/)

### 许可证

Copyright (c) 2026 WingSH contributors

WingSH 采用 [GNU 通用公共许可证第 3 版](LICENSE)（`GPL-3.0-only`），允许商业使用、修改和再分发。对外分发 WingSH 或受该许可证约束的修改版时，须保留版权和许可声明，遵守 GPLv3 的分发条款。分发安装包等二进制文件时，还须按许可证要求向接收者提供对应源码或获取源码的途径。

第三方依赖和素材遵循各自的许可证。

### 致谢

感谢以下项目及其作者与贡献者：

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

感谢 [Steve Krug](https://sensible.com/) 与 [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/)。

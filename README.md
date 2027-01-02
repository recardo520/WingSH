<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH logo">

# WingSH

**English** | [简体中文](README.zh-CN.md)

**Let your AI agent manage servers. Stay in control.**

WingSH is an open-source desktop SSH client built for AI agents.<br>
You choose which servers your agent can reach, decide what needs approval, and take over at any time.

[![CI status](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![Release](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=release&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![Installer downloads](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=installer%20downloads&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![Supported AI tools](https://img.shields.io/badge/AI%20tools-26-blue?style=flat-square)](#supported-ai-tools) [![License](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#download)

**[Download WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [Supported AI tools](#supported-ai-tools) · [Security boundaries](#security-boundaries)

</div>

https://github.com/user-attachments/assets/93c3f6e7-d0aa-4735-a9e4-b471070ba5d7

## Why WingSH?

### Scope access by project and host

WingSH identifies the project from your working directory and limits the session to its authorized servers. Each host can allow automatic execution, require approval for each command, or block AI access.

![Host Library with 10 hosts grouped by project, their connection status and AI policies](docs/images/wingsh-hosts.png)

### Go from investigation to verification

Ask your agent to investigate a failed deployment. It can read logs, check configuration, apply an authorized fix, and verify that the service is back. No copying commands between chat and the terminal.

### Review requests and take over live

Review requests in one inbox, watch commands run, and take over the terminal or hand it back to your agent. Tabbed SSH terminals, SFTP, and resource monitoring also work without AI.

![Codex checking service health, request logs and disk usage in a terminal you can take over](docs/images/wingsh-terminal.png)

### Use secrets by name

Project Vault encrypts usernames and passwords, API keys, and private keys on your computer. Your agent passes key names. Username and password entries save, rotate and revoke both fields together. HTTPS Basic and PostgreSQL authentication can use the complete entry without creating a file or passing the username separately. Follow-host secrets on automatic hosts allow new targets without per-target review. Sudo, HTTPS, and PostgreSQL authentication use values in controlled memory. Configuration deployment can write to an explicit file. You never need to paste values into chat. Generic command injection through secret environment variables or business stdin is currently unavailable.

### Mask server output locally

With Privacy Shield enabled, WingSH replaces detected sensitive values with aliases before sending output to your agent. The agent can reuse an IP alias in a command. WingSH checks permissions before resolving the address.

| Server output | What your agent sees |
| --- | --- |
| Server IP: `10.24.8.15` | `sx-ip4p-i44r4cpkftxh` |
| Database password: `ExamplePass789` | `sx-sec-k3v6x2mq7n4p` |

![Privacy Shield passing aliases to the agent, with seven-day redaction trends and data categories](docs/images/wingsh-privacy-overview.png)

## Supported AI tools

One [Skill](skills/wingsh/SKILL.md) works with [26 AI tools](internal/desktop/skill_targets.go). Use your existing account without a separate model API key for WingSH.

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
<summary><strong>Show the other 20 tools</strong></summary>

- Amp, Antigravity, Cline, CodeBuddy, DeepSeek Harness, Goose, Grok Build
- Hermes, Kilo Code, Kiro, MiniMax Code, OpenClaw, Pi
- Qoder, Qwen Code, TRAE, Warp, WorkBuddy, ZCode, Zed

</details>

## Download

[Download the latest release](https://github.com/recardo520/WingSH/releases/latest)

| Platform | Installer | Notes |
| --- | --- | --- |
| macOS 13+ · Apple Silicon | `.dmg` | Ad hoc signed, not notarized by Apple |
| Windows · x64 | `Setup.exe` | — |
| Linux · x86-64 | `.deb`, `.rpm`, `.AppImage` | Requires GTK 4 and WebKitGTK 6.0 |

## Security boundaries

> [!IMPORTANT]
> New hosts allow automatic connections on demand and automatic execution by default. **Privacy Shield is off by default.** Linking a project does not enable masking.

- Project permissions apply only to operations through WingSH, not to other tools.
- Sensitive data that Privacy Shield misses can still reach your agent.
- Once a secret is written to a server, that server’s permissions and security settings determine who can read it.

## Get involved

[Build from source](docs/build.md) · [Contribute](CONTRIBUTING.md) · [Report an issue](https://github.com/recardo520/WingSH/issues) · [Report a vulnerability privately](SECURITY.md)

### Contributors

[![WingSH contributors](https://contrib.rocks/image?repo=recardo520/WingSH)](https://github.com/recardo520/WingSH/graphs/contributors)

### License

Copyright (c) 2026 WingSH contributors

WingSH is licensed under [GPL-3.0-only](LICENSE). Third-party dependencies and assets retain their own licenses.

### Acknowledgments

Thanks to the authors and contributors of these projects:

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

Special thanks to [Steve Krug](https://sensible.com/) and [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/).

## Friend links

- [LINUX DO](https://linux.do/)

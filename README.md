<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH logo">

# WingSH

**English** | [简体中文](README.zh-CN.md)

**Let your AI agent manage servers. Stay in control.**

WingSH is an open-source desktop SSH client built for AI agents.<br>
You choose which servers your agent can reach, decide what needs approval, and take over at any time.

[![CI status](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![Release](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=release&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![Installer downloads](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=installer%20downloads&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![Supported AI tools](https://img.shields.io/badge/AI%20tools-26-blue?style=flat-square)](#supported-ai-tools) [![License](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#download)

**[Download WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [Supported AI tools](#supported-ai-tools) · [FAQ](#faq) · [Security boundaries](#security-boundaries)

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

## How WingSH compares

WingSH is a local desktop SSH client plus a `wingsh` CLI and one Agent Skill. It is not an MCP server. The table compares that design with common ways developers give agents server access.

| Capability | WingSH | Raw SSH in an agent terminal | Generic MCP SSH servers | Traditional SSH clients (Termius, Tabby) |
| --- | --- | --- | --- | --- |
| Project-level host scoping | Yes. The session is bound to the current project’s authorized hosts. | Usually no. The agent inherits the shell’s SSH access. | Depends on the server. Many expose whichever hosts the process can reach. | Hosts are organized for people, not for an agent project session. |
| Human-in-the-loop command approval and live takeover | Yes. Per-host Auto-run, Ask every time, or AI disabled, plus a live terminal you can take over. | Depends on the agent’s own command approval. There is no WingSH-style live handoff. | Depends on the server. Approval and takeover are not a standard MCP SSH feature. | Built for a person at the keyboard. |
| Local output masking / Privacy Shield | Yes, when enabled. Detected values are replaced with aliases on your computer before the agent sees them. | No. Command output goes to the agent as returned by the shell. | Uncommon. Output is typically forwarded as the remote command produced it. | Not applicable to agent context. |
| Local encrypted secret injection | Yes. Project Vault stores secrets locally. The agent requests a key name; WingSH writes the value after authorization. | Secrets are often pasted into chat, read from files, or exported into the environment. | Depends on the server. Credentials are often configured in the MCP process. | Clients store credentials for human login, not for named agent secret requests. |
| Multi-tool support | One Skill works with 26 coding tools, including Claude Code, Codex, Cline, Zed, Warp, and OpenClaw. | Any agent that can run a shell can try SSH. Controls stay with that agent. | Any MCP client can connect if the server is configured. | Not an agent integration. |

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

Direct Skill installation is available for:

Claude Code, Codex, Gemini CLI, Grok Build, OpenCode, GitHub Copilot, Kimi Code, Amp, Antigravity, Cline, CodeBuddy, DeepSeek Harness, Goose, Hermes, Kilo Code, Kiro, MiniMax Code, OpenClaw, Pi, Qoder, Qwen Code, TRAE, Warp, WorkBuddy, ZCode, Zed.

WingSH can also install the Skill into the shared Agent Skills directory (`~/.agents/skills/wingsh`). Doubao has guided plugin import instructions; importing that Skill does not connect Doubao to the local CLI, so Doubao is not counted in the 26 tools above. Grok Build installs its Skill under `.cursor`. Cursor is not a separate Skill target.

## Download

[Download the latest release](https://github.com/recardo520/WingSH/releases/latest)

| Platform | Installer | Notes |
| --- | --- | --- |
| macOS 13+ · Apple Silicon | `.dmg` | Ad hoc signed, not notarized by Apple |
| Windows · x64 | `Setup.exe` | — |
| Linux · x86-64 | `.deb`, `.rpm`, `.AppImage` | Requires GTK 4 and WebKitGTK 6.0 |

## FAQ

### How do I let Claude Code, Codex, or another coding agent SSH into servers safely?

Install WingSH, add the servers, and bind them to a project. In **AI Setup**, install the WingSH Skill for your tool and confirm the bundled CLI. Keep the agent in that project directory so WingSH can match the working directory to the authorized hosts. Set each host to Auto-run, Ask every time, or AI disabled. Review pending work in **AI Approvals**, and take over the terminal whenever you need to type yourself.

### Does WingSH send SSH keys or credentials to the cloud?

No. WingSH handles SSH authentication on your computer. Saved passwords, passphrases, managed private keys, and Project Vault secrets are encrypted locally with `master.key`. The CLI has no interface for exporting SSH credentials. Official builds do check for signed updates, and they can use Cloudflare or GitHub to download the update manifest and installer. That update check is separate from SSH login and vault storage.

### How does Privacy Shield work?

Privacy Shield is off by default. When you enable it, WingSH processes command output, file contents, and terminal screens on your computer before returning them to the agent. Detected sensitive values are replaced with aliases such as `sx-ip4p-i44r4cpkftxh`. The agent can reuse an IP alias in a later command; WingSH checks the host, permissions, and intended use, then resolves the address locally. Built-in rules do not need a model download. An optional local model can scan for additional sensitive content. Detection can miss values, and anything that is not redacted still reaches your AI tool.

### How do approval and live takeover work?

Each host has its own AI policy. **Ask every time** sends the target, command, or file diff to the desktop inbox. **Auto-run** lets authorized work proceed without per-command approval. **AI disabled** blocks agent access while leaving the desktop terminal and SFTP available. During a live session you can click **Take over**. The agent cannot type or read hidden terminal history while you have control. **Let AI continue** returns the session; the agent must read the screen again, and blocked input is not replayed.

### Does WingSH work without AI?

Yes. The desktop app includes tabbed SSH terminals, session replay, SFTP folder transfers, resource monitoring, file diffs, and redaction report exports. No AI account is required for those features.

### Which platforms and AI tools are supported?

Official installers cover macOS 13+ on Apple Silicon, Windows x64, and Linux x86-64. Intel Macs and ARM64 Linux can be built from source. Direct Skill installation supports Claude Code, Codex, Gemini CLI, Grok Build, OpenCode, GitHub Copilot, Kimi Code, Amp, Antigravity, Cline, CodeBuddy, DeepSeek Harness, Goose, Hermes, Kilo Code, Kiro, MiniMax Code, OpenClaw, Pi, Qoder, Qwen Code, TRAE, Warp, WorkBuddy, ZCode, and Zed. See [Supported AI tools](#supported-ai-tools).

### Is WingSH an MCP server?

No. Agents use the WingSH Skill and the local `wingsh` CLI, which talks to the desktop app. WingSH does not require a separate model API key.

### Can an agent deploy a secret without seeing the value?

Yes, after you authorize the request. The agent asks for a Project Vault key by name. You enter or confirm the value in the desktop app. WingSH can then write it to an authorized server path, such as a `.env` field, without putting the secret in chat.

## Security boundaries

> [!IMPORTANT]
> New hosts allow automatic connections on demand and automatic execution by default. **Privacy Shield is off by default.** Linking a project does not enable masking.

- Project permissions apply only to operations through WingSH, not to other tools.
- Sensitive data that Privacy Shield misses can still reach your agent.
- Once a secret is written to a server, that server’s permissions and security settings determine who can read it.

## Get involved

[Build from source](docs/build.md) · [User guide](docs/guide.md) · [llms.txt](llms.txt) · [Contribute](CONTRIBUTING.md) · [Report an issue](https://github.com/recardo520/WingSH/issues) · [Report a vulnerability privately](SECURITY.md)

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

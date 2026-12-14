<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH logo">

# WingSH

**English** | [简体中文](README.zh-CN.md)

**Let AI manage your servers automatically and safely.**

WingSH is an open-source desktop SSH client.<br>
Install one Skill to automate server tasks. You choose which servers your agent can reach and what to mask.

[![CI status](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![Release](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=release&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![Installer downloads](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frecardo520%2FWingSH%2Fbadges%2Finstallers.json&label=installer%20downloads&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![Supported AI tools](https://img.shields.io/badge/AI%20tools-26-blue?style=flat-square)](#supported-ai-tools) [![License](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#installation)

**[Download WingSH](https://github.com/recardo520/WingSH/releases/latest)** · [Quick start](#quick-start) · [Security and privacy](#security-and-privacy) · [User guide](docs/guide.md)

</div>

https://github.com/user-attachments/assets/93c3f6e7-d0aa-4735-a9e4-b471070ba5d7

## How WingSH works

### You set the goal. Your agent handles the rest.

With **Auto-run** enabled, your AI agent uses WingSH to run commands on the servers you’ve authorized. It uses each result to decide what to do next and checks whether it met your goal. No more copying commands and logs between chat and the terminal.

![You set the goal. The agent runs commands through WingSH, checks the results, and repeats as needed before reporting back.](docs/images/auto-run.svg)

### Your agent can use an alias instead of a secret

Turn on **Privacy Shield** to scan server output on your computer. Before your agent sees it, WingSH replaces detected database passwords, API keys, login tokens, server IPs, and customer phone numbers with aliases.

| Server output | What your agent sees |
| --- | --- |
| Database password: `ExamplePass789` | `sx-sec-k3v6x2mq7n4p` |
| Server IP: `10.24.8.15` | `sx-ip4p-i44r4cpkftxh` |

**Your agent can use the IP alias in its next command.** WingSH checks the target host, permissions, and intended use, then restores the address locally before running the command. You don't need to paste the original value into chat or share your SSH password or private key.

### Each project has its own servers

Choose which servers each project can access. WingSH identifies the project from your working directory and binds the session to its approved servers. Here's how that works with two separate projects:

![The AI session in Store can access web-01 and api-01, but not billing-01 in Billing.](docs/images/project-access.svg)

An agent working on the store can't use WingSH to reach `billing-01`, even if it changes directories. If you link the same host to both projects, they share that host's jobs and terminals.

## Take over at any time

- **Watch the session live.** Click **Take over** to step in, then **Let AI continue** to hand the terminal back.
- **Choose a policy per server.** Run commands automatically, review each request, or disable AI access.
- **Work without AI.** Use tabbed SSH terminals, transfer files over SFTP, and monitor server resources in the same app.

![Live SSH session and server metrics in the WingSH workspace](docs/images/wingsh-workspace.png)

[See AI setup, privacy, file transfer, and editing screenshots](docs/guide.md#screenshots)

## Supported AI tools

WingSH can install and update the same [Skill](skills/wingsh/SKILL.md) in [26 tools](internal/desktop/skill_targets.go). Keep your existing AI account. WingSH doesn't need its own AI API key.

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
<summary><strong>Show the other 20 tools</strong></summary>

- Amp, Antigravity, Cline, CodeBuddy, DeepSeek Harness, Goose, Grok Build
- Hermes, Kilo Code, Kiro, MiniMax Code, OpenClaw, Pi
- Qoder, Qwen Code, TRAE, Warp, WorkBuddy, ZCode, Zed

</details>

## Quick start

### Installation

[Download WingSH](https://github.com/recardo520/WingSH/releases/latest) or read the [installation and update guide](docs/guide.md#installation-and-updates).

- **macOS 13+ · Apple Silicon**: `.dmg`, ad hoc signed and not notarized by Apple.
- **Windows · x64**: `Setup.exe`.
- **Linux · x86-64**: `.deb`, `.rpm`, or `.AppImage`. Requires GTK 4 and WebKitGTK 6.0.

### Connect your first server

> [!IMPORTANT]
> New hosts default to **Auto-run** and on-demand connections. **Privacy Shield is off by default.** Linking a server to a project doesn't enable masking.

1. **Add a test server.** Go to **Hosts → Add Host** or **Settings → SSH Config Import**. Connect manually and verify the SSH host fingerprint.
2. **Link it to a project.** In **Projects → New workspace**, select your local project folder. For this first test, link only the test server.
3. **Choose permissions.** To review every request, select **Ask every time**, turn off auto-connect, and clear all options under **Auto-approve read-only inspections**.
4. **Enable Privacy Shield.** In **Privacy → Rules & model**, select **Built-in rules**, include the test server, and save.
5. **Connect your agent.** In **AI Setup**, choose your tool and click **Install to selected**. Keep WingSH open and start a new chat in the project folder.

<details>
<summary>See where to install the Skill</summary>

![AI Setup showing tool selection and Skill installation](docs/images/wingsh-ai-setup-en.png)

</details>

**First, check what your agent can access:**

> Use WingSH to list the servers available to this project. Don't connect or run remote commands.

If the list doesn't match your test server, [check project access](docs/guide.md#project-access) before continuing. Once it matches, try a read-only task:

> Use WingSH to report the hostname and disk usage of the test server. Don't change or delete any files.

Check the hostname and disk usage in the reply. You can review the operation in **Jobs** in WingSH.

## Security and privacy

- **Which servers can the agent reach?** [Project access](docs/guide.md#project-access) applies only to requests through WingSH. It doesn't restrict other tools.
- **Who can run commands?** Permission to connect is separate from permission to execute commands. To enter a verification code privately, select **Hide screen while assisting** before you [take over](docs/guide.md#permissions-and-terminal-handoff).
- **What can the agent see?** [Privacy Shield](docs/guide.md#privacy-shield) protects the hosts you select. See what was masked under **Alias mappings**. Anything it misses still reaches your AI tool. WingSH handles SSH authentication locally.

## User guide

[Connection and Skill checks](docs/guide.md#connection-checks) · [Example prompts](docs/guide.md#example-prompts) · [Accounts and SSH credentials](docs/guide.md#accounts-and-ssh-credentials) · [Job recovery](docs/guide.md#job-recovery) · [File backups and rollback](docs/guide.md#file-backups-and-rollback)

## Get involved

[Build from source](docs/build.md) · [Contribute](CONTRIBUTING.md) · [Report an issue](https://github.com/recardo520/WingSH/issues) · [Report a vulnerability privately](SECURITY.md)

### Contributors

Thanks to everyone who contributes code, documentation, bug reports, and ideas to WingSH.

[![WingSH contributors](https://contrib.rocks/image?repo=recardo520/WingSH)](https://github.com/recardo520/WingSH/graphs/contributors)

## Friend links

- [LINUX DO](https://linux.do/)

### License

Copyright (c) 2026 WingSH contributors

WingSH is licensed under the [GNU General Public License version 3](LICENSE) (`GPL-3.0-only`). Commercial use, modification, and redistribution are permitted under its terms. When distributing WingSH or a modified version covered by the license, retain copyright and license notices and follow the GPLv3 distribution requirements. When distributing binaries such as installers, provide the corresponding source code or a way to obtain it as required by the license.

Third-party dependencies and assets remain subject to their own licenses.

### Acknowledgments

Thanks to the authors and contributors of these projects:

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

Special thanks to [Steve Krug](https://sensible.com/) and [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/).

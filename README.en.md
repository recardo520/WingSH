<div align="center">

<img src="assets/icon/appicon.png" width="88" height="88" alt="WingSH logo">

# WingSH

[简体中文](README.md) | **English**

**Let your AI agent work on your servers without handing over your SSH keys.**

WingSH is a desktop SSH client for Claude Code, Codex, and other coding agents.<br>
Automate deployments and repairs, limit access by project, and let agents work with aliases instead of sensitive server data.

[Install](#install) · [Quick start](#quick-start) · [AI tools](#supported-ai-tools) · [Privacy Shield](#privacy-shield) · [Build from source](#build-from-source)

<sub>macOS · Windows · Linux &nbsp; / &nbsp; GPL-3.0-only</sub>

</div>

> Staging has been returning 502s since the last deploy. Find the cause, fix it, then hit the health endpoint and tell me which status code it returns.

![An agent on web-01 corrects the upstream port, checks and reloads Nginx, and gets HTTP 200 from the health endpoint](docs/images/wingsh-workspace.png)

<p align="center"><sub>Demo environment · Upstream port changed from 8081 to 8080. Nginx configuration passed. Health check: HTTP 200.</sub></p>

## From a 502 to a verified fix

- **Run the whole task.** Enable **Auto-run** and **Allow AI on-demand auto-connect** on staging. Your agent can connect, inspect logs, change the configuration, and send another request to verify recovery. Watch it work or [take over the terminal](#permissions-and-terminal-handoff) at any time.
- **Keep secrets out of the conversation.** [Enable Privacy Shield](#privacy-shield) to replace detected passwords, API keys, and internal addresses with aliases. Your agent can reuse an alias. WingSH checks permissions and resolves it locally before execution.
- **Scope access by project.** Start a conversation in `~/work/site` and WingSH limits the agent to the hosts assigned to that directory’s project. A production server assigned exclusively to another project stays out of reach, even if it's saved in the same app.

## Install

Download the installer for your platform from [GitHub Releases](https://github.com/recardo520/WingSH/releases/latest) or [build from source](#build-from-source).

**Upgrading from v1.0.1?** Manually install v1.0.2 or later once. Official builds then check for updates automatically. You still decide when to download and install them.

<details>
<summary><strong>Installation and updates by platform</strong></summary>

| Platform | Installation |
| --- | --- |
| macOS | Open the `.dmg` and drag `WingSH.app` to Applications. The app targets macOS 13.0 or later. Local builds use an ad hoc signature and are not notarized. |
| Windows x64 | Run the installer ending in `-windows-x64-Setup.exe`, then open WingSH from the Start menu. |
| Linux amd64 / arm64 | Install the `.deb` or `.rpm` with your package manager, or make the `.AppImage` executable and run it. Runtime dependencies include GTK 4 and WebKitGTK 6.0. |

**Updates:** Builds with updates enabled check GitHub Releases once a day. In **Settings → Software Update**, you can turn off automatic checks, check manually, or skip a version. WingSH verifies the installer after downloading it. Close active terminals and wait for transfers and jobs to finish before quitting and installing the update. WingSH won't overwrite a Skill you've edited. Review the differences in **AI Setup**.

</details>

## Quick start

> [!IMPORTANT]
> **Privacy Shield is off by default.** Before your agent reads server logs or files, go to **Privacy → Rules & model**, enable protection, and check that it covers the target host.

1. **Connect to a test server.** Under **Hosts**, add your test servers (for example, `web-01` and `api-01`) or import your SSH config. Connect manually once to verify the host key fingerprint. Start with **Ask every time** and leave auto-connect off.
2. **Assign hosts to a project.** In **Projects**, create a project and select your local code directory, such as `~/work/site`. Select only the hosts it needs, for example `web-01` and `api-01`.
3. **Connect your AI tool.** In **AI Setup**, install the local `wingsh` CLI and the [WingSH Skill](skills/wingsh/SKILL.md) for Claude Code, Codex, or another tool. WingSH doesn't need a separate chat model or API key.
4. **Verify access.** Leave WingSH running and start a conversation in `~/work/site`. Use the prompt in **AI Setup → First test** or ask:

> Use WingSH to list the servers available to this project. Don't connect to them or run remote commands yet.

With the setup above, only `web-01` and `api-01` should appear. If you see other hosts, check the project directory, host assignments, and session authorization before continuing.

<details>
<summary><strong>SSH, Skill installation, and CLI checks</strong></summary>

WingSH supports password, private key, and SSH agent authentication. Configure a jump host in the host settings if needed. The CLI talks to the desktop app. The Skill tells your agent how to request operations, interpret results, and resume a job.

- Choose **Install globally** to share the Skill across tools. If a tool doesn't read the shared directory, install the Skill in that tool's own directory instead.
- If you just updated `PATH`, reopen your terminal or AI tool, then check the CLI status in **AI Setup**.

Run these commands in the same project directory:

```sh
wingsh version --json
wingsh status --json
wingsh ls --json
```

`version` shows local CLI build information only. `status` checks the desktop connection. `ls` lists hosts in the current project. If the CLI works but your agent doesn't use it, check that the conversation has loaded the Skill and that the tool can run local commands.

</details>

## Privacy Shield

With protection enabled, WingSH processes command output, file contents, and terminal screens on your computer before returning them to the agent. Here's what a database connection error looks like with credential and network protection enabled:

| Server output | What the agent sees |
| --- | --- |
| `password: ExamplePass789` | `password: sx-sec-k3v6x2mq7n4p` |
| `db_host: 10.24.8.15` | `db_host: sx-ip4p-i44r4cpkftxh` |
| `db_port: 5432` | `db_port: 5432` |
| `error: connection refused` | `error: connection refused` |

**How can the agent check an address it can't see?** It can use `sx-ip4p-i44r4cpkftxh` to check port `5432`. WingSH verifies the host, permissions, and intended use, then resolves the alias to `10.24.8.15` locally before running the check over SSH. You never have to paste the address into chat.

Open **Privacy → Rules & model**. Choose **Built-in rules** or **Rules + Local model**, then select all hosts, production hosts only, or specific hosts. Built-in rules don't require a model download. Privacy settings are independent of projects, so switching projects doesn't change which hosts are protected.

Detection can miss sensitive values or flag harmless ones. Anything WingSH doesn't redact still reaches your AI tool. WingSH doesn't control how that tool handles the data afterward.

<details>
<summary><strong>Alias scope, expiration, and model limitations</strong></summary>

Credential aliases work only on the host they came from. Network address aliases can work across protected hosts when policy permits.

- **What should I configure myself?** The defaults don't hide every public domain or unlabelled encoded string. Add internal project names, domains, and other terms in bulk under **Custom terms**. Matching is case-sensitive and preserves spaces. Review the results in **Mappings**.
- **How long do aliases last?** WingSH keeps mappings in local memory only. By default, they expire after 12 hours of inactivity. Capacity limits may evict them sooner. After restarting WingSH, read the protected content again. Aliases from previews and diagnostic reports can't be used to run operations.
- **What if the model is unavailable?** WingSH blocks reads that require a model if it isn't ready or fails verification. Check the model status. `model_partial=true` means the model scanned only part of the content. The rest went through rules alone.

</details>

## Permissions and terminal handoff

Set a policy for each host. **Permission to connect is separate from permission to run commands.**

| What you want | Host settings |
| --- | --- |
| Let the agent work unattended | Choose **Auto-run**. To let the agent establish connections too, enable **Allow AI on-demand auto-connect**. You'll still need to verify new host fingerprints, supply missing credentials, and complete multi-factor authentication. |
| Review each request | Choose **Ask every time** to review the target, command, or file diff in the desktop app. You can separately allow specific read-only checks. |
| Approve a maintenance window | Use **Temporary grant** for new commands, selected checks, or file changes. It doesn't approve pending requests or grant interactive terminal control. Revoke it at any time. It ends when it expires or WingSH restarts. |
| Use SSH without AI | Choose **AI disabled**. You can still use the desktop terminal and SFTP manually. |

**To enter a verification code privately**, select **Hide screen while assisting**, then click **Take over**. The agent can't type while you have control or retrieve hidden content from terminal history. Click **Let AI continue** when you're done. The agent must read the screen again. WingSH won't replay blocked input.

<details>
<summary><strong>Project matching and shared hosts</strong></summary>

On first access, WingSH checks the local CLI process's actual working directory and chooses the most specific matching project. If nothing matches, select a project in the desktop app. Once the session is bound to a project, changing directories or passing `--all` won't expand its access.

Project permissions apply only to requests made through WingSH. They aren't an operating system sandbox. Projects that share a host also share its jobs and terminals. To isolate environments, use separate host entries and access permissions.

</details>

## Supported AI tools

**AI Setup** can install or update the Skill directly for **26 tools**. WingSH lists detected tools separately and shows the Skill's source and installation path.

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

WingSH also provides plugin import instructions for **Doubao**, which isn't included in the 26 tools above. Importing the Skill doesn't connect Doubao to the local CLI. For any tool, use **First test** to confirm that the current conversation has loaded the Skill and can run local commands.

## Screenshots

You can also use WingSH without an AI account. The desktop app includes tabbed SSH terminals, session replay, SFTP folder transfers, resource monitoring, file diffs, and redaction report exports.

<table>
<tr>
<td align="center" width="50%">
<a href="docs/images/wingsh-ai-setup.png"><img src="docs/images/wingsh-ai-setup.png" width="440" alt="AI Setup showing CLI status, detected tools, and Skill installation options"></a><br>
<strong>AI Setup</strong><br><sub>Check the CLI and manage shared or tool-specific Skills.</sub>
</td>
<td align="center" width="50%">
<a href="docs/images/wingsh-privacy.png"><img src="docs/images/wingsh-privacy.png" width="440" alt="Privacy Shield showing redactions, alias lookups, and sensitive data types"></a><br>
<strong>Privacy Shield</strong><br><sub>See what WingSH redacted and when it restored aliases.</sub>
</td>
</tr>
<tr>
<td align="center">
<a href="docs/images/wingsh-files.png"><img src="docs/images/wingsh-files.png" width="440" alt="SFTP browser showing remote directories, permissions, and transfers"></a><br>
<strong>Remote files</strong><br><sub>Browse directories and transfer files or folders over SFTP.</sub>
</td>
<td align="center">
<a href="docs/images/wingsh-file-edit.png"><img src="docs/images/wingsh-file-edit.png" width="440" alt="File editor showing a diff before saving changes"></a><br>
<strong>File editing</strong><br><sub>Review diffs, validate changes, and keep encrypted backups for rollback.</sub>
</td>
</tr>
</table>

## Everyday tasks and recovery

| Task | Example prompt |
| --- | --- |
| Check multiple hosts | “Check disk and memory only on `web-01` and `api-01`. List problems by host. Don't delete any files.” |
| Edit a configuration | “Compare the current settings with the planned values. Change only the connection pool limit. Validate the saved configuration without restarting the service.” |
| Deploy an app | “Use the project's existing process to deploy the build to staging. Verify the running version and health endpoint. If a step fails, tell me where it stopped.” |
| Resume after an interruption | “Find the previous job and read the rest of its output. Don't deploy again.” |

<details>
<summary><strong>How do I avoid running a job twice after a timeout?</strong></summary>

A timeout means the wait ended, not necessarily that the remote job failed. If you have a job ID, query that job. If you don't know whether the original request was accepted, look up its receipt using the original idempotency key. Replace the placeholders with the original request's values:

```sh
wingsh job JOB_ID --wait --timeout 60s --json
wingsh jobs --host HOST --idempotency-key ORIGINAL_KEY --json
```

The CLI's `recovery` field suggests the next step. If the status is `unknown`, compare the job history with the actual server state before retrying. Acknowledging a cancellation request doesn't mean the remote process has exited. Restarting WingSH doesn't rerun jobs.

</details>

<details>
<summary><strong>Which file changes can I roll back?</strong></summary>

For managed text edits, WingSH checks the original file's hash and metadata and saves an encrypted local backup. If someone else changed the file, read it again and compare versions instead of overwriting their changes. In **Jobs → File backups**, search by project, time, or path to review a diff or start a rollback. WingSH checks the remote file again before restoring it.

- AI text edits are limited to 256 KiB. Managed edits and rollbacks require Python 3 on the remote host. The total backup limit is 2 GiB.
- Binary uploads use chunks sized to fit the available staging space. They don't get the backup and rollback support of managed text edits. AI binary downloads are limited to 16 MiB and are blocked on protected hosts.
- Editing files directly in a terminal doesn't create these backups.

</details>

<details>
<summary><strong>Do I need a separate AI API key? Where are SSH credentials stored?</strong></summary>

You don't need to configure a chat model in WingSH. Your AI tool manages your account and model. The optional local privacy model only detects sensitive content.

WingSH handles SSH authentication locally. The CLI has no interface for exporting SSH credentials. WingSH encrypts saved passwords, passphrases, and managed private keys. When backing up or migrating local data, keep both the database and its matching `master.key` secure. Without the original key, you can't open the existing database.

</details>

## Build from source

Use the Go toolchain specified in [go.mod](go.mod) (1.26.11). The frontend has been tested with Node.js 22.22.0 and npm. WingSH uses Wails 3.1.0 for the desktop app and React, TypeScript, Vite, and xterm.js for the frontend.

| Target | Additional requirements |
| --- | --- |
| macOS | Xcode Command Line Tools and Python 3.9 or later. The first build installs pinned dependencies for the Finder layout in the project cache. Quit `bin/WingSH.app` before rebuilding. |
| Windows x64 | NSIS (`makensis`) and 7-Zip (`7zz` or `7z`). You can also build Windows installers on macOS or Linux. |
| Linux | Debian or Ubuntu matching the target architecture, GTK 4 and WebKitGTK 6.0 development packages, the Wails 3.1.0 CLI (`wails3`), Python 3, `unsquashfs`, `mksquashfs`, and `dpkg-query`. |

For a first build, clone the repository and run the build tool from its root:

```sh
git clone https://github.com/recardo520/WingSH.git
cd WingSH
go run ./tools/build
```

The [build tool](tools/build/main.go) runs `npm ci` and the frontend production build, compiles the desktop app, CLI, and privacy model worker, and generates third-party license notices. It verifies the installers in `bin/releases/` and prints their SHA-256 checksums.

On an Apple Silicon Mac with both sets of packaging tools installed, you can build the macOS and Windows x64 installers together:

```sh
go run ./tools/build -target darwin/arm64,windows/amd64
```

<details>
<summary><strong>Tests and checks</strong></summary>

Build the frontend first after cloning the repository. The Go desktop package embeds `frontend/dist`, so the full Go test suite requires that directory.

```sh
npm --prefix frontend ci
npm --prefix frontend run build
npm --prefix frontend test
go test ./...
(cd third_party/vt && go test ./...)
```

Browser regression tests use Playwright from the development dependencies. Set `WINGSH_CHROME` to the Chrome executable path and run `npm --prefix frontend run test:ui`. You can also set `WINGSH_PLAYWRIGHT_MODULE` to an existing Playwright module. Native SSH, Docker, and local model integration tests require separate setup.

</details>

<details>
<summary><strong>Maintainers: packaging, signing updates, and GitHub Actions</strong></summary>

**Publish a build with update checks**

Source builds don't check for updates by default. To enable updates, use the same public GitHub repository and Ed25519 key pair **from the first release**. Users of earlier builds without update support need to install an update-enabled build manually once. You don't need a separate update server or a GitHub token on the client.

```sh
# Run once. Back up the private key outside the repository. Only the public key is printed.
go run ./tools/release -generate-key -key "$HOME/wingsh-release.key"

# For each release, replace OWNER/REPO, prepare UTF-8 release notes, and adjust the targets.
go run ./tools/release -repo OWNER/REPO -key "$HOME/wingsh-release.key" \
  -notes release-notes.txt -target darwin/arm64,windows/amd64
```

1. Before releasing, update `AppVersion` in `internal/protocol/protocol.go` and the app versions in `frontend/package.json` and `frontend/package-lock.json` together. Use `major.minor.patch`. The release tool embeds the repository and public key, builds the installers, and signs the update manifest.
2. Create a GitHub release tagged `v<version>`. Upload the installers listed by the tool and `wingsh-update.json` without renaming them. Publish it as **Latest**. Alternatively, push the tag first and add `-draft` to the release command to upload a draft using an authenticated GitHub CLI. Review it and publish manually. **Never upload the private key.**
3. When building on multiple machines, give each builder only the public key: `go run ./tools/build -update-repo OWNER/REPO -update-public-key PUBLIC_KEY`. Collect the final installers on the signing machine. Replace `-target ...` in the release command with the explicit installer paths. Complete any platform code signing or notarization before signing the manifest. Don't modify the installers afterward.

**GitHub Actions**

[CI](.github/workflows/ci.yml) builds and runs platform-specific checks on Linux, macOS, and Windows for pull requests and pushes to `main`. Pushing a `v<version>` tag matching the app version also triggers packaging after all checks pass. Download the installers from the workflow run within 14 days. CI doesn't publish a GitHub release.

The official repository pins its update public key in the CI workflow. To enable updates in a fork, set the fork's `WINGSH_UPDATE_PUBLIC_KEY` Actions variable to the **public key** before pushing the tag. The build uses the current repository as the update source. Download and extract the artifacts, then sign the manifest locally as described in step 3 above. **Keep the private key on the signing machine.**

</details>

## Contributing and security

- [WingSH Skill](skills/wingsh/SKILL.md): CLI examples, file changes, terminal handoff, and job recovery.
- [Contributing](CONTRIBUTING.md): reporting issues, running local checks, and submitting pull requests.
- [Security policy](SECURITY.md): how to report vulnerabilities or sensitive data leaks privately. Please don't post them in public issues.

## License

Copyright (c) 2026 WingSH contributors

WingSH is licensed under the [GNU General Public License version 3](LICENSE) (`GPL-3.0-only`). Commercial use, modification, and redistribution are permitted under its terms. When distributing WingSH or a modified version covered by the license, retain copyright and license notices and follow the GPLv3 distribution requirements. When distributing binaries such as installers, provide the corresponding source code or a way to obtain it as required by the license.

Third-party dependencies and assets remain subject to their own licenses.

## Acknowledgments

Thanks to the authors and contributors of these projects:

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

Special thanks to [Steve Krug](https://sensible.com/) and [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/).

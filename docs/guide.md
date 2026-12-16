[WingSH](../README.md) / **English** · [简体中文](guide.zh-CN.md)

# WingSH user guide

[Installation and updates](#installation-and-updates) · [Connection checks](#connection-checks) · [Example prompts](#example-prompts) · [Project access](#project-access) · [Privacy Shield](#privacy-shield) · [Permissions and terminal handoff](#permissions-and-terminal-handoff) · [Accounts and SSH credentials](#accounts-and-ssh-credentials) · [Job recovery](#job-recovery) · [File backups and rollback](#file-backups-and-rollback) · [Screenshots](#screenshots)

## Installation and updates

[Download WingSH](https://github.com/recardo520/WingSH/releases/latest)

- **macOS 13+ · Apple Silicon** · `.dmg` — Drag WingSH into Applications. The official build is ad hoc signed and not notarized by Apple.
- **Windows · x64** · `Setup.exe` — Run the installer and open WingSH from the Start menu.
- **Linux · x86-64** · `.deb`, `.rpm` or `.AppImage` — Use your package manager or make the AppImage executable. GTK 4 and WebKitGTK 6.0 are required.

For Intel Macs or ARM64 Linux, see [Build from source](build.md). To verify a manual download, compare its SHA-256 with `SHA256SUMS.txt` from the same release.

Official builds check for updates daily by default. In **Settings → About**, you can see the installed version, check for updates manually, or disable automatic checks. You decide when to download and install. Review changes to the Skill separately in **AI Setup**.

## Connection checks

WingSH supports password, private key, and SSH agent authentication. Configure a jump host in the host settings if needed. WingSH sets up its bundled CLI when you install the [Skill](../skills/wingsh/SKILL.md). The CLI talks to the desktop app. The Skill tells your agent how to request operations, interpret results, and resume a job.

- Choose **Install globally** to share the Skill across tools. If a tool doesn't read the shared directory, install the Skill in that tool's own directory instead.
- If you just updated `PATH`, reopen your terminal or AI tool, then check the CLI status in **AI Setup**.

Run these commands in the same project directory:

```sh
wingsh version --json
wingsh status --json
wingsh ls --json
```

`version` shows local CLI build information only. `status` checks the desktop connection. `ls` lists hosts in the current project. If the CLI works but your agent doesn't use it, check that the conversation has loaded the Skill and that the tool can run local commands.

WingSH also provides plugin import instructions for **Doubao**, which isn't included in the [26 tools with direct installation](../README.md#supported-ai-tools). Importing the Skill doesn't connect Doubao to the local CLI. For any tool, use **First test** to confirm that the current conversation has loaded the Skill and can run local commands.

## Example prompts

| Task | Example prompt |
| --- | --- |
| Find files | “Find last week's PDF reports in the reports folder. List their paths and sizes without reading the contents.” |
| Check multiple hosts | “Check disk and memory only on `web-01` and `api-01`. List problems by host. Don't delete any files.” |
| Edit a configuration | “Compare the current settings with the planned values. Change only the connection pool limit. Validate the saved configuration without restarting the service.” |
| Deploy an app | “Use the project's existing process to deploy the build to staging. Verify the running version and health endpoint. If a step fails, tell me where it stopped.” |
| Resume after an interruption | “Find the previous job and read the rest of its output. Don't run it again.” |

## Project access

On first access, WingSH checks the local CLI process's actual working directory and chooses the most specific matching project. If nothing matches, select a project in the desktop app. Once the session is bound to a project, changing directories or passing `--all` won't expand its access.

Project permissions apply only to requests made through WingSH. They aren't an operating system sandbox. Projects that share a host also share its jobs and terminals. To isolate environments, use separate host entries and access permissions.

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

### Alias scope and limits

Credential aliases work only on the host they came from. Network address aliases can work across protected hosts when policy permits.

- **What should I configure myself?** The defaults don't hide every public domain or unlabelled encoded string. Add internal project names, domains, and other terms in bulk under **Custom terms**. Matching is case-sensitive and preserves spaces. Review the results in **Alias mappings**.
- **How long do aliases last?** WingSH keeps mappings in local memory only. By default, they expire after 12 hours of inactivity. Capacity limits may evict them sooner. After restarting WingSH, read the protected content again. Aliases from previews and diagnostic reports can't be used to run operations.
- **What if the model is unavailable?** WingSH blocks reads that require a model if it isn't ready or fails verification. Check the model status. `model_partial=true` means the model scanned only part of the content. The rest went through rules alone.

## Permissions and terminal handoff

Set a policy for each host. **Permission to connect is separate from permission to run commands.**

| What you want | Host settings |
| --- | --- |
| Let the agent work unattended | Choose **Auto-run**. To let the agent establish connections too, enable **Allow AI on-demand auto-connect**. You'll still need to verify new host fingerprints, supply missing credentials, and complete multi-factor authentication. |
| Review each request | Choose **Ask every time** to review the target, command, or file diff in the desktop app. You can separately allow specific read-only checks. |
| Approve a maintenance window | Use **Temporary grant** for new commands, selected checks, or file changes. It doesn't approve pending requests or grant interactive terminal control. Revoke it at any time. It ends when it expires or WingSH restarts. |
| Use SSH without AI | Choose **AI disabled**. You can still use the desktop terminal and SFTP manually. |

**To enter a verification code privately**, select **Hide screen while assisting**, then click **Take over**. The agent can't type while you have control or retrieve hidden content from terminal history. Click **Let AI continue** when you're done. The agent must read the screen again. WingSH won't replay blocked input.

## Accounts and SSH credentials

You don't need to configure a chat model in WingSH. Your AI tool manages your account and model. The optional local privacy model only detects sensitive content.

WingSH handles SSH authentication locally. The CLI has no interface for exporting SSH credentials. WingSH encrypts saved passwords, passphrases, and managed private keys. When backing up or migrating local data, keep both the database and its matching `master.key` secure. Without the original key, you can't open the existing database.

## Job recovery

A timeout means the wait ended, not necessarily that the remote job failed. If you have a job ID, query that job. If you don't know whether the original request was accepted, look up its receipt using the original idempotency key. Replace the placeholders with the original request's values:

```sh
wingsh job JOB_ID --wait --timeout 60s --json
wingsh jobs --host HOST --idempotency-key ORIGINAL_KEY --json
```

The CLI's `recovery` field suggests the next step. If the status is `unknown`, compare the job history with the actual server state before retrying. Acknowledging a cancellation request doesn't mean the remote process has exited. Restarting WingSH doesn't rerun jobs.

## File backups and rollback

For managed text edits, WingSH checks the original file's hash and metadata and saves an encrypted local backup. If someone else changed the file, read it again and compare versions instead of overwriting their changes. In **Jobs → File backups**, search by project, time, or path to review a diff or start a rollback. WingSH checks the remote file again before restoring it.

- AI text edits are limited to 256 KiB. Managed edits and rollbacks require Python 3 on the remote host. The total backup limit is 2 GiB.
- Binary uploads use 512 KiB chunks and require enough free staging space. They don't get the backup and rollback support of managed text edits. AI binary downloads are limited to 16 MiB and are blocked on protected hosts.
- Editing files directly in a terminal doesn't create these backups.

## Screenshots

You can also use WingSH without an AI account. The desktop app includes tabbed SSH terminals, session replay, SFTP folder transfers, resource monitoring, file diffs, and redaction report exports.

<table>
<tr>
<td align="center" width="50%">
<a href="images/wingsh-ai-setup-en.png"><img src="images/wingsh-ai-setup-en.png" width="440" alt="AI Setup showing CLI status, detected tools, and Skill installation options"></a><br>
<strong>AI Setup</strong><br><sub>Check the CLI and manage shared or tool-specific Skills.</sub>
</td>
<td align="center" width="50%">
<a href="images/wingsh-privacy.png"><img src="images/wingsh-privacy.png" width="440" alt="Privacy Shield showing redactions, alias lookups, and sensitive data types"></a><br>
<strong>Privacy Shield</strong><br><sub>See what WingSH redacted and when it restored aliases.</sub>
</td>
</tr>
<tr>
<td align="center">
<a href="images/wingsh-files.png"><img src="images/wingsh-files.png" width="440" alt="SFTP browser showing remote directories, permissions, and transfers"></a><br>
<strong>Remote files</strong><br><sub>Browse directories and transfer files or folders over SFTP.</sub>
</td>
<td align="center">
<a href="images/wingsh-file-edit.png"><img src="images/wingsh-file-edit.png" width="440" alt="File editor showing a diff before saving changes"></a><br>
<strong>File editing</strong><br><sub>Review diffs, validate changes, and keep encrypted backups for rollback.</sub>
</td>
</tr>
</table>

<div align="center">

<img src="assets/icon/appicon.png" width="80" height="80" alt="WingSH Logo">

# WingSH

**简体中文** | [English](README.md)

**一句话，让 AI 操控服务器。**

WingSH 是一款开源桌面 SSH 客户端。<br>
装一个 Skill，让你常用的 AI 直接部署应用、巡检服务器、排查故障、修复并验证结果。

**AI 全自动操作 · 服务器隐私脱敏 · 项目级主机隔离**

[下载 WingSH](https://github.com/recardo520/WingSH/releases/latest) · [快速开始](#快速开始) · [支持的 AI 工具](#支持的-ai-工具) · [界面预览](#界面预览) · [源码构建](#源码构建)

[![CI 状态](https://img.shields.io/github/actions/workflow/status/recardo520/WingSH/ci.yml?branch=main&event=push&label=CI&style=flat-square)](https://github.com/recardo520/WingSH/actions/workflows/ci.yml?query=branch%3Amain) [![版本](https://img.shields.io/github/v/release/recardo520/WingSH?display_name=tag&label=%E7%89%88%E6%9C%AC&style=flat-square)](https://github.com/recardo520/WingSH/releases/latest) [![总下载量](https://img.shields.io/github/downloads/recardo520/WingSH/total?label=%E4%B8%8B%E8%BD%BD%E9%87%8F&style=flat-square)](https://github.com/recardo520/WingSH/releases) [![支持的 AI 工具](https://img.shields.io/badge/AI%20%E5%B7%A5%E5%85%B7-26-blue?style=flat-square)](#支持的-ai-工具) [![许可证](https://img.shields.io/github/license/recardo520/WingSH?style=flat-square)](LICENSE) [![支持平台](https://img.shields.io/badge/%E5%B9%B3%E5%8F%B0-macOS%20%7C%20Windows%20%7C%20Linux-blue?style=flat-square)](#界面预览)

</div>

https://github.com/user-attachments/assets/39945825-8281-4bdf-8e03-59362df7135d

## 还在把 AI 给的命令，一条条粘贴到服务器上？

### 从执行到验证，AI 全程自动完成

不用再把日志贴给 AI，等它给出命令，执行完再把结果贴回去。开启自动执行和按需自动连接后，你只需要说出目标。AI 直接通过 SSH 查看服务器状态，根据执行结果决定下一步，修复后再检查服务是否真的恢复。

### 服务器隐私脱敏，AI 用代号继续操作

开启[隐私防护](#隐私防护)后，WingSH 在本机把服务器输出中识别到的数据库密码、API 密钥、登录凭证、服务器 IP 和客户手机号等替换成代号。

AI 在下一条命令里直接使用代号。执行前，WingSH 核对目标主机、权限和用途，确认无误后在本机将代号还原。你不用把原文补发给 AI，也不用把 SSH 密码或私钥交给它。

### 不同项目，各用各的服务器

官网、商城、账务系统可以各自绑定不同的服务器。WingSH 根据工作目录自动识别当前项目，把 AI 会话限定在这个项目授权的主机内。**在商城项目里，AI 无法通过 WingSH 操作只分配给账务系统的服务器。**

## 继续用你熟悉的工具

- **随时接管，再交还 AI。** 实时查看执行过程，遇到验证码等需要本人处理的步骤，接管终端，处理完点「让 AI 继续」。每台主机都能单独设置[自动执行、逐条审批或禁止 AI](#权限与人工接管)。
- **接入你常用的 AI，只需一个 Skill。** 在 WingSH 里选择 Claude Code、Codex、Gemini CLI 等[支持的工具](#支持的-ai-工具)，安装 Skill 即可沿用已有的 AI 账号，无需另配 API 密钥。
- **想自己连服务器？不用换工具。** 在 macOS、Windows 和 Linux 上，直接用多标签 SSH 终端、SFTP 文件传输和资源监控，不用启动 AI。

## 快速开始

[获取 WingSH](https://github.com/recardo520/WingSH/releases/latest) · macOS（Apple Silicon） / Windows（x64） / Linux（x86-64）

<details>
<summary><strong>各平台安装与软件更新</strong></summary>

| 平台 | 选择文件 | 安装方式 |
| --- | --- | --- |
| macOS 13+ · Apple Silicon | `.dmg` | 将 WingSH 拖入「应用程序」。官方包使用临时签名，未经 Apple 公证。 |
| Windows · x64 | `Setup.exe` | 运行安装程序，安装后从开始菜单启动。 |
| Linux · x86-64 | `.deb`、`.rpm` 或 `.AppImage` | 用包管理器安装，或为 AppImage 添加执行权限。需要 GTK 4 和 WebKitGTK 6.0。 |

Intel Mac 和 ARM64 Linux 请参考[源码构建](#源码构建)。手动下载后，可用同一版本的 `SHA256SUMS.txt` 核对安装包的 SHA-256。

官方版默认每天检查更新，下载和安装由你确认。可在「设置 → 软件更新」手动检查或关闭自动检查。Skill 在「AI 接入」中单独更新，替换前可以查看差异。

</details>

> [!IMPORTANT]
> **新建主机默认允许 AI 自动执行和按需自动连接。** 如需每次确认，请改选「逐条审批」，关闭自动连接，并取消「只读检查自动放行」中的勾选项。

1. **添加测试机。** 在「主机 → 添加主机」录入服务器，或通过「设置 → SSH 配置导入」导入已有配置。手动连接一次，核对 SSH 指纹。
2. **限定主机范围。** 在「项目」中点击「新建项目」，绑定本地项目目录，只勾选允许这个项目访问的服务器。
3. **开启隐私防护。** 防护默认关闭。在「隐私 → 规则与模型」选择「内置规则」，确认保护范围包含测试机后保存，再让 AI 读取日志或文件。
4. **给 AI 安装 Skill。** 打开「AI 接入」，勾选你使用的工具，点击「安装到所选工具」。WingSH 会安装 [Skill](skills/wingsh/SKILL.md)，并按需配置内置的 CLI。无需单独下载 CLI，也不用为 WingSH 另配 API 密钥。
5. **验证授权。** 保持 WingSH 运行，在项目目录里打开新的 AI 对话，复制「AI 接入 → 首次测试」里的指令，或直接说：

> 用 WingSH 列出当前项目能访问的服务器。先不要连接，也不要执行远程命令。

确认列表与项目授权的主机一致。如果出现其他主机，先检查项目目录、关联主机和会话授权。

<details>
<summary><strong>连接、Skill 安装与 CLI 自检</strong></summary>

WingSH 支持密码、私钥和 SSH Agent 认证。需要跳板机时，在主机配置中指定。CLI 负责与桌面端通信，Skill 告诉 AI 如何发起操作、判断结果和继续任务。

- 多个工具共用 Skill 时，可选择「安装到全局共享目录」。不读取共享目录的工具，改用专属目录安装。
- 如果刚刚更新了 `PATH`，重新打开终端或 AI 工具，再检查「AI 接入」里的 CLI 状态。

在同一项目目录中执行：

```sh
wingsh version --json
wingsh status --json
wingsh ls --json
```

`version` 只显示本地 CLI 构建信息；`status` 检查桌面连接；`ls` 列出当前项目的主机。若 CLI 可以使用但 AI 不会调用，检查对应工具是否加载了 Skill，以及它是否允许执行本机命令。

</details>

## 支持的 AI 工具

「AI 接入」支持为 [26 个工具](internal/desktop/skill_targets.go) 安装或更新 Skill。桌面端会区分已检测到的工具和其他可选工具，显示 Skill 的来源和安装路径。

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

**豆包**另提供插件导入指引，不计入上述 26 个工具。导入 Skill 不会自动连接本机 CLI。对任何工具，安装成功都不代表当前会话已加载 Skill 或具备本机命令执行权限，请用「首次测试」确认。

## 界面预览

桌面端也可以独立使用：多标签 SSH 终端、历史回放、SFTP 文件夹传输、资源状态、文件差异对比和脱敏报告导出都不需要 AI 账号。

![WingSH 工作区：查看 SSH 终端、AI 执行过程和服务器资源状态](docs/images/wingsh-workspace.png)

<table>
<tr>
<td align="center" width="50%">
<a href="docs/images/wingsh-ai-setup.png"><img src="docs/images/wingsh-ai-setup.png" width="440" alt="AI 接入：CLI 状态、工具检测和 Skill 安装"></a><br>
<strong>AI 接入</strong><br><sub>检查 CLI 状态，管理全局和工具专属的 Skill</sub>
</td>
<td align="center" width="50%">
<a href="docs/images/wingsh-privacy.png"><img src="docs/images/wingsh-privacy.png" width="440" alt="隐私防护：本机脱敏、代号还原与保护统计"></a><br>
<strong>隐私防护</strong><br><sub>查看替换次数、代号还原和敏感信息分布</sub>
</td>
</tr>
<tr>
<td align="center">
<a href="docs/images/wingsh-files.png"><img src="docs/images/wingsh-files.png" width="440" alt="SFTP 文件管理：远程目录、文件权限和上传下载"></a><br>
<strong>远程文件</strong><br><sub>浏览目录，上传、下载文件与文件夹</sub>
</td>
<td align="center">
<a href="docs/images/wingsh-file-edit.png"><img src="docs/images/wingsh-file-edit.png" width="440" alt="安全编辑：文件内容、修改对比与保存"></a><br>
<strong>安全编辑</strong><br><sub>检查差异，校验后保存，保留加密备份用于回滚</sub>
</td>
</tr>
</table>

## 隐私防护

启用防护后，WingSH 在本机处理即将返回给 AI 的命令输出、文件内容和终端屏幕。下面是同一段数据库连接错误在开启凭据和网络保护后的示例：

| 服务器返回 | AI 看到 |
| --- | --- |
| `password: ExamplePass789` | `password: sx-sec-k3v6x2mq7n4p` |
| `db_host: 10.24.8.15` | `db_host: sx-ip4p-i44r4cpkftxh` |
| `db_port: 5432` | `db_port: 5432` |
| `error: connection refused` | `error: connection refused` |

**AI 看不到原地址，怎么继续查？** 它可以直接用 `sx-ip4p-i44r4cpkftxh` 检查 `5432` 端口。WingSH 核对主机、权限和用途后，在本机把代号还原为 `10.24.8.15`，再通过 SSH 执行。你不需要把真实地址补发给 AI。

在 **「隐私 → 规则与模型」** 选择「内置规则」或「规则 + 本地模型」，再选择全部主机、仅生产主机或指定主机。内置规则无需下载模型。隐私配置独立于项目，切换项目不会自动改变保护范围。

识别可能遗漏或误判。未被替换的内容仍会返回给你使用的 AI 工具，WingSH 不控制该工具后续如何处理这些数据。

<details>
<summary><strong>代号的使用范围、有效期与模型限制</strong></summary>

凭据代号只能在来源主机使用；网络地址代号可以在符合策略的受保护主机之间使用。

- **哪些内容要额外配置？** 不会默认隐藏所有公开域名或无标签的编码字符串。内部项目名、特定域名等可以批量加入「自定义敏感词」。匹配区分大小写并保留空格，可在「替换明细」核对效果。
- **代号能用多久？** 映射仅存于本机内存，默认空闲 12 小时过期，也可能因容量限制提前失效。桌面重启后需重新读取受保护内容。预览和排障报告中的代号不能用于执行。
- **模型不可用怎么办？** 模型未就绪或校验失败会阻止相应读取，请先检查模型状态。`model_partial=true` 表示只有部分内容经过模型检测，其余部分仅经过规则处理。

</details>

## 权限与人工接管

每台主机单独设置策略。**允许连接不等于允许执行命令。**

| 场景 | 主机权限设置 |
| --- | --- |
| 连续执行 | 选「自动执行」。如果还希望 AI 自行建立连接，再开启「允许 AI 按需自动连接」。首次信任指纹、补充凭据或多因素认证仍需本人处理。 |
| 逐项确认 | 选「逐条审批」，在桌面检查目标、命令或文件差异。可单独放行指定的只读巡检。 |
| 临时维护 | 开启「限时免确认」。它适用于新提交的命令、巡检和文件变更，不批准旧申请，也不授予交互终端控制权。可随时撤销，到期或应用重启后结束。 |
| 仅限手动 | 选「禁止 AI」，仍可手动使用桌面终端和 SFTP。 |

**需要输入验证码时**，勾选「协助时隐藏屏幕」，点击「我来处理」。此时 AI 不能继续输入，也不能从终端历史补读隐藏内容。完成后点击「让 AI 继续」，AI 需要重新读取屏幕，之前被拦截的输入不会自动重放。

<details>
<summary><strong>项目匹配与共享主机的边界</strong></summary>

AI 首次访问时，WingSH 核验本机 CLI 进程的实际工作目录，匹配最具体的项目。会话绑定后，切换目录或传入 `--all` 都不会扩大范围。没有匹配项目时，回到桌面选择。

项目限制只约束通过 WingSH 发起的操作，不是操作系统沙箱。多个项目关联同一台主机时，也会共享该主机的任务和终端。需要隔离的环境请分别配置主机和访问权限。

</details>

## 日常操作与恢复

<details>
<summary><strong>巡检、配置修改、部署和任务恢复的提示词示例</strong></summary>

| 场景 | 可以直接对 AI 说 |
| --- | --- |
| 多机巡检 | “只检查 `web-01` 和 `api-01` 的磁盘、内存，按主机列出异常。不要清理文件。” |
| 配置修改 | “先对比当前配置和计划值，只调整连接池上限。保存后验证配置，不要重启服务。” |
| 应用部署 | “按项目现有流程把构建产物部署到测试机。核对运行版本和健康接口，失败时先报告执行到哪一步。” |
| 中断后继续 | “先查询刚才的任务，接着读剩余输出。不要重新部署。” |

</details>

<details>
<summary><strong>任务等待超时，怎么避免重复执行？</strong></summary>

等待超时不代表远端任务失败。已有任务 ID 时查询原任务；提交结果不确定时，用原幂等键查找回执。将下面的占位符替换为原任务的信息：

```sh
wingsh job JOB_ID --wait --timeout 60s --json
wingsh jobs --host HOST --idempotency-key ORIGINAL_KEY --json
```

CLI 的 `recovery` 字段会提示下一步。若状态为 `unknown`，先核对任务记录与服务器实际状态。取消请求已送达也不等于远端进程已退出。桌面重启不会自动重跑任务。

</details>

<details>
<summary><strong>哪些文件修改可以回滚？</strong></summary>

受控文本编辑会校验原文件哈希和元数据，在本机保留加密备份。文件已被别人修改时，应重新读取并比较，不要覆盖冲突。在「任务 → 管理文件备份」中可按项目、时间和路径查找备份，查看差异或发起回滚。回滚前会再次校验远端文件。

- AI 文本编辑限 256 KiB，受控编辑和回滚需要远端 Python 3。备份总容量上限为 2 GiB。
- 二进制上传按 512 KiB 分块，需有足够的暂存空间，不提供文本编辑的备份回滚。AI 二进制下载限 16 MiB，受保护主机禁止此类下载。
- 直接在终端中修改文件不会自动生成上述编辑备份。

</details>

<details>
<summary><strong>WingSH 需要单独的 AI API Key 吗？SSH 密钥放在哪里？</strong></summary>

不需要为 WingSH 单独配置对话模型。AI 账号和模型由你选用的工具管理。可选的本地隐私模型只负责识别敏感内容。

WingSH 在本机完成 SSH 认证，CLI 不提供导出认证凭据的接口。密码、口令和托管私钥加密保存。备份或迁移本机数据时，请妥善保管数据库与配套的 `master.key`，缺失原密钥将无法打开已有数据库。

</details>

## 源码构建

普通源码构建默认不检查更新，需配置更新源和公钥才可启用。

项目使用 [go.mod](go.mod) 指定的 Go 工具链（1.26.11），前端已在 Node.js 22.22.0 和 npm 环境下验证。桌面端使用 Wails 3.1.0，前端使用 React、TypeScript、Vite 和 xterm.js。构建前先准备目标平台的工具：

| 目标 | 额外依赖 |
| --- | --- |
| macOS | Xcode 命令行工具、Python ≥ 3.9。首次打包会在项目缓存中安装锁定的 Finder 布局依赖。重新构建前关闭 `bin/WingSH.app`。 |
| Windows x64 | NSIS（`makensis`）和 7-Zip（`7zz` 或 `7z`）。支持在 macOS 或 Linux 上交叉打包。 |
| Linux | 在匹配架构的 Debian / Ubuntu 环境准备 GTK 4、WebKitGTK 6.0 开发依赖、Wails 3.1.0 CLI（`wails3`）、Python 3、`unsquashfs`、`mksquashfs` 和 `dpkg-query`。 |

首次构建时，克隆仓库并在根目录运行：

```sh
git clone https://github.com/recardo520/WingSH.git
cd WingSH
go run ./tools/build
```

[构建脚本](tools/build/main.go) 会执行 `npm ci` 和前端生产构建，编译桌面端、CLI 与隐私模型进程，再生成第三方许可说明、校验安装包并输出 SHA-256。安装包位于 `bin/releases/`。

在 Apple Silicon Mac 上准备好两套打包依赖后，也可以一次构建 macOS 和 Windows x64：

```sh
go run ./tools/build -target darwin/arm64,windows/amd64
```

<details>
<summary><strong>测试与检查</strong></summary>

首次克隆仓库后，先构建前端。Go 桌面包会嵌入 `frontend/dist`，缺少该目录时不能直接运行全量 Go 测试。

```sh
npm --prefix frontend ci
npm --prefix frontend run build
npm --prefix frontend test
go test ./...
(cd third_party/vt && go test ./...)
```

浏览器回归测试使用开发依赖中的 Playwright。设置 `WINGSH_CHROME` 指向 Chrome 可执行文件，再执行 `npm --prefix frontend run test:ui`。也可用 `WINGSH_PLAYWRIGHT_MODULE` 指定已有的 Playwright 模块。原生 SSH、Docker 和本地模型集成测试需单独配置环境。

</details>

<details>
<summary><strong>维护者：打包、签署更新清单与 GitHub Actions</strong></summary>

**发布可更新的版本**

普通源码构建默认不联网检查更新。若要发行可更新版本，从**首版**起就要使用同一个公开 GitHub 仓库和同一把 Ed25519 密钥。旧的未配置版本需要用户手动安装一次。无需自建服务器，也无需在客户端保存 GitHub Token。

```sh
# 只执行一次。妥善备份仓库外的私钥；命令只打印公钥。
go run ./tools/release -generate-key -key "$HOME/wingsh-release.key"

# 每次发版：替换 OWNER/REPO，准备 UTF-8 更新说明，按实际平台调整目标。
go run ./tools/release -repo OWNER/REPO -key "$HOME/wingsh-release.key" \
  -notes release-notes.txt -target darwin/arm64,windows/amd64
```

1. 发新版前同步递增 `internal/protocol/protocol.go` 的 `AppVersion`、`frontend/package.json` 和锁文件的应用版本，使用 `主版本.次版本.修订号`。工具自动注入仓库与公钥，打包并签署清单。
2. 在该仓库创建标签为 `v<版本号>` 的正式 Release，将工具最后列出的安装包和 `wingsh-update.json` 一起原名上传，发布为 **Latest**。也可先推送标签，再给上述发布命令加 `-draft`，用已登录的 GitHub CLI 上传到草稿，检查后手动发布。**不要上传私钥。**
3. 跨机器构建时，只给各构建机公钥：`go run ./tools/build -update-repo OWNER/REPO -update-public-key 公钥`。将各平台的最终安装包集中到签名机，把发布命令中的 `-target ...` 换成明确的安装包路径列表，统一签署。若有系统代码签名或公证，先完成这些步骤再签清单；签清单后不能再修改包内容。

**GitHub Actions**

提交 PR 或推送到 `main` 时，[CI](.github/workflows/ci.yml) 会在 Linux、macOS 和 Windows 上执行构建和相应平台的测试。推送与应用版本一致的 `v<版本号>` 标签后，所有检查通过才会打包。可在对应的 Actions 运行页面下载安装包，保留 14 天，不会自动发布 Release。

官方仓库在 CI 工作流中固定了更新公钥。Fork 如需启用更新，请在推送标签前将自己的 **公钥** 写入仓库的 Actions 变量 `WINGSH_UPDATE_PUBLIC_KEY`。构建会使用当前仓库作为更新源。下载并解压各平台产物后，按上文第 3 步在本机签署清单。**私钥只保存在本机，不要上传到 GitHub。**

</details>

## 贡献者

感谢每一位为 WingSH 贡献代码、文档、问题反馈和建议的朋友。

[![WingSH 贡献者](https://contrib.rocks/image?repo=recardo520/WingSH)](https://github.com/recardo520/WingSH/graphs/contributors)

## 参与项目

- [WingSH Skill](skills/wingsh/SKILL.md)：CLI 示例、文件变更、终端交接与任务恢复。
- [贡献指南](CONTRIBUTING.md)：反馈问题、本地检查和提交 PR。
- [安全策略](SECURITY.md)：私下报告漏洞或敏感信息泄露，请勿公开提交。

## 许可证

Copyright (c) 2026 WingSH contributors

WingSH 采用 [GNU 通用公共许可证第 3 版](LICENSE)（`GPL-3.0-only`），允许商业使用、修改和再分发。对外分发 WingSH 或受该许可证约束的修改版时，须保留版权和许可声明，遵守 GPLv3 的分发条款。分发安装包等二进制文件时，还须按许可证要求向接收者提供对应源码或获取源码的途径。

第三方依赖和素材遵循各自的许可证。

## 致谢

感谢以下项目及其作者与贡献者：

- [Magpie / yetone](https://github.com/yetone/magpie)
- [AstrLink Guard / QuantumNous](https://huggingface.co/QuantumNous/astrlink-guard)
- [Gitleaks](https://github.com/gitleaks/gitleaks)
- [Charmbracelet](https://github.com/charmbracelet/x)

感谢 [Steve Krug](https://sensible.com/) 与 [ChrisDjYogi](https://pixabay.com/users/chrisdjyogi-52620970/)。

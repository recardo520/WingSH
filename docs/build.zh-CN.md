[WingSH](../README.zh-CN.md) / **简体中文** · [English](build.md)

# WingSH 构建与发布

[源码构建](#源码构建) · [测试](#测试) · [签名与发布更新](#签名与发布更新) · [GitHub Actions](#github-actions)

## 源码构建

普通源码构建默认不检查更新，需配置更新源和公钥才可启用。

项目使用 [go.mod](../go.mod) 指定的 Go 工具链（1.26.11），前端已在 Node.js 22.22.0 和 npm 环境下验证。桌面端使用 Wails 3.1.0，前端使用 React、TypeScript、Vite 和 xterm.js。构建前先准备目标平台的工具：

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

[构建脚本](../tools/build/main.go) 会执行 `npm ci` 和前端生产构建，编译桌面端、CLI 与隐私模型进程，再生成第三方许可说明、校验安装包并输出 SHA-256。安装包位于 `bin/releases/`。

在 Apple Silicon Mac 上准备好两套打包依赖后，也可以一次构建 macOS 和 Windows x64：

```sh
go run ./tools/build -target darwin/arm64,windows/amd64
```

## 测试

测试命令、平台要求和按改动类型需要执行的检查见[贡献指南](../CONTRIBUTING.md#local-development)。

浏览器回归测试使用开发依赖中的 Playwright。设置 `WINGSH_CHROME` 指向 Chrome 可执行文件，再执行 `npm --prefix frontend run test:ui`。也可用 `WINGSH_PLAYWRIGHT_MODULE` 指定已有的 Playwright 模块。原生 SSH、Docker 和本地模型集成测试需单独配置环境。

## 签名与发布更新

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

## GitHub Actions

提交 PR 或推送到 `main` 时，[CI](../.github/workflows/ci.yml) 会在 Linux、macOS 和 Windows 上执行构建和相应平台的测试。推送与应用版本一致的 `v<版本号>` 标签后，所有检查通过才会打包。可在对应的 Actions 运行页面下载安装包，保留 14 天，不会自动发布 Release。

官方仓库在 CI 工作流中固定了更新公钥。Fork 如需启用更新，请在推送标签前将自己的 **公钥** 写入仓库的 Actions 变量 `WINGSH_UPDATE_PUBLIC_KEY`。构建会使用当前仓库作为更新源。下载并解压各平台产物后，按上文第 3 步在本机签署清单。**私钥只保存在本机，不要上传到 GitHub。**

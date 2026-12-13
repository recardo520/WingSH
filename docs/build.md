[WingSH](../README.md) / **English** · [简体中文](build.zh-CN.md)

# Building and releasing WingSH

[Build from source](#build-from-source) · [Tests](#tests) · [Signing and publishing updates](#signing-and-publishing-updates) · [GitHub Actions](#github-actions)

## Build from source

Local builds do not check for updates unless you configure an update source and public key.

Use the Go toolchain specified in [go.mod](../go.mod) (1.26.11). The frontend has been tested with Node.js 22.22.0 and npm. WingSH uses Wails 3.1.0 for the desktop app and React, TypeScript, Vite, and xterm.js for the frontend.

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

The [build tool](../tools/build/main.go) runs `npm ci` and the frontend production build, compiles the desktop app, CLI, and privacy model worker, and generates third-party license notices. It verifies the installers in `bin/releases/` and prints their SHA-256 checksums.

On an Apple Silicon Mac with both sets of packaging tools installed, you can build the macOS and Windows x64 installers together:

```sh
go run ./tools/build -target darwin/arm64,windows/amd64
```

## Tests

See [Local development](../CONTRIBUTING.md#local-development) for test commands, platform requirements, and checks for specific changes.

Browser regression tests use Playwright from the development dependencies. Set `WINGSH_CHROME` to the Chrome executable path and run `npm --prefix frontend run test:ui`. You can also set `WINGSH_PLAYWRIGHT_MODULE` to an existing Playwright module. Native SSH, Docker, and local model integration tests require separate setup.

## Signing and publishing updates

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

## GitHub Actions

[CI](../.github/workflows/ci.yml) builds and runs platform-specific checks on Linux, macOS, and Windows for pull requests and pushes to `main`. Pushing a `v<version>` tag matching the app version also triggers packaging after all checks pass. Download the installers from the workflow run within 14 days. CI doesn't publish a GitHub release.

The official repository pins its update public key in the CI workflow. To enable updates in a fork, set the fork's `WINGSH_UPDATE_PUBLIC_KEY` Actions variable to the **public key** before pushing the tag. The build uses the current repository as the update source. Download and extract the artifacts, then sign the manifest locally as described in step 3 above. **Keep the private key on the signing machine.**

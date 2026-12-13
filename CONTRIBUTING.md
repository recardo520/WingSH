# Contributing to WingSH

Contributions that fix bugs, improve documentation, or add features are welcome. **If a problem could allow unauthorized access, expose credentials, or weaken privacy protection, report it privately through the [security policy](SECURITY.md). Do not open a public issue or pull request.**

## Reporting an issue

- **Bugs:** Search existing issues first. Include the WingSH version, operating system and architecture, reproduction steps, and expected and actual results. For issues involving an AI tool, include the tool, CLI, and Skill version or source.
- **Feature requests:** Describe what you want to accomplish and what is blocking you. For major changes to permissions, data formats, or cross-platform behavior, open an issue for discussion first.
- **Example data:** Use fictional hosts and test accounts such as `web-01` and `192.0.2.10`. Remove real server details, credentials, and personal information from screenshots, terminal output, and file paths.

## Local development

Create a branch from `main` and run the following commands from the repository root. Use the Go version specified in [go.mod](go.mod). The frontend uses Node.js 22 and npm. See [Build from source](docs/build.md#build-from-source) for platform dependencies.

```sh
npm --prefix frontend ci
npm --prefix frontend run build
npm --prefix frontend test
go vet ./...
go test ./...
(cd third_party/vt && go test ./...)
```

The Go desktop app embeds `frontend/dist`, so build the frontend before running Go tests for the first time. `third_party/vt` is a separate Go module and is not covered by tests at the repository root. On Windows, run the frontend build commands above in Git Bash. Some Go tests require a POSIX environment; see [CI](.github/workflows/ci.yml) for the checks available on native Windows.

Run additional checks when relevant:

- **UI interactions:** On macOS, set `WINGSH_CHROME` to the Chrome executable path, then run `npm --prefix frontend run test:ui`. Playwright is pinned as a development dependency. Tests use a mock desktop API and don't require a real SSH host.
- **Concurrency and lifecycle:** Run `go test -race ./internal/core ./internal/desktop ./internal/ipc`, with particular attention to cancellation, disconnects, shutdown, and recovery.
- **Desktop API:** After changing Go definitions, run `npm --prefix frontend run contracts:generate` and review the generated TypeScript changes. For public contract changes, also check the [Go contract baseline](internal/architecture/testdata/contracts.json) and describe compatibility impacts in the pull request.

## Submitting a pull request

1. Keep each pull request focused on one problem. Preserve the [Go module boundaries](internal/architecture/architecture_test.go) and [frontend layers](frontend/tests/unit/architecture.test.mjs). The CLI and UI must not bypass Core authorization or approval. When changing CLI behavior, update and review the examples in the [Skill](skills/wingsh/SKILL.md).
2. For bug fixes, add a regression case that reproduces the issue when practical. Do not commit build artifacts, real credentials, private keys, local databases, or unsanitized logs.
3. Explain the reason for the change, its scope, the platforms and commands you verified, and anything you could not verify. Include sanitized screenshots for UI changes. Confirm that you have the right to contribute the change under the project's [GPL-3.0-only license](LICENSE), and preserve third-party notices.

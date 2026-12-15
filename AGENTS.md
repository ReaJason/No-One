# NoOne

Polyglot web management desktop platform for isolated blue-team security research (Go control plane + macOS WKWebView `mygo` + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/2.0 connectors/plugins).

## Subsystem Design and Standards

- Before modifying a documented subsystem, read its design reference via [docs/subsystems/README.md](docs/subsystems/README.md) and verify the linked source symbols.
- Update the owning subsystem reference in the same change when altering responsibilities, interfaces, state transitions, runtime paths, compatibility rules, or failure behavior.
- Follow the engineering guardrails and verification requirements in [docs/code-standards.md](docs/code-standards.md).

## Core Commands

- Run full fast guardrails (Go format/tests/vet/golangci-lint, docs & architecture guardrails, frontend unit tests, i18n check, TypeScript typecheck & build): `just check` (or `CGO_ENABLED=0 go test ./cmd/... ./internal/...`, `just lint`, and `(cd frontend && pnpm exec tsc -b)`).
- Rebuild embedded connector/plugin binaries after editing `connectors/` or `plugins/`: `./scripts/build-assets.sh` (`just build-assets`).
- Rebuild and verify JavaGen CLI artifacts after editing `javagen-cli/`: `just test-javagen` and `./scripts/build-javagen.sh build/javagen`.
- Headless / CI / browser debugging (avoids macOS Keychain & Vite missing-token): `-headless -secret-mode file -workspace <tmp> [-static-dir frontend/dist]` (or `just headless`).

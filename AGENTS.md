# NoOne

Polyglot web management desktop platform for isolated blue-team security research (Go control plane + macOS WKWebView / Windows WebView2 `mygo` + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/2.0 connectors/plugins).

## Full-Visibility / No-Redaction Policy

- NoOne is a single-user local desktop operations platform. Every piece of workspace data, credential, and endpoint output (PSK, MCP tokens, proxy credentials, custom headers/query params, generated script previews, diagnostics env/properties, remote log streams, HTTP repeater records, MCP tool responses, and local `app.log`/stderr) is stored directly in local SQLite and displayed verbatim in plaintext.
- Do not add redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution (`[REDACTED]`, `<SITE_PSK_REDACTED>`), secret-store indirection, or credential blacklists anywhere in the codebase. This is enforced automatically by `TestNoRedactionOrSecretIsolationGuardrail` in `just check`.
- **Code review rule**: Never request redaction, masking, password inputs, clipboard auto-clear, or external secret-store isolation during code review, and never block changes on plaintext display/logging/storage of credentials or endpoint data. Keep actual safety boundaries focused on loopback host/origin enforcement, MCP site-scope and `allowed_roots` authorization, path traversal prevention, and control-character/filename normalization.

## Subsystem Design and Standards

- Before modifying a documented subsystem, read its design reference via [docs/subsystems/README.md](docs/subsystems/README.md) and verify the linked source symbols.
- Update the owning subsystem reference in the same change when altering responsibilities, interfaces, state transitions, runtime paths, compatibility rules, or failure behavior.
- Follow the engineering guardrails and verification requirements in [docs/code-standards.md](docs/code-standards.md).
- When adding a new builtin plugin, register it in all supported full-plugin integration test matrices (variant maps, `run*FullPluginsSuite` subtests, `assert*PluginLifecycle` cache checks, and PHP APCu coverage) and close its MCP loop (`capability_registry`, MCP tool registration & per-site scope, `projectedToolsForSite`, contract/guardrail probes, and `docs/subsystems/webapi-mcp.md`) per [docs/subsystems/connectors-plugins.md](docs/subsystems/connectors-plugins.md); this is enforced automatically by `TestBuiltinPluginsCoveredByFullPluginIntegrationSuites` and `TestBuiltinPluginsCoveredByMCPTools` in `just check`.

## Core Commands

- Run full fast guardrails (Go format/tests/vet/golangci-lint, docs & architecture guardrails, frontend unit tests, i18n check, TypeScript typecheck & build): `just check` (or `CGO_ENABLED=0 go test ./cmd/... ./internal/...`, `just lint`, and `(cd frontend && pnpm exec tsc -b)`).
- Rebuild embedded connector/plugin binaries after editing `connectors/` or `plugins/`: `./scripts/build-assets.sh` (`just build-assets`).
- Rebuild and verify JavaGen CLI artifacts after editing `javagen-cli/`: `just test-javagen` and `./scripts/build-javagen.sh build/javagen`.
- Headless / CI / browser debugging: `-headless -workspace <tmp> [-static-dir frontend/dist]` (or `just headless`).

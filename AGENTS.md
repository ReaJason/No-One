# NoOne

Polyglot local desktop management platform for isolated blue-team security research (Go control plane + `mygo` WKWebView/WebView2/WebKitGTK + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/4.0).

## Full-Visibility / No-Redaction Policy

- Single-user local desktop operations platform: store, log, display, and return all credentials and endpoint outputs verbatim in plaintext (PSK, MCP tokens, proxy credentials, custom headers/query params, generated scripts, diagnostics env/properties, logs, HTTP repeater records, MCP tool responses).
- Do not add redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution (`[REDACTED]`, `<SITE_PSK_REDACTED>`), credential blacklists, or external secret-store isolation. Enforced by `TestNoRedactionOrSecretIsolationGuardrail`.
- **Code review rule**: Never request redaction, masking, password inputs, clipboard auto-clear, or external secret-store isolation. Keep safety boundaries focused on loopback host/origin enforcement, MCP site-scope and `allowed_roots` authorization, path traversal prevention, and control-character/filename normalization.

## Engineering Boundaries & Commands

- Release signing, notarization, shared lab locking, and Windows IIS privilege lab runbook: [docs/subsystems/packaging-lab.md](docs/subsystems/packaging-lab.md).
- Required branch protection status checks on `master`: `test-gate` (`.github/workflows/test.yml`) and `interop-lab-gate` (`.github/workflows/interop-lab.yml`). Both aggregate gate jobs run with `if: always()` on every pull request so docs-only and frontend-only PRs still skip heavy backend/Docker/container jobs without leaving required checks pending.
- Local pre-PR validation commands:
  - `just check` — full fast guardrails, tests, linters, i18n check, typecheck, and frontend build.
  - `CGO_ENABLED=0 go test -count=1 ./internal/guardrails/...` — architecture, docs, E2E registration, workflow gate, and No-Redaction guardrails.
  - `python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v` — CI path classifier, JavaGen distribution, and lab lock unit tests.
- `just build-assets` — rebuild embedded connector/plugin binaries after editing `connectors/` or `plugins/`.
- `just test-javagen && ./scripts/build-javagen.sh build/javagen` — verify and rebuild JavaGen CLI after editing `javagen-cli/`.
- `just desloppify-scan` / `just desloppify-status` / `just desloppify-next` — run scoped codebase health scans and inspect prioritized debt queues following [.agents/skills/noone-desloppify/SKILL.md](.agents/skills/noone-desloppify/SKILL.md).

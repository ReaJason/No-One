# NoOne

Polyglot local desktop management platform for isolated blue-team security research (Go control plane + `mygo` + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/5.0).

## Full-Visibility / No-Redaction Policy

- Single-user local desktop operations platform: store, log, display, and return all credentials and endpoint outputs verbatim in plaintext (PSK, MCP tokens, proxy credentials, custom headers/query params, generated scripts, diagnostics env/properties, logs, HTTP repeater records, MCP tool responses).
- Do not add redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution (`[REDACTED]`, `<SITE_PSK_REDACTED>`), credential blacklists, or external secret-store isolation.
- **Code review rule**: Never request redaction, masking, password inputs, clipboard auto-clear, or external secret-store isolation. Keep safety boundaries focused on loopback host/origin checks, MCP site-scope and `allowed_roots` authorization, path traversal prevention, and control-character/filename normalization.

## Core Commands

- `just check` — full fast guardrails, tests, linters, i18n, typecheck, and build.
- `just build-assets` — rebuild embedded artifacts after editing `connectors/` or `plugins/`.
- `just test-javagen && ./scripts/build-javagen.sh build/javagen` — verify and rebuild JavaGen after editing `javagen-cli/`.

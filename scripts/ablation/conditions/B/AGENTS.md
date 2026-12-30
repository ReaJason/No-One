# NoOne

Polyglot local desktop management platform for isolated blue-team security research (Go control plane + `mygo` + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/4.0).

## Full-Visibility / No-Redaction Policy

- Single-user local desktop operations platform: store, log, display, and return all credentials and endpoint outputs verbatim in plaintext (PSK, MCP tokens, proxy credentials, custom headers/query params, generated scripts, diagnostics env/properties, logs, HTTP repeater records, MCP tool responses).
- Do not add redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution (`[REDACTED]`, `<SITE_PSK_REDACTED>`), credential blacklists, or external secret-store isolation.
- **Code review rule**: Never request redaction, masking, password inputs, clipboard auto-clear, or external secret-store isolation. Keep safety boundaries focused on loopback host/origin checks, MCP site-scope and `allowed_roots` authorization, path traversal prevention, and control-character/filename normalization.

## Engineering Judgment & Build Triggers

- Keep internal packages explicit without hidden defaults; apply compatibility defaults only at WebAPI, MCP, and CLI boundaries.
- Fail closed on read, parse, hash, or migration errors while preserving prior state.
- Irreducible operational and subsystem domain boundaries live under [docs/subsystems/README.md](docs/subsystems/README.md).
- Run `just check` before committing, `just build-assets` after editing `connectors/` or `plugins/`, and `just test-javagen && ./scripts/build-javagen.sh build/javagen` after editing `javagen-cli/`.

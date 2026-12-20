# NoOne

Polyglot local desktop management platform for isolated blue-team research (Go control plane + `mygo` WKWebView/WebView2 + React 19 + SQLite + loopback Streamable HTTP MCP + NNEP/2.0).

## Full-Visibility / No-Redaction Policy

- Single-user local desktop tool: store, log, display, and return all credentials and endpoint outputs verbatim in plaintext (PSK, MCP tokens, proxy credentials, custom headers/query params, generated scripts, diagnostics env/properties, logs, HTTP repeater records, MCP tool responses).
- Do not add redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution, credential blacklists, or external secret-store isolation.
- **Code review rule**: Never request redaction, masking, password inputs, clipboard auto-clear, or secret-store indirection. Keep safety boundaries focused on loopback host/origin checks, MCP site-scope and `allowed_roots` authorization, path traversal prevention, and control-character/filename normalization.

## Engineering Judgment

- Keep internal packages explicit (no hidden defaults); apply user-facing compatibility defaults only at WebAPI, MCP, and CLI boundaries.
- Fail closed on read, parse, hash, or migration errors while preserving prior state; never degrade silently to empty values or permissive fallbacks.
- Subsystem domain judgments not obvious from types/tests live under [docs/subsystems/README.md](docs/subsystems/README.md).
- Rebuild assets after editing `connectors/` or `plugins/` (`just build-assets`), and rebuild JavaGen after editing `javagen-cli/` or `NoOneConnector.java` (`just test-javagen && ./scripts/build-javagen.sh build/javagen`).

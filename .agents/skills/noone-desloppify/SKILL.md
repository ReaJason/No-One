---
name: noone-desloppify
description: >
  Project-specific desloppify codebase health workflow for NoOne. Use when
  running desloppify scans, reviews, debt triage, or refactoring loops in the
  NoOne repository so scans respect polyglot domains, build exclusions,
  Full-Visibility / No-Redaction guardrails, and embedded payload boundaries.
---

# NoOne Desloppify Workflow

Use `desloppify` with the repository's `just` wrappers to scan, review, and clean up structural technical debt without breaking NoOne's guardrails or multi-language runtime constraints.

## 1. Initialization & Scoped Scans

Initialize exclusions, disable root `scorecard.png` output, and register NoOne's review directive:

```bash
just desloppify-init
```

Run domain-scoped scans (keep Go control plane, React 19 frontend, and Python scripts separated instead of mixing build artifacts or embedded payloads):

```bash
just desloppify-scan                     # scans Go (cmd/internal/tests), TypeScript (frontend/src), Python (scripts)
just desloppify-scan-tests               # scans Go integration/interop tests (tests/) and Playwright E2E (e2e/tests)
just desloppify-status                   # show per-language scores via --by-language
just desloppify-next --lang go --count 10
just desloppify-next --lang typescript --count 10
```

Custom single-domain invocation:

```bash
just desloppify-scan --lang go --path ./internal
just desloppify-scan --lang typescript --path ./frontend/src
just desloppify-scan --lang python --path ./scripts
just desloppify-scan --lang csharp --path ./connectors/dotnet
```

### Mandatory Exclusions

Always keep these non-source, generated, or lab runtime paths excluded from `desloppify`:

- `build`, `bin`, `frontend/dist`, `frontend/node_modules`, `e2e/node_modules`, `internal/uiassets/dist`, `internal/assets`
- `e2e/test-results`, `e2e/playwright-report`, `javagen-cli`, `javagen-cli/.gradle`, `connectors`, `plugins`
- `lab`, `packaging`, `native`
- `.claude`, `.mygo`, `.impeccable`, `.alma-snapshots`

## 2. NoOne Domain Guardrails (Override Generic Review Advice)

When evaluating `desloppify review` findings or executing `desloppify next`:

1. **Full-Visibility / No-Redaction Policy (`AGENTS.md`, `TestNoRedactionOrSecretIsolationGuardrail`)**
   - Never add credential redaction, masking (`***`, `••••`, `type="password"`), placeholder substitution (`[REDACTED]`), credential blacklists, or external secret-store isolation.
   - If a subjective review or security detector flags plaintext PSK, MCP tokens, proxy credentials, headers, logs, or plaintext UI inputs, suppress it persistently (note that `plan skip --false-positive` reopens on rescan; use `suppress` for durable false positives):
     ```bash
     desloppify --lang <lang> suppress "<issue-id>" \
       --attest "I have actually verified this against AGENTS.md No-Redaction policy and I am not gaming the score."
     ```

   - Note on Go `golangci-lint` coverage notice: NoOne uses `golangci-lint` v2 (`.golangci.yml` `version: "2"`), which `desloppify 1.0`'s v1 JSON parser reports as `parser_error`. Always rely on `just lint` / `just check` as the authoritative `golangci-lint` v2 gate.

2. **Frontend Architectural & Spatial Guardrails**
   - Keep all `fetch(` calls centralized in `frontend/src/api.ts` (`TestFrontendFetchCentralizedInAPITS`).
   - Preserve spatial tokens, border radii, typography scale, control scale, unified table components, badge clipping rules, and native `<select>` constraints (`internal/guardrails/spatial_guardrails_test.go`).
   - Keep `frontend/src/lib/i18n/en.ts` and `frontend/src/lib/i18n/zh.ts` key sets identical (`TestI18nCatalogCompleteness`).

3. **Embedded Connector & Plugin Boundaries (`connectors/`, `plugins/`, `javagen-cli/`)**
   - Target payloads obey strict runtime limits: JDK 8 single-class bytecode, PHP 5.3 syntax, Classic ASP ES3 syntax, zero external Node.js dependencies, and bootstrap stub size budgets (`internal/guardrails/arch_test.go`).
   - Do not deduplicate across independent payloads by introducing external shared dependencies that break single-artifact compilation or inflate stub size.
   - After modifying `connectors/` or `plugins/`, rebuild and verify embedded artifacts with `just build-assets`.
   - After modifying `javagen-cli/`, run `just test-javagen && ./scripts/build-javagen.sh build/javagen`.

4. **Coding & Verification Standards**
   - Prefer high-cohesion modules and linear early-return control flow; avoid explanatory comments (keep only concise `Why` comments where non-obvious).
   - Unit tests must not use mocks.
   - Before resolving a batch of code fixes, verify with `just check` (plus `python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v` for script changes, and `just e2e-smoke` for frontend UI changes).
   - Resolve fixed findings with `desloppify --lang <lang> plan resolve "<id>" --note "<summary>" --confirm`, then rescan to verify objective and strict score improvements.

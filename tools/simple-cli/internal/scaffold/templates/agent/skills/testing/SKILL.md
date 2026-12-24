---
name: testing
description: Writes and runs unit tests for Simple Actions (TypeScript and Rust), Record Behaviors, and React Spaces with simple test. Use when verifying application logic or UI components.
---

# Testing Actions, Record Behaviors, and Spaces

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Testing, Versioning, and Deployments (Vitest & `cargo test` examples, `simpleplatform_sdk::testing::install`, `$form` mocks):** `https://simple.dev/docs/get-started/architecture/logic-layer/testing-and-deployments/`

## Testing checklist

1. **Unified runner (`simple test`):**
   - Full workspace or app: `simple test` / `simple test <app-id>`
   - Single target: `-a <action>`, `-b <table>` (Record Behavior), `-s <space>` (React Space)
   - Flags: `--coverage` (Vitest targets; Rust uses `cargo-llvm-cov`), `--json`
2. **TypeScript Actions (`apps/<app>/actions/<name>/tests/index.test.ts`):** Test input parsing, GraphQL/HTTP error paths, and return shapes using `createMockRequest(...)` in Vitest.
3. **Rust Actions (`apps/<app>/actions/<name>/src/main.rs` `#[cfg(test)]`):** Intercept host operations in memory with `simpleplatform_sdk::testing::install(|op, params| ...)` and assert `session.calls()` / `session.done()` — runs natively via `cargo test` without compiling to WASM.
4. **Record Behaviors (`apps/<app>/scripts/record-behaviors/<table>.test.js`):** Mock `$form` (`event: 'load' | 'update' | 'submit'`, field `.value()` / `.set()` / `.error()` / `.visible()` / `.editable()`), read-only `$db.query`, `$user`, and `$ai`.
5. **React Spaces (`apps/<app>/spaces/<name>/tests/`):** Mock `@simpleplatform/sdk/space` clients and `RecordHandle` snapshots to test loading, empty states, query failures, and rejected `record.update()` / `record.submit()` calls preserving user drafts. Always pair Space unit tests with live browser verification (`simple devstudio serve`, desktop + `390px` mobile, light + dark themes), since unit mocks cannot verify cross-origin iframe negotiation or CSP permissions.

---
name: sdk-reference
description: Guides Action implementation with @simpleplatform/sdk (TypeScript) and simpleplatform-sdk (Rust) across GraphQL, HTTP, AI, Storage, Settings, Tasks, and Security policies. Use when writing or reviewing server Actions.
---

# Action SDK guide (`@simpleplatform/sdk` & `simpleplatform-sdk`)

## Canonical documentation

Use the hosted platform docs and public `simple-platform/simple-sdks` READMEs as the primary references (`https://simple.dev/docs/llms.txt` lists every page):

- **TypeScript SDK complete module reference:** `https://simple.dev/docs/get-started/architecture/logic-layer/typescript-sdk/` and [`simple-platform/simple-sdks` `sdks/ts/README.md`](https://github.com/simple-platform/simple-sdks/blob/main/sdks/ts/README.md)
- **Rust SDK complete reference:** `https://simple.dev/docs/get-started/architecture/logic-layer/rust-sdk/` and [`simple-platform/simple-sdks` `sdks/rust/README.md`](https://github.com/simple-platform/simple-sdks/blob/main/sdks/rust/README.md)
- **`$ai` Document Intelligence reference:** `https://simple.dev/docs/features/ai/ai-api-reference/`

## Implementation checklist

1. **Choose language per repo convention:** Check the repository's `AGENTS.md` first (for example, whether the workspace prefers Rust or TypeScript Actions).
2. **Runtime sandbox constraints:**
   - TypeScript Actions compile via Javy into **QuickJS WASM** — there are **no Node.js built-ins** (`fs`, `path`, `net`, `http`, `crypto`, `Buffer`). Import only pure JS/TS utilities and `@simpleplatform/sdk/*` subpaths.
   - Manage Action dependencies via `simple build` / `simple deps update <app>` (`npm` + `package-lock.json`), never `pnpm`.
3. **Always pass `request.context`:** Every `@simpleplatform/sdk/*` host call (`/graphql`, `/http`, `/ai`, `/storage`, `/settings`, `/tasks`) requires `request.context` as its final argument to authorize tenant and principal scope.
4. **Exposing an Action as an AI Agent Tool:** Annotate the handler or input type with `@tool` and `@shortdesc` (scaffolded automatically by `simple new tool`) and pair it with an 8-section `knowledge/tool-<name>.md` lesson; see `authoring-and-build-checks.md` (`https://simple.dev/docs/features/agents/authoring-and-build-checks/`).
5. **Secrets & files:** Read third-party API keys at runtime via `@simpleplatform/sdk/settings` (`get(appId, ['key'], request.context)`) rather than hardcoding tokens, and ingest external URLs into `:document` fields via `uploadExternal` from `@simpleplatform/sdk/storage`.

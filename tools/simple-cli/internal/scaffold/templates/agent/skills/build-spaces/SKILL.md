---
name: build-spaces
description: Builds custom React-based Spaces embedded in Simple applications. Use when scaffolding, wiring host RPCs, or deploying an app, record, or embedded Space.
---

# Build Spaces

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Spaces & `@simpleplatform/sdk/space` contracts:** `https://simple.dev/docs/features/spaces/`
- **Space UI Kit (`@simpleplatform/ui-kit`):** `https://simple.dev/docs/features/ui-kit/`
- **Custom Views & collection presets:** `https://simple.dev/docs/features/custom-views/`
- **Tenant branding & `--simple-*` tokens:** `https://simple.dev/docs/features/branding/theme/`

Pair this skill with `../space-frontend-design/SKILL.md` (`space-frontend-design`) for visual hierarchy, token hygiene, and 390px/desktop browser QA, and with `record-space-builder` when `simple.context.kind === 'record'`.

## Execution workflow & non-negotiable guardrails

1. **Scaffold via CLI & set `space.kind`:** Run `simple new space <app-id> <kebab-name> "<Display name>"`. In `records/10_spaces.scl`, `dev_simple_system.space` declares `kind` (`app`, `record`, or `embedded`; default `app`). Public Spaces are independent web/React apps outside the Space SDK chrome and iframe protocol. Internal Spaces mount in two host presentations (`page` or `panel`):
   - `app` (formerly `standalone`): full canvas on `/space/$id` (Page) or Panel; `records.open()` only; no `ui.tabs` or `ui.header.actions`; `navigation.params` is writable on Page and read-only in Panel.
   - `record`: full custom record body via `custom_view.space_id` (Page or Panel); owns primary `RecordSession` (`records.current()`, `<RecordForm>`); supports `ui.tabs` and `ui.header.actions`; `navigation.params` is read-only.
   - `embedded`: mounted inside a `record` view's `standard.config.tabs[]` (`kind: 'space'`); shares the page's live `RecordSession` via `records.current()` (no primary-form dirty-guard hijack; `records.open()` allowed for secondary records); no `ui.tabs` or `ui.header.actions`; `navigation.params` is read-only (`tab.params`).
   - Never install dependencies with `pnpm` inside a Space; `simple build` and `simple test` manage each Space's `package-lock.json` via `npm` (`simple deps update <app>` after editing `package.json`).
2. **Single host connection (`connect({ targetOrigin })`), context & `simple.capabilities`:**
   - **No Protocol Code Copying:** Import `connect` from `@simpleplatform/sdk/space` (never invent legacy connection aliases or copy raw `MessageChannel` / `simple-record-view` wire protocol code).
   - Resolve `targetOrigin` from `document.referrer` (falling back only to trusted `import.meta.env.VITE_SIMPLE_HOST_ORIGIN` in local dev); never parse origins from URL query params or user input.
   - Create **one** connection promise per iframe lifecycle and render a visible `role="alert"` error if `connect()` rejects.
   - `simple.context` adopts `kind: 'app'` (normalizing wire `'standalone'` in SDK vNext) or `'record'`, and exposes `applicationId`; `appId` is optional on `records.open`, `ui.createRecord.open`, `ui.panel.open`, and `navigation.open` (defaults to `simple.context.applicationId`).
   - Check the frozen `simple.capabilities` object (derived from negotiated `INIT_RPC.protocols`: `actions`, `documents`, `tasks`, `toast`, `ui.{confirm, createRecord, headerActions, panel, tabs}`, `records.{current, open, primaryForm}`, `navigation.{open, paramsWrite}`) before relying on host-gated features.
3. **Never `fetch()` the Simple backend directly:** Spaces run in a sandboxed cross-origin iframe without session cookies. Use:
   - `simple.data.query()` / `simple.data.mutate()` for authorized GraphQL access (except writes to the active route record!).
   - `simple.records.current()` (`update()` -> `submit()`) for the route-owned record in a Record Space, or `simple.records.open()` for secondary managed records.
   - `simple.actions.run(name, input, { timeoutMs })` to invoke an Action in the Space's own app (requires zero CSP `network` config).
   - `simple.tasks.create()` / `reply()` when negotiated.
4. **Host-owned chrome, overlays & typed navigation (Space SDK vNext):**
   - **Header actions & tabs (`simple.ui.header.actions.set`, `simple.ui.tabs.set`):** Supported in **`record` Spaces only** when negotiated (`simple.capabilities.ui.headerActions` / `simple.capabilities.ui.tabs`) — never in `app` or `embedded` Spaces. On desktop, actions appear in the standardized Record header (hiding/replacing persisted `customization.actions[]`); on mobile, they surface automatically in the host `MobileTopBar` (with overflow in a native bottom Action Sheet).
   - **Prefer host overlays over custom iframe modals:** Use `simple.ui.confirm.open({ title, description?, confirmLabel?, cancelLabel?, variant? })`, `simple.ui.createRecord.open({ tableName, defaults?, appId? })`, and `simple.ui.panel.open({ kind: 'record', ... } | { kind: 'space', space })` (resolves app-owned Space by stable `space` name; legacy `spaceId` is removed) instead of custom fixed-position iframe modals or `window.confirm`. Use `simple.ui.toast.show()` with `variant: 'default' | 'success' | 'destructive'`.
   - **Typed navigation & URL-synced params:** Use `simple.navigation.open` with typed destinations (`record`, `table`, `space`, `knowledge`, `task`, `url` — raw `{ path }` is removed; external `url` requires `target: 'new-tab'`, HTTPS, no credentials, and `permissions.links`). `simple.navigation.params.get()` reads params across `app` Pages/Panels, `record` Spaces, and `embedded` Space tabs (`tab.params`), while `params.set()` requires `simple.capabilities.navigation.paramsWrite` (`app` Space Pages only; reserved keys `tab` and `view` are rejected).
5. **Managed views (`ListView`, `DataGrid`, `Board`):**
   - Import from `@simpleplatform/ui-kit/react` with an authorized database table source (`TableRecordSource`, `kind: 'table'`) and presets from `@simpleplatform/ui-kit/contracts`.
   - Follow the current tile presentation contract: use `presentation: 'standard'` (or `` `message` `` where appropriate), `subtitleFieldNames`, and provider-qualified icon IDs such as `lucide:star`.
   - Managed views are strictly database-backed. Inbox presets remain valid for platform Custom Views only and are not rendered inside Spaces. For external API data, build a Space-owned component and whitelist the external domain in `dev_simple_system.space` `permissions.network` / `permissions.images` in `records/10_spaces.scl`.
6. **Verify before finishing:** Run `simple lint <app>`, `simple test <app> --space <name>`, and `simple build <app>`, then verify in a real browser via `simple devstudio serve` (a standalone Vite preview cannot verify the host handshake, CSP, or theme tokens).

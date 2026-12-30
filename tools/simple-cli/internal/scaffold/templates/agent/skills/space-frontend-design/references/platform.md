# Current Simple frontend contracts

Verified against the local SDK/UI Kit and fixture sources on 2026-12-02. Package
releases and host capabilities can differ; verify the installed version.

## Ownership and supported APIs

| Capability         | Contract and boundary                                                                                                                                                                                                                                                                                                                                                                                        |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Bootstrap          | `connect({ targetOrigin })` from `@simpleplatform/sdk/space`; one promise per iframe; exact trusted host origin from scaffold/referrer                                                                                                                                                                                                                                                                       |
| Context            | `dev_simple_system.space.kind` is `app` (formerly `standalone`), `record`, or `embedded`; `simple.context.kind` adopts `app` (normalizing wire `standalone` in SDK vNext) or `record`; `simple.capabilities` exposes negotiated `actions`, `documents`, `tasks`, `toast`, `ui.{confirm, createRecord, headerActions, panel, tabs}`, `records.{current, open, primaryForm}`, `navigation.{open, paramsWrite}` |
| Primary record     | `await simple.records.current()` in `record` (owns primary `RecordSession`) and `embedded` (shares live `RecordSession` without primary-form dirty-guard hijack); unavailable in `app`; `snapshot()`, `update(values)`, `submit()`; check both returned `ok` and thrown errors; no public snapshot subscription API                                                                                          |
| Related record     | `simple.records.open({ tableName, recordId, appId? })`; `appId` defaults to `context.applicationId`; independently authorized; opening does not change host context                                                                                                                                                                                                                                          |
| Forms              | `<RecordForm record={handle} />`; platform owns fields, relations, validation, documents, and behaviors                                                                                                                                                                                                                                                                                                      |
| Activity           | `<RecordActivity record={handle} />`; mount when relevant; platform owns reads and note/file workflows                                                                                                                                                                                                                                                                                                       |
| Host tabs          | `await simple.ui.tabs.set({ tabs, onChange })`; initialize from returned `selectedTabId`; `simple.ui.tabs.select(id)`; supported in `record` Spaces only (`simple.capabilities.ui.tabs`; Page owns `?tab=`, Panel uses panel-local state); unavailable in `app` and `embedded`                                                                                                                               |
| Header actions     | `simple.ui.header.actions.set([{ id, label, icon, type, onClick }])`; local callbacks; supported in `record` Spaces only (`simple.capabilities.ui.headerActions`; renders in standardized header / `MobileTopBar` and hides/replaces persisted `customization.actions[]`); async pending                                                                                                                     |
| Server Actions     | `simple.actions.run(name, input)`; own app only; independently negotiated; does not replace record session writes                                                                                                                                                                                                                                                                                            |
| Navigation         | `simple.navigation.open({ kind: 'record' \| 'table' \| 'space' \| 'knowledge' \| 'task' \| 'url', ... })`; `appId` defaults to current app; `simple.navigation.params.get()` reads params across `app`, `record`, and `embedded` (`tab.params`), while `params.set()` requires `simple.capabilities.navigation.paramsWrite` (`app` Pages only)                                                               |
| Feedback & Confirm | `simple.ui.toast.show({ title, description, variant })` (`default`, `success`, `destructive`, bottom-anchored); `await simple.ui.confirm.open({ title, description?, confirmLabel?, cancelLabel?, variant? })` (AlertDialog on desktop, Vaul drawer on mobile; prefer over iframe modals)                                                                                                                    |
| Collections        | `<ListView>`, `<DataGrid>`, `<Board>` from `@simpleplatform/ui-kit/react`; `client`, `source`, typed `preset`; host owns authorized reads, pagination, fields, filters, rendering                                                                                                                                                                                                                            |
| Collection open    | Defaults to the host panel on desktop and same-tab record page on narrow screens; `onItemOpen(reference)` overrides with `appId`, `tableName`, `recordId`                                                                                                                                                                                                                                                    |
| Collection actions | New is shown by default when host UI is negotiated; set `showNewRecord={false}` to hide it. Set `showHeader={false}` to hide the toolbar and New action; DataGrid column headings remain.                                                                                                                                                                                                                    |
| Collection filter  | `RecordWhere` with canonical `_eq`, `_in`, `_and`/`_or` arrays and relationship fields; pair controlled `filter` with `onFilterChange`; initialize from preset                                                                                                                                                                                                                                               |
| Board move         | `onMoveRequest({ item, laneFieldName, from, to })`; enum lane; await managed record update and submit, reject failed saves so the platform rolls back                                                                                                                                                                                                                                                        |
| Status             | `<StatusBadge label="Ready for review" tone="info" />`; tones `neutral`, `info`, `success`, `warning`, `danger`                                                                                                                                                                                                                                                                                              |
| Theme              | SDK applies negotiated host snapshot to `--simple-*`; UI Kit CSS maps tokens to Tailwind/shadcn aliases; no public `simple.theme` API                                                                                                                                                                                                                                                                        |

Query table metadata to resolve a physical `tableId` by application ID and table
name. Never guess an ID from examples. In `dev_simple_system.custom_view`, `type: 'list'` stores multi-preset collection views in `customization.views` (envelope version 1, native `RecordWhere` filters, tile layouts version 1) plus optional `customization.actions[]`; `type: 'record'` stores a single flattened preset in `customization.view` (`standard | compact | document`, with `tabs[]` using `name` + `when`), optional `customization.header`, `customization.createDialog`, and `customization.actions[]` (no `"is_active"` in action JSON, no `table.hideActions`); `type: 'app'` binds an `app` Space via `space_id` and disallows `view`, `views`, `actions`, and `createDialog`. Validate saved presets with
`validateViewPresetSet` / `validateRecordViewPreset`. Presets configure fields,
sorting, filters, and enum lanes; they do not accept record arrays or arbitrary
per-tile CSS. Current tile presentations are `standard`, `media`, `message`;
older presentation names remain in some docs. Inbox presets remain valid in saved
platform Custom Views but have no Space renderer. Standalone condition editor
components are platform-only. Inspect the public contracts rather than
copying a private custom element, runtime, or renderer.

## Styling and shadcn

The local Space UI Kit source exports `RecordForm`, `RecordActivity`, `ListView`,
`DataGrid`, `Board`, and `StatusBadge`. Older published packages expose only a
subset; verify installed declarations and host negotiation before importing. Its stylesheet bundles default Geist fonts and defines
fallback tokens. Host snapshots resolve tenant fonts/mode/branding. The host's
shadcn/Radix components are not implicitly public Space imports.

Record Space tabs use a transparent, horizontally scrolling line strip with a
2px primary-action underline, square edges, sm/medium text, and md control height.
Use host tab APIs (`simple.ui.tabs.set`) in `record` Spaces when
`simple.capabilities.ui.tabs` is true. `app` and `embedded` Spaces do not support
host `ui.tabs` and use `.space-tabs` from `assets/space-tabs.css` for in-Space
tab strips (also used as fallback when host tabs are unnegotiated).

| Purpose        | Semantic token / utility alias                                                                                  |
| -------------- | --------------------------------------------------------------------------------------------------------------- |
| Page           | `--simple-color-canvas` / `bg-background`                                                                       |
| Work region    | `--simple-color-surface` or `surface-raised` / `bg-surface` or `bg-card`                                        |
| Secondary      | `--simple-color-surface-sunken` / `bg-muted`                                                                    |
| Text           | `--simple-color-text-primary`, `text-secondary` / `text-foreground`, `text-muted-foreground`                    |
| Border         | `--simple-color-border-default`, `border-subtle` / `border-border`, `border-border-subtle`                      |
| Primary action | `--simple-color-action-primary`, `action-primary-hover`, `action-primary-active`, `action-primary-foreground`   |
| Focus          | `--simple-color-focus-ring` / `ring-ring`                                                                       |
| Field          | `--simple-color-field-background`, `field-text`, `field-border`, `field-placeholder`, `field-border-invalid`    |
| Shape          | `--simple-radius-md`, `lg`, `xl`, `round` / `rounded-md`, `lg`, `xl`, `full`                                    |
| Layout         | `--simple-space-*`, `--simple-content-width-*`, `--simple-control-height-*`                                     |
| Typography     | `--simple-font-family-sans`, `mono`, `--simple-font-size-*`, `--simple-line-height-*`, `--simple-font-weight-*` |

Use selected foreground/background pairs for statuses. Charts use accent tokens;
status color should express status, never decoration. Host fonts follow an
approved loading path; ordinary Spaces do not need new font CSP permissions.

## Where to verify

- Hosted platform docs: [Spaces](https://simple.dev/docs/features/spaces/), [Space UI Kit](https://simple.dev/docs/features/ui-kit/), and [Branding & Theme](https://simple.dev/docs/features/branding/theme/).
- Installed package declarations in `@simpleplatform/sdk/space` and `@simpleplatform/ui-kit`.
- Public SDK repository: `simple-platform/simple-sdks` (`sdks/space-ui/` and `sdks/ts/src/space/`).

Missing capability is a visible unavailable state, not an invitation to
reproduce the host implementation.

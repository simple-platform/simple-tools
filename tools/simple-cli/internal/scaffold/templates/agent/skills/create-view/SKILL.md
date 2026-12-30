---
name: create-view
description: Configures Custom Views, collection presets, record presets, Spaces, and unified customization.actions in Simple apps. Use when creating or editing table views or view actions.
---

# Create a view

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Custom Views & preset schemas:** `https://simple.dev/docs/features/custom-views/#configure-table-view-presets`
- **View Actions & button wiring:** `https://simple.dev/docs/features/view-actions/#configure-an-action-button`
- **SCL `custom_view` & `$json()` records:** `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`

## Workflow & guardrails

1. **Configure before coding a Space:** Prefer declarative `dev_simple_system.custom_view` presets (`list` presets: `table`, `list`, `board`, `inbox`; `record` presets: `standard`, `compact`, `document`) before building a custom React Space.
2. **One Custom View per `(target_table, type)`:** `custom_view.type` is `list`, `record`, or `app` (never `dashboard`). Update the table's existing `list` or `record` `custom_view` rather than registering competing views.
3. **List views (`type list` -> `customization.views`):**
   - Put collection presets under `customization.views` (`"version": 1`, unique preset IDs, a valid `defaultPresetId`, and supported tile presentations such as `"presentation": "standard"`).
   - Preset `filter` must use native GraphQL `RecordWhere` syntax (for example `{"status": {"_eq": "open"}}`); shorthand or predicate-tree objects are rejected.
   - `board` lanes require an `:enum` field. `inbox` presets work on platform collection routes only (not inside Spaces).
   - `customization.createDialog` is rejected on `list` and `app` views.
4. **Record views (`type record` -> `customization.view`):**
   - Record views use a single flattened `customization.view` (`{ "version": 1, "kind": "standard" | "compact" | "document", "config": { ... } }`) — **never** a multi-preset `views.presets[]` wrapper, `defaultPresetId`, or per-preset `id`/`title`.
   - Optional top-level record keys: `customization.header` (`{ "statusFieldName"?: null | string, "contextFieldNames"?: string[] }`), `customization.createDialog` (`{ "mode": "standard" | "document", ... }`), and `customization.actions`.
   - `standard.config.tabs[]` entries require `name` (`^[a-z0-9_-]+$`), `label`, optional `icon` (`"lucide:<name>"`), optional `when` (`RecordWhere`), and `kind: "sections"` or `kind: "space"` (`"space": "<appId>/<spaceName>"` or `"<spaceName>"`, optional `"params"`, optional `"properties": "hidden" | "persistent"`). Never use `id` or `visibleWhen` on tabs. A `kind: "space"` tab must target an existing Space with `kind: "embedded"`.
   - To replace the entire record body with a custom React Space, set `type record` and `space_id` (`$app_record('<space_key>')`) pointing to a Space with `kind: "record"`, then follow `record-space-builder`. Record Spaces still render the standardized header from `customization.header`, and calling `simple.ui.header.actions.set([...])` hides/replaces persisted `customization.actions[]`.
5. **App views (`type app`):**
   - Bind via `custom_view.space_id` targeting a Space with `kind: "app"`. Disallow `view`, `views`, `actions`, and `createDialog` inside `customization`.
6. **View Actions (`customization.actions[]` — `dev_simple_system.view_action` is retired):**
   - Scaffold the Action with `simple new action`, register `dev_simple_system.logic`, and declare actions directly in `custom_view.customization.actions[]` (no `view_action` table row, no bare `trigger` + `logic_trigger` indirection).
   - Each action uses `name` (`^[a-z0-9_-]+$`, unique in `actions[]`), `label`, `logic` (canonical `"<appId>/<logic-name>"` or `"<logic-name>"`, never raw `LGC...` IDs), optional `type` (`"default" | "primary" | "destructive"`), optional `icon` (`"lucide:<name>"`), optional L1 `confirm` (`{ "title": "...", "message"?: "...", "confirmLabel"?: "...", "variant"?: "default" | "destructive" }`), and optional `params` (static literals plus `"$record.<field>"` on `record` views or `"$records.<field>"` as an array of field values on `list` views, validated against `logic.parameters_schema` and merged at the top level of `request.data`). Action `when` conditions are not supported.
   - `list` actions require `selection` (`"none" | "single" | "one_or_many" | "multiple"`). `record` actions do not use `selection`.
   - **Never** include `"is_active"` inside `customization.actions[]` JSON entries (table-level `custom_view.is_active` activates the view; remove an action from `actions[]` to disable it).
7. **Unsupported & legacy fields to avoid:** Do not use `table.hideActions`, `roles` on `custom_view` (Aegis remains authoritative and runtime preset resolution gracefully omits Aegis-withheld fields), L2 input-form modals, or L3 `space_id` panel view actions.

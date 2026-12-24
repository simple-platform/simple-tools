---
name: create-view
description: Configures Custom Views, collection presets, record Spaces, and trigger-backed View Actions in Simple apps. Use when creating or editing table views or view actions.
---

# Create a view

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Custom Views & preset schemas:** `https://simple.dev/docs/features/custom-views/#configure-table-view-presets`
- **View Actions & button wiring:** `https://simple.dev/docs/features/view-actions/#configure-an-action-button`
- **SCL `custom_view` & `$json()` records:** `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`

## Workflow & guardrails

1. **Configure before coding a Space:** Prefer declarative `dev_simple_system.custom_view` presets (`table`, `list`, `board`, `inbox`) before building a custom React Space.
2. **One Custom View per `(target_table, type)`:** Update the table's existing `list` or `record` `custom_view` rather than registering competing views.
3. **Collection presets (`customization.views`):**
   - Envelope and tile configs both require `"version": 1`, unique preset IDs, a valid `defaultPresetId`, and supported tile presentations such as `"presentation": "standard"`.
   - Preset `filter` must use native GraphQL `RecordWhere` syntax (for example `{"status": {"_eq": "open"}}`); shorthand or predicate-tree objects are rejected.
   - `board` lanes require an `:enum` field. `inbox` presets work on platform collection routes only (not inside Spaces).
4. **Record Spaces:** Set `type record` and `space_id` (`$app_record('<space_key>')`) on `custom_view`, then follow `record-space-builder`.
5. **View Actions (`dev_simple_system.view_action`):**
   - Scaffold the Action with `simple new action`, register a bare `dev_simple_system.trigger` (never invent `type manual`), bind via `logic_trigger`, and attach `view_action` (`type` in `primary | secondary | outline | destructive`, unique `position` per view).
   - **Critical limitation:** Collection View Actions receive table/view context only — **never** selected row IDs. Dashboard views do not render persisted View Actions, and active Record Spaces replace header View Actions when `simple.ui.header.actions.set()` is called.

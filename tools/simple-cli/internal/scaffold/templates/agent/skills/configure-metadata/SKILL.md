---
name: configure-metadata
description: Configures table and field display metadata, ordering, labels, visibility, and cross-app relationships in Simple apps. Use when polishing table and form UI metadata.
---

# Configure metadata

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Table Configuration suite (display, fields, reference filters, relationships):** `https://simple.dev/docs/features/table-configuration/`
- **SCL Expressions & Metadata Records (`100_metadata.scl`):** `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`

## Workflow & guardrails

1. **Override only what differs from defaults:** Simple automatically humanizes `snake_case` table and field names (`sales_order` -> `"Sales Orders"`, `first_name` -> `"First Name"`). Add `dev_simple_system.table` or `dev_simple_system.table_field` records in `records/100_metadata.scl` only when overriding labels, icons, `position`, `help_text`, `hidden`, `readonly`, or reference filters.
2. **Never hardcode database IDs:** Query `dev_simple_system__tables` (scoped by `application_id`) in a `var meta { query ... }` block and resolve IDs via `` `$var('meta') |> $jq('...')` ``.
3. **Static vs. dynamic visibility/read-only:** `hidden` and `readonly` on `table_field` apply unconditionally. Use a Record Behavior (`$form('field').visible(...)` / `.editable(...)`) when visibility depends on record state or user context.
4. **Cross-app inverse relationships:** Because external apps own their own `tables.scl`, register cross-app `has :many` / `has :one` links in `records/30_links.scl` via `set dev_simple_system.table_relationship, <key>` (`source_table_id`, `target_table_id`, `target_field_id`).
5. **Verify:** Run `simple lint <app>` to confirm `.scl` syntax and check for duplicate logical keys.

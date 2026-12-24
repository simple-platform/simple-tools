---
name: data-modeling
description: Defines Simple Platform tables, fields, enums, relationships, and indexes in Simple Configuration Language (SCL). Use when writing or changing tables.scl.
---

# Data modeling (`tables.scl`)

## Canonical documentation

Use the hosted specification as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Complete SCL Specification (all 16 field types, constraints, rich enums, relationships, indexes, DDL mapping):** `https://simple.dev/docs/get-started/architecture/data-layer/scl/`
- **Safe column/table deprecation & `simple cleanup`:** `https://simple.dev/docs/get-started/architecture/logic-layer/testing-and-deployments/#safe-schema-evolution-and-simple-cleanup`

## Golden rules & checklist

1. **Declarative SCL only:** Never write raw SQL DDL (`CREATE TABLE`, `ALTER TABLE`). Place table schemas in `apps/<app>/tables.scl`.
2. **Syntax traps to avoid:**
   - Put the opening `{` on the **same line** as `table <singular>, <plural> {`.
   - Never use `=` for key-value pairs (`id_prefix "INV"`, not `id_prefix = "INV"`).
   - Write lists as comma-separated values (`values "draft", "approved"`), never `["draft", "approved"]`.
3. **Primary keys & types:**
   - Always include `default :id, :timestamps, :userstamps` with a 3-letter `id_prefix` (`SimpleID`).
   - `:uuid` and `:text` **do not exist** in SCL — store external UUIDs as `:string { length 36 }` and long text as `:string { multiline true }`.
   - Always set `digits` and `decimals` on `:decimal` fields, and `secret true` on sensitive `:string` fields (PII, tokens).
4. **Enums:** Enum identifiers cannot contain spaces (`"in_progress"`). When using `values { option "..." { label ... icon ... color ... } }`, `color` must be a valid CSS color (`#hex`, `rgb()`, `hsl()`) or `var(--simple-color-...)` — never bare words like `"success"` or `--branding-*` aliases.
5. **Bidirectional relationships:** Pair every `belongs :to, <parent>` with `has :many` / `has :one` on the parent (or register `dev_simple_system.table_relationship` in `records/30_links.scl` when referencing another app such as `com_acme_operations.job_site` or `dev_simple_system.user`).
6. **Never break live data:** Never drop or rename a deployed column in one step; deprecate as `optional` across at least one release before running `simple cleanup`. Validate every edit with `simple lint <app>`.

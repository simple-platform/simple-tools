---
name: scl-expressions
description: Writes dynamic SCL expressions using $app_record, $var, $jq, $json, and $file pipelines in records/*.scl. Use when linking records or resolving metadata IDs in .scl files.
---

# SCL expressions (`records/*.scl`)

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **SCL Expressions and App Records (full function table, `var` blocks, `jq` idioms, system record catalog):** `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`

## Decision rules

1. **Same-app provisioned records -> use `` `$app_record('<logical_key>')` ``:** Whenever a target record (`trigger`, `logic`, `space`, `custom_view`, or seed row) was created by an earlier `set` block in the same app, reference it directly with `` `$app_record('key')` `` instead of writing a verbose `var` query. Ensure file numbering (`10_...`, `20_...`, `30_...`) orders dependencies first.
2. **System metadata (`table`, `table_field`, cross-app tables) -> use `var` + `$jq`:** Query `dev_simple_system__tables` (always filtering by `application_id` AND `name` so cross-app collisions are impossible) inside `var meta { query ``` ... ``` }` and extract the ID via `` `$var('meta') |> $jq('.tables[] | select(.name == "order") | .id')` ``.
3. **Structured JSON fields -> pipe through `$json()`:** Put multiline JSON (schedules, view presets, Space CSP `permissions`) inside `var <name> { value ``` ... ``` }` and assign with `` `$var('<name>') |> $json()` ``.
4. **External scripts & assets -> use `$file()` / `$encode_image()`:** Paths are relative to `apps/<app>/` (for example ``script `$file('scripts/record-behaviors/order.js')` ``).

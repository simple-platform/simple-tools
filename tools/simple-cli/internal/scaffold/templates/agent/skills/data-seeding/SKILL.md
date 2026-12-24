---
name: data-seeding
description: Seeds initial application records and reference dictionaries idempotently in records/*.scl using set blocks and logical keys. Use when writing seed data or app settings under records/.
---

# Data seeding (`records/*.scl`)

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **SCL Expressions and App Records (`set`, logical keys, `$app_record`, `var` + `$jq`):** `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`

## Workflow & syntax rules

1. **Seed declaratively in `records/*.scl`, never in imperative code:** Never write Actions or scripts to seed static reference tables, dictionaries, or default settings.
2. **Use `set [<schema>.]<table>, <logical_key> { ... }`:**
   - SCL has **no** `instance` keyword and **no** `=` assignment operator.
   - Omit the schema prefix for tables owned by the current app; include `dev_simple_system.` for platform configuration records.
   - Number files (`records/50_seed_data.scl`) so referenced records run before records that point to them, and link same-app records with `` `$app_record('<logical_key>')` ``:

```scl
# apps/com.acme.hospitality/records/50_rooms.scl
set room_type, room_type_king {
  code "KNG"
  name "King Room"
  base_rate 250.00
  max_occupancy 2
}

set room, room_101 {
  room_number "101"
  floor "1"
  room_type_id `$app_record('room_type_king')`
  housekeeping_status "clean"
}
```

3. **Keep logical keys stable and app-unique:** Re-deploying updates the existing record matched by `(application_id, logical_key)` in place without creating duplicates across `dev`, `staging`, and `prod`.
4. **Verify:** Run `simple lint <app>` to confirm `.scl` syntax and detect duplicate `(set, logical_key)` blocks.

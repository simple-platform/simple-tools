---
name: query-data
description: Writes queries, mutations, filters, aggregations, and @expect preconditions against Simple Platform's generated GraphQL Data API. Use when reading or mutating records from Spaces or Actions.
---

# Query and mutate data (GraphQL)

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Query Roots, Sorting, Pagination & Full-Text Search:** `https://simple.dev/docs/get-started/architecture/data-layer/query-dialect/`
- **Filter Syntax & Operators (`where`, `_lt_col`, JSON, sets):** `https://simple.dev/docs/get-started/architecture/data-layer/query-filters/`
- **Aggregations & Server-Side Grouping (`_agg`, `group_by`, `having`, `order_by_aggregate`):** `https://simple.dev/docs/get-started/architecture/data-layer/query-aggregations/`
- **Mutations, `@expect` Preconditions & Atomic Transactions:** `https://simple.dev/docs/get-started/architecture/data-layer/mutations-and-transactions/`

## Execution checklist & common pitfalls

1. **Verify exact root names:** App `com.acme.crm` + `table order, orders` generates `com_acme_crm__order(id)`, `com_acme_crm__orders(...)`, `com_acme_crm__orders_agg(...)`, `insert_com_acme_crm__order(object)`, `insert_com_acme_crm__orders(objects)`, `update_com_acme_crm__order(id, _set, _inc, _server_set)`, and `delete_com_acme_crm__order(id | where)`. Introspect `__schema` when uncertain.
2. **Fetch nested relations in one query:** The Data API Gateway compiles nested selections to a single SQL `LATERAL JOIN` — never write N+1 client loops. Always select only needed fields and pass explicit `limit` and `order_by` on lists.
3. **Combined pagination + total count (`_agg`):** Query `<root>_agg(where, order_by, limit, offset) { aggregate { count } nodes { id ... } }` — `aggregate` computes totals across all matching rows (ignoring `limit`/`offset`), while `nodes` returns the sliced page.
4. **Optimistic concurrency & atomic batches:** Attach `@expect(affected_rows: 1, current: { ... })` on state-sensitive updates/deletes, and group dependent writes as multiple aliased fields inside a single `mutation { ... }` block so they commit or roll back in one PostgreSQL transaction.
5. **Active Record Spaces:** Inside a Record Space, never mutate the route-owned record via `simple.data.mutate()` — always use `await simple.records.current()` (`record.update()` -> `record.submit()`) so Record Behaviors run.

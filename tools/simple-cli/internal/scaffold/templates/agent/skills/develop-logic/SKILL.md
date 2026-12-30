---
name: develop-logic
description: Implements Simple application business logic with Record Behaviors (JavaScript) and Custom Actions (TypeScript, Rust, or Go WASM) using trigger bindings. Use when adding form validation, database event handlers, scheduled jobs, or webhooks.
---

# Develop application logic

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **TypeScript SDK (`@simpleplatform/sdk`):** `https://simple.dev/docs/get-started/architecture/logic-layer/typescript-sdk/`
- **Rust SDK (`simpleplatform-sdk`):** `https://simple.dev/docs/get-started/architecture/logic-layer/rust-sdk/`
- **Triggers, Schedules, and Webhooks:** `https://simple.dev/docs/get-started/architecture/logic-layer/triggers/`
- **Record Behaviors (`$form`, `$db`, `$user`, `$ai`):** `https://simple.dev/docs/features/record-behaviors/api-reference/`

## Trigger decision tree

Choose the mechanism from what initiates the work:

| Initiator                                                             | Mechanism                                                  | Scaffold command                                           |
| --------------------------------------------------------------------- | ---------------------------------------------------------- | ---------------------------------------------------------- |
| Synchronous form defaults, field visibility, or submit validation     | Record Behavior (dual browser + server JS)                 | `simple new behavior <app_id> <table>`                     |
| Asynchronous side effect after DB commit (`insert`/`update`/`delete`) | Action + `db_event` trigger                                | `simple new action ...` + `simple new trigger:db ...`      |
| Recurring schedule / cron job                                         | Action + `time_schedule` trigger                           | `simple new action ...` + `simple new trigger:timed ...`   |
| Inbound external HTTP call                                            | Action + `webhook` trigger                                 | `simple new action ...` + `simple new trigger:webhook ...` |
| Toolbar or record header button on a Custom View                      | Action referenced in `custom_view.customization.actions[]` | `simple new action ...` (see `create-view`)                |
| Interactive call from a custom React Space                            | Direct Action (`simple.actions.run`)                       | `simple new action ...` (no trigger record needed)         |

## Non-negotiable guardrails

1. **Never mix Action and Record Behavior signatures:**
   - **Actions** (`apps/<app>/actions/<name>/`) use `simple.Handle(async (req) => ...)` (TS) or `simple::run` (Rust) and run in WASM (QuickJS for TS — **no Node.js APIs** like `fs`, `net`, or `crypto`; use pure JS/Web-standard packages and `npm` lockfiles, never `pnpm`).
   - **Record Behaviors** (`apps/<app>/scripts/record-behaviors/<table>.js`) export `export default async ({ $form, $db, $user, $ai }) => ...`. `$db` is strictly **read-only** in Record Behaviors to prevent mutation loops; perform writes in post-commit `db_event` Actions.
2. **Always complete 3-part SCL wiring for triggered Actions:** For event-driven triggers (`db_event`, `time_schedule`, `webhook`), register `dev_simple_system.logic`, declare `dev_simple_system.trigger` (plus `db_event` or `webhook` when applicable), and link them via `dev_simple_system.logic_trigger` (`is_active true`). View Actions (`custom_view.customization.actions[]`) and direct Space calls (`simple.actions.run`) only need `dev_simple_system.logic`.
3. **Pass `request.context` everywhere:** Every TypeScript/Go SDK host call (`graphql.query`, `graphql.mutate`, `http.fetch`, `settings.get`, `storage.uploadExternal`, `ai.extract`, `tasks.create`) requires `request.context`.
4. **Test before finishing:** Write unit tests and run `simple test <app> -a <action>` or `simple test <app> -b <table>` plus `simple lint <app>`.

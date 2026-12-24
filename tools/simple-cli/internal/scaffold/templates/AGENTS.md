# Agent Guidelines

This repository is a Simple Platform application workspace.

## Core architecture

- **Schema first:** Define tables, fields, enums, relationships, and indexes in `apps/<app>/tables.scl` using Simple Configuration Language (SCL). Never write SQL DDL or DML.
- **Logic:** Write form validation and UI hooks as JavaScript Record Behaviors (`apps/<app>/scripts/record-behaviors/`) and server-side Actions in TypeScript or Rust compiled to WASM (`apps/<app>/actions/`). Actions run in QuickJS (no Node.js built-ins like `fs` or `net`).
- **Custom UI:** Build custom frontends inside `apps/<app>/spaces/<space>/` (React + Vite). Do not scaffold a separate backend for a Simple app.
- **Data access:** Query and mutate records through the platform GraphQL API (`@simpleplatform/sdk`).

## Canonical documentation and skills

Rely on Simple Platform's published documentation at `https://simple.dev/docs` (index at `https://simple.dev/docs/llms.txt`) as the primary technical reference before consulting or editing agent skills:

| Topic                                       | Hosted URL                                                                             |
| ------------------------------------------- | -------------------------------------------------------------------------------------- |
| SCL tables, types, enums, relations         | `https://simple.dev/docs/get-started/architecture/data-layer/scl/`                     |
| `records/*.scl`, `set`, `var`, `$jq`        | `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/` |
| GraphQL queries, filters, `_agg`, mutations | `https://simple.dev/docs/get-started/architecture/data-layer/query-dialect/`           |
| TypeScript & Rust Action SDKs               | `https://simple.dev/docs/get-started/architecture/logic-layer/typescript-sdk/`         |
| Triggers, schedules & webhooks              | `https://simple.dev/docs/get-started/architecture/logic-layer/triggers/`               |
| Record Behaviors (`$form`, `$db`, `$ai`)    | `https://simple.dev/docs/features/record-behaviors/api-reference/`                     |
| Spaces, Space UI Kit & theming              | `https://simple.dev/docs/features/spaces/`                                             |
| Custom Views & View Actions                 | `https://simple.dev/docs/features/custom-views/`                                       |
| AI Agents & `$ai` extraction                | `https://simple.dev/docs/features/agents/authoring-and-build-checks/`                  |
| CLI, testing, SemVer & `cleanup`            | `https://simple.dev/docs/get-started/architecture/logic-layer/cli/`                    |

- **Skills:** Install and auto-update the `platform` plugin from [`simple-platform/simple-tools`](https://github.com/simple-platform/simple-tools) via your harness marketplace, or run `simple skills update` (add `--internal` for private `simple-platform/skills` access) / `simple docs update`.
- **Pre-PR docs sync:** Before opening a PR, update `architecture_history/<project-or-app>.md` for architectural decisions, contracts, or non-obvious invariants. Never mix engineering docs with runtime AI prompts under `apps/<app>/knowledge/`.

## Architecture history

- Before planning or implementing a cross-app or project-level architectural change, search `architecture_history/*.md` by project name, scope, affected subsystem, and request terms; do not assume the newest file is the right match.
- Read the matching document before changing schemas or code, and treat its target architecture, non-goals, and decision history as active context unless superseded by newer explicit user decisions.
- New workspaces start without an `architecture_history/` folder. When starting a new project, client architecture, or cross-cutting initiative with no matching file, ask the user whether to create `architecture_history/<project-name>.md` (short `kebab-case` name) with (status, last-updated date, context, goals/non-goals, target architecture, boundaries/contracts, phased plan, validation, risks, and dated decision history).
- Update the matching document in the same PR whenever an architectural decision is made or revised, and append a dated `Decision history` entry preserving superseded decisions rather than deleting them.

## Commands

| Command                                                                   | Purpose                                                       |
| ------------------------------------------------------------------------- | ------------------------------------------------------------- |
| `simple init <path>`                                                      | Initialize a workspace                                        |
| `simple new app <app> <name>`                                             | Scaffold an application under `apps/<app>/`                   |
| `simple new action <app> <name> "<Display name>" --lang ts --scope <org>` | Scaffold a TypeScript WASM action                             |
| `simple new action <app> <name> "<Display name>" --lang rust`             | Scaffold a Rust WASM action                                   |
| `simple new behavior <app> <table>`                                       | Scaffold a Record Behavior                                    |
| `simple new space <app> <name> "<Display name>"`                          | Scaffold a React Space                                        |
| `simple new agent <app> <name> "<Display name>"`                          | Create an agent and persona                                   |
| `simple new task-type <app> <name> "<Plural name>" [--no-agent]`          | Create an agent or human task type                            |
| `simple new skill <app> <name> ["<Title>"] --task-type <type>`            | Add a skill to a task type                                    |
| `simple new knowledge <app> <name> ["<Title>"] --task-type <type>`        | Add runtime reference knowledge to a task type                |
| `simple new tool <app> <name> ["<Display name>"] [--task-type <type>]`    | Set up a tool and optionally link it to a task type           |
| `simple build <app>`                                                      | Build all actions and spaces in an app (`--all` for all apps) |
| `simple test <app>`                                                       | Run tests for actions, spaces, and record behaviors           |
| `simple lint [target]`                                                    | Lint actions and check `.scl` syntax and duplicate blocks     |
| `simple deps update <app>`                                                | Update action and space lock files                            |
| `simple deploy apps/<app> --env <env>`                                    | Build, publish, and install an app (`--dry-run` to preview)   |

`simple lint` checks every `.scl` file in scope and reports duplicate top-level blocks. `simple lint --fix` does not rewrite `.scl` files.

## Boundaries

- **Always** use `SimpleID` (`:string` with `id_prefix`) for primary keys; store external UUIDs as `:string { length 36 }`.
- **Always** use `snake_case` for tables and `kebab-case` for action names.
- **Always** write tests covering business logic and mark PII or credentials with `secret true`.
- **Always** deprecate production columns across at least one release cycle before removing them; never rename a live field to simulate deprecation.
- **Ask first** before breaking an existing `.scl` schema or adding new runtime dependencies unless the task explicitly authorizes it.
- **Never** write direct SQL, commit secrets, or use Node-only packages inside QuickJS actions.

## Git checks

Do not bypass hooks with `--no-verify`.

- `pre-commit` runs the supply-chain guard and ESLint on staged files.
- `commit-msg` enforces Conventional Commits (`<= 72` characters, lowercase subject, no trailing period).
- `pre-push` scans the tree and runs `simple lint`.
- `post-checkout`, `post-merge`, and `post-rewrite` scan the tree for hidden code or unapproved install scripts.

If a hook reports `node`, `npx`, or `simple` missing, run Git inside `devbox shell`.

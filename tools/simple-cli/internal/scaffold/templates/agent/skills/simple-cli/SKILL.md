---
name: simple-cli
description: Workflow guide and pre-deploy checklist for the simple CLI across scaffolding, building, linting, testing, and deploying apps. Use when running simple init, new, build, lint, test, deploy, or cleanup.
---

# Simple CLI workflow

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page), and run `simple <command> --help` to confirm installed binary flags:

- **Simple CLI complete command & flag reference:** `https://simple.dev/docs/get-started/architecture/logic-layer/cli/`
- **Testing, SemVer Versioning & `simple cleanup`:** `https://simple.dev/docs/get-started/architecture/logic-layer/testing-and-deployments/`
- **Agent scaffolding & `simple build` agent checks:** `https://simple.dev/docs/features/agents/authoring-and-build-checks/`

## Operational rules

1. **Always scaffold with `simple new ...` rather than copying skeletons by hand:**
   - Apps & logic: `simple new app`, `simple new action` (`--lang ts --scope <org>` or `--lang rust`), `simple new behavior`, `simple new space`.
   - Triggers: `simple new trigger:db`, `simple new trigger:timed`, `simple new trigger:webhook`.
   - Agents & work: `simple new agent`, `simple new task-type` (`--no-agent` for human-only queues), `simple new skill`, `simple new knowledge`, `simple new tool`.
2. **Dependency lockfiles (`npm`, never `pnpm`):** Never run `pnpm` inside `apps/<app>/actions/*` or `spaces/*`. `simple build` and `simple test` run `npm ci --ignore-scripts` against each package's `package-lock.json`. Run `simple deps update <app>` whenever an Action or Space `package.json` changes and commit the updated lockfiles.
3. **Understand check scopes:**
   - `simple build <app>/<action>` builds a single target and skips app-wide agent checks.
   - `simple build <app>` and `simple lint [target]` run `.scl` duplicate-block detection, `TODO(simple):` marker scans across `knowledge/**`, `records/**`, and `actions/*/src/**`, and full agent/task-type/tool-lesson wiring checks.

## Pre-deploy checklist

Before running `simple deploy apps/<app> --env <target>`:

1. Confirm `tables.scl` uses `SimpleID` (`default :id` + `id_prefix`), marks sensitive strings `secret true`, and drops zero live columns without a prior deprecation release.
2. Run `simple lint <app>`, `simple test <app>`, and `simple build <app>` with zero errors.
3. Run `simple deploy apps/<app> --env <target> --dry-run` (use `--progress plain` when capturing logs) to verify the computed SemVer bump and file manifest before publishing.

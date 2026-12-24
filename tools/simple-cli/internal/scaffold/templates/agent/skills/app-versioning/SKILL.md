---
name: app-versioning
description: Manages Simple application SemVer versions, environment promotion, and safe two-phase schema cleanup. Use when versioning an app, promoting dev/staging/prod, or dropping deprecated fields.
---

# App versioning and promotion

## Canonical documentation

Use the hosted platform docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- **Testing, Versioning, and Deployments:** `https://simple.dev/docs/get-started/architecture/logic-layer/testing-and-deployments/`
- **Simple CLI (`deploy`, `install`, `cleanup`):** `https://simple.dev/docs/get-started/architecture/logic-layer/cli/`

## Workflow and guardrails

1. **Source of truth:** `apps/<app>/app.scl` holds `version MAJOR.MINOR.PATCH`.
2. **Start a cycle after a stable release (`prod` -> `dev`):** Pass `--bump patch|minor|major` explicitly (`simple deploy apps/<app> --env dev --bump patch` produces `1.0.1-dev.1`).
3. **Iterate & promote:** Subsequent `dev` deploys auto-increment `-dev.N`; deploying to `staging` produces `1.0.1-staging.1`; deploying to `prod` strips the suffix (`1.0.1`).
4. **Preview first:** Run `simple deploy apps/<app> --env <env> --dry-run` before publishing to inspect the next version and uploaded file list without modifying `app.scl`.
5. **Forward-only history:** Never decrement `version`. Revert faulty code in Git and deploy a new higher version, then commit the updated `app.scl`.
6. **Two-phase column/table removal:** `simple install` refuses destructive drops. Deprecate a column as `optional` (stop reading/writing it; never rename a live column to simulate deprecation) for at least one release before removing it from `tables.scl` and running `simple cleanup <app> --env <env> --field <table>.<field>`.

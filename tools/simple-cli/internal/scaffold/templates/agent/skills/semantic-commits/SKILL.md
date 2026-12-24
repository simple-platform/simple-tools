---
name: semantic-commits
description: Formats Conventional Commits messages and PR titles that pass Simple Platform commitlint and .githooks gates. Use when committing changes or opening pull requests.
---

# Semantic commits and PR titles

## Formatting rules (all repositories)

Every commit header and PR title must follow `type(scope): subject` (or `type: subject` where scope is optional):

1. **Max header length:** `<= 72` characters total.
2. **Case & punctuation:** Lowercase `type`, lowercase `subject` after `: `, and **no trailing period**.
3. **Types:** `feat`, `fix`, `docs`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.
4. **Never bypass hooks:** Never pass `--no-verify`. If `.githooks` cannot find `node`, `npx`, or `simple`, run Git inside `devbox shell`.

## Repository-specific commitlint rules

Always check `commitlint.config.*` at the repository root when present:

- **`simple` monorepo:** `scope` is **required**, and the **first word** of `subject` must be one of: `add`, `bump`, `document`, `extract`, `fix`, `move`, `refactor`, `remove`, `rename`, `resolve`, `revert`, `simplify`, `update` (for example `docs(public-web): update scl relationship reference`).
- **`simple-sdks`:** `scope` is **required** and must be one of: `sdk-ts`, `sdk-space`, `sdk-rust`, `sdk-ui`, `sdk-go`, `sdk-py`, `repo`, `deps`, `deps-dev` (for example `feat(sdk-ui): add DataGrid column pinning`).
- **App workspaces (`simple init`):** Use the app ID or subsystem as scope (for example `feat(com.acme.crm): add invoice approval action`).

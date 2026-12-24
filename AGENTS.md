# Agent Guidelines (`simple-tools`)

This repository contains the developer tools for Simple Platform: `simple-cli` and `contextualizer` (Go), `scl_parser` (Elixir library), and `scl_parser_cli` (Elixir CLI).

## Documentation, `public_docs` references, and pre-PR sync

- **Canonical documentation (`https://simple.dev/docs`, index at `https://simple.dev/docs/llms.txt`):**
  - **Simple CLI & flags:** `https://simple.dev/docs/get-started/architecture/logic-layer/cli/`
  - **Testing, Versioning & `simple cleanup`:** `https://simple.dev/docs/get-started/architecture/logic-layer/testing-and-deployments/`
  - **Agent scaffolding & build checks:** `https://simple.dev/docs/features/agents/authoring-and-build-checks/`
  - **SCL & Expressions:** `https://simple.dev/docs/get-started/architecture/data-layer/scl/` and `https://simple.dev/docs/get-started/architecture/data-layer/expressions-and-records/`
- **Mandatory pre-PR doc sync:**
  - Changing CLI commands, flags, scaffold templates, or build checks requires updating `tools/simple-cli/README.md` in this PR **and** updating the coupled `https://simple.dev/docs` pages (`cli.md`, `testing-and-deployments.md`, `authoring-and-build-checks.md`).
  - Changing `packages/scl_parser` syntax or expression functions requires updating `packages/scl_parser/README.md` **and** `https://simple.dev/docs` (`scl`, `expressions-and-records`).
- **Public `platform` skills:** Canonical source lives right here at `tools/simple-cli/internal/scaffold/templates/agent/skills/` (marketplace-enabled via `.claude-plugin/marketplace.json` and `.agents/plugins/marketplace.json`).

## Architecture history

- Before planning or implementing a change with cross-package or CLI architectural impact, search `architecture_history/*.md` by project name, scope, affected tool/package, and request terms; do not assume the newest file is the right match.
- Read the matching document before changing code and treat its target architecture, constraints, non-goals, and decision history as active context unless newer explicit user decisions supersede them.
- If `architecture_history/` does not exist yet or no matching project document exists, ask the user whether to create `architecture_history/<project-name>.md` (kebab-case). Include status and last-updated date, context, goals, non-goals, engineering principles, current-state findings, target architecture, boundaries, contracts, phased delivery plan, validation, risks, and a dated decision history.
- When an architectural decision is made or revised, update the document in the same PR and append a dated `Decision history` entry recording what changed, why, and what it supersedes (preserving superseded decisions instead of deleting them).

## Repository layout

- `tools/simple-cli/` — Go CLI (`cmd/simple/main.go`, `internal/cli/`, `internal/scaffold/`, `internal/fsx/`)
- `tools/contextualizer/` — Go CLI for LLM code packaging
- `tools/scl_parser_cli/` — Standalone Elixir CLI for parsing `.scl` to JSON
- `packages/scl_parser/` — Elixir SCL and expression parser library

## Engineering rules

- **Go (`1.25+`):**
  - Use Cobra (`internal/cli/`) for argument parsing and return errors from `RunE` (call `os.Exit` only in `main.go`).
  - Wrap errors with context: `fmt.Errorf("failed to ...: %w", err)`.
  - Inject `fsx.FileSystem` for filesystem I/O; never touch the real disk in unit tests (use `MockFileSystem` and `MockTemplateFS`).
  - Write table-driven tests (`go test ./...`) targeting 90%+ coverage on business logic.
  - Use `DirPerm` and `FilePerm` constants instead of hardcoded permission bits.
  - Embed static scaffold assets with `//go:embed`.
- **Elixir (`packages/scl_parser`, `tools/scl_parser_cli`):**
  - Run `mix test` and `mix credo --strict`; keep `warnings_as_errors: true` clean.
- **Zero warnings:** Fix all `go vet`, `golangci-lint`, and compiler warnings before opening a PR.

## Routine checks

From the repository root (inside `devbox shell`):

```bash
pnpm build
pnpm lint
pnpm test
pnpm tidy
```

Inside a Go tool directory (for example `tools/simple-cli/`):

```bash
go fmt ./...
go vet ./...
go test ./...
```

# Simple Tools

Developer tools for building, parsing, testing, and deploying [Simple Platform](https://simple.dev) applications.

## Tools and packages

| Package | Language | Purpose | Docs |
| --- | --- | --- | --- |
| `tools/simple-cli` | Go | Scaffold, build, lint, test, and deploy Simple apps | [Simple CLI](./tools/simple-cli/README.md) |
| `tools/contextualizer` | Go | Package source directories into LLM context files | [Contextualizer](./tools/contextualizer/README.md) |
| `tools/scl_parser_cli` | Elixir | Parse `.scl` files into JSON from the command line | [SCL Parser CLI](./tools/scl_parser_cli/README.md) |
| `packages/scl_parser` | Elixir | Line-aware SCL and expression parser library | [SCL Parser](./packages/scl_parser/README.md) |

## Prerequisites

Install [Devbox](https://www.jetify.com/devbox) and run `devbox shell` at the repository root to load Go, Node.js, pnpm, and Elixir.

## Build and test

```bash
pnpm build   # Build all tools via Turbo
pnpm test    # Run Go and Elixir test suites
pnpm lint    # Run linters across all packages
pnpm tidy    # Tidy Go modules
```

## Quick start

```bash
./tools/simple-cli/simple init my-workspace
cd my-workspace
../tools/simple-cli/simple new app com.acme.crm "CRM"
```

Full platform and CLI documentation lives at [simple.dev/docs](https://simple.dev/docs).

## Public Agent Skills (`platform` plugin)

This repository is the canonical home and plugin marketplace for Simple Platform's 16 public app-building skills (`tools/simple-cli/internal/scaffold/templates/agent/skills/`). They are both embedded directly in `simple-cli` and installable as a marketplace plugin, referencing [simple.dev/docs](https://simple.dev/docs).

**Claude Code:**

```bash
claude plugin marketplace add simple-platform/simple-tools
claude plugin install platform@simple-tools
```

**Codex:**

```bash
codex plugin marketplace add simple-platform/simple-tools
codex plugin add platform@simple-tools
```

**Keeping skills up to date:**
- **Claude Code:** Enable auto-update under `/plugin` → **Marketplaces** → `simple-tools` (third-party marketplaces default to off).
- **Codex:** Run `codex plugin marketplace upgrade simple-tools` and re-add `platform@simple-tools` when updating (the IDE extension reads `.agents/skills/` directly).
- **Antigravity, Cursor, Copilot & other `.agents/skills/` harnesses:** Run `simple skills update` (add `--internal` if you have access to private `simple-platform/skills`), use `npx skills add simple-platform/simple-tools` / `npx skills update`, or run `simple docs update` inside an initialized app workspace.

The plugins carry no hardcoded `version` field so every commit on `main` counts as an update.

## Contributing

Read [AGENTS.md](./AGENTS.md) and [REVIEW.md](./REVIEW.md) before opening a pull request. Use Conventional Commits (`feat:`, `fix:`, `docs:`).

## License

Apache 2.0 — see [LICENSE](./LICENSE).

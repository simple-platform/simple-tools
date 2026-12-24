# {{.ProjectName}}

A Simple Platform application workspace.

## Structure

```
{{.ProjectName}}/
├── .agents/skills/         # Bundled public Simple Platform skills (auto-discovered by Antigravity & Codex)
├── .codex/config.toml      # Codex CLI & ChatGPT desktop plugin config (platform@simple-tools)
├── .claude/settings.json   # Claude Code marketplace config (auto-update enabled)
├── apps/                   # Application packages (tables.scl, records/, actions/, spaces/, knowledge/)
├── architecture_history/   # Project-level architecture plans & dated decision logs (create on first design)
├── AGENTS.md               # Workspace rules and commands for engineers and agents
└── README.md
```

## Common commands

| Command                                                            | Purpose                                |
| ------------------------------------------------------------------ | -------------------------------------- |
| `simple new app <app> <name>`                                      | Create an application                  |
| `simple new action <app> <name> --lang ts\|rust`                   | Scaffold an Action                     |
| `simple new space <app> <name> "<Display name>"`                   | Scaffold a React Space                 |
| `simple new agent <app> <name> "<Display name>"`                   | Create an agent and persona            |
| `simple new task-type <app> <name> "<Plural name>" [--no-agent]`   | Create a task type                     |
| `simple new tool <app> <name> [--task-type <type>]`                | Set up a tool                          |
| `simple new skill <app> <name> ["<Title>"] --task-type <type>`     | Add a task-type skill                  |
| `simple new knowledge <app> <name> ["<Title>"] --task-type <type>` | Add runtime reference knowledge        |
| `simple build <app>`                                               | Build actions and spaces               |
| `simple test <app>`                                                | Run action and behavior tests          |
| `simple lint [target]`                                             | Lint actions and check `.scl` files    |
| `simple deploy apps/<app> --env <env>`                             | Deploy schema, logic, and spaces       |
| `simple skills update [--internal]`                                | Fetch latest public or internal skills |

## Quick start

```bash
simple new app com.mycompany.crm "CRM"
```

Edit `apps/com.mycompany.crm/tables.scl`, optionally scaffold an action or space, then run `simple test` and `simple deploy`.

## Documentation

- **Platform & API docs:** [simple.dev/docs](https://simple.dev/docs)
- **Workspace rules:** [AGENTS.md](./AGENTS.md)
- **Architecture & decision history:** Record project and app architectural decisions, invariants, and gotchas in `architecture_history/<project-or-app>.md`.
- **Public agent skills:** Install the `platform` plugin from [`simple-platform/simple-tools`](https://github.com/simple-platform/simple-tools) and enable marketplace auto-update in Claude Code / Codex, or run `simple skills update` (add `--internal` if you have access to `simple-platform/skills`) / `simple docs update`.

## Git checks

Git hooks validate staged files, commit messages (Conventional Commits, <= 72 chars, lowercase subject, no period), and run `simple lint` before push. Never bypass hooks with `--no-verify`. Enter `devbox shell` if `node`, `npx`, or `simple` is not on your `PATH`.

<h1 align="center">Simple CLI</h1>

<p align="center">
  <strong>The command-line interface for the Simple Platform</strong><br>
  <em>Build, test, and deploy enterprise applications</em>
</p>

<p align="center">
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-blue.svg" alt="License"></a>
  <a href="#installation"><img src="https://img.shields.io/badge/go-%3E%3D1.25.5-00ADD8.svg" alt="Go Version"></a>
  <a href="#contributing"><img src="https://img.shields.io/badge/PRs-welcome-brightgreen.svg" alt="PRs Welcome"></a>
</p>

---

## Overview

**Simple CLI** (`simple`) is the official tool for managing Simple Platform projects. It allows you to:

- Initialize new workspaces
- Scaffold applications, actions, behaviors, triggers, and spaces

---

## Installation

### Install with npm

```bash
npm install -g @simpleplatform/cli
```

This puts `simple` on your `PATH`, where npm keeps the commands it installs. It needs Node.js 18 or later.

The package is small and holds no program. It downloads the program for your machine from the [release](https://github.com/simple-platform/simple-tools/releases) of the same version, checks it against the SHA-256 the package was published with, and keeps it inside the package's own folder. That happens while the package installs. Where install scripts are turned off, it happens the first time you run `simple` instead: pnpm asks before it runs them, and npm can be set to skip them.

The CLI is released for macOS on Apple silicon and for Windows on x64. On any other machine the package installs, and `simple` says that it is not released for that machine.

### Install a Release

```bash
curl -fsSL https://raw.githubusercontent.com/simple-platform/simple-tools/main/tools/simple-cli/install | bash
```

The installer downloads the newest release of the CLI for your machine, checks it against the SHA-256 published with that release, and puts it at `~/.simple/bin/simple`. The CLI keeps everything it uses under `~/.simple`, and its own program lives there too.

It then adds `~/.simple/bin` to your `PATH` in your shell's profile. Open a new terminal, or `source` the file it names, and `simple` is there.

Releases are published on the [releases page](https://github.com/simple-platform/simple-tools/releases) under tags named `v<version>-simple-cli`. Each carries one program per supported machine, and `simple-cli-checksums.txt` with the SHA-256 of each:

| Machine                | File                           |
| ---------------------- | ------------------------------ |
| macOS on Apple silicon | `simple-cli-darwin-arm64`      |
| Windows on x64         | `simple-cli-windows-amd64.exe` |

**If you would rather not change your `PATH`**, link the program from a folder that is already on it:

```bash
mkdir -p ~/.local/bin
ln -s ~/.simple/bin/simple ~/.local/bin/simple
```

`simple version update` follows the link and replaces the program it points at.

**Windows (x64):**

In Git Bash, the installer above works as it is and installs `~/.simple/bin/simple.exe`. It adds the folder to the `PATH` of Git Bash only.

For PowerShell or the Command Prompt, download `simple-cli-windows-amd64.exe` from the release, save it as `%USERPROFILE%\.simple\bin\simple.exe`, and add `%USERPROFILE%\.simple\bin` to your `PATH`.

**By hand, on macOS (Apple silicon):**

```bash
# The release to install: the newest "Simple CLI" on the releases page
VERSION=1.0.0

mkdir -p ~/.simple/bin
curl -fsSL -o ~/.simple/bin/simple.download \
  "https://github.com/simple-platform/simple-tools/releases/download/v${VERSION}-simple-cli/simple-cli-darwin-arm64"
chmod +x ~/.simple/bin/simple.download
mv ~/.simple/bin/simple.download ~/.simple/bin/simple

export PATH="$HOME/.simple/bin:$PATH"
```

Put the last line in your shell's profile to keep it. Download with `curl` as above rather than a browser: macOS quarantines a program a browser downloaded and refuses to start it. The download is saved beside the program and then moved over it, because macOS stops trusting a program whose file was written into in place.

### Update

```bash
# Show the installed version and whether a newer one is out
simple version

# Download the newest release for this machine and replace the installed program
simple version update
```

The CLI also looks for a newer release by itself, at most once a day, and tells you when there is one. It only does so for a person at a terminal: it says nothing in a script, in CI, or with `--json`.

**A copy installed with npm** updates the same way. `simple version update` replaces the program inside the package's folder, and `simple` runs the new one from then on. npm goes on listing the version it installed, because npm did not make the change. To update through npm instead, install the package again:

```bash
npm install -g @simpleplatform/cli@latest
```

### Install from Source

**Prerequisites**: Go 1.25.5 or later ([Download](https://golang.org/dl/))

```bash
# Clone the repository
git clone https://github.com/simple-platform/simple-tools.git
cd simple-tools/tools/simple-cli

# Build the binary
go build -o simple ./cmd/simple

# Install it where the CLI keeps everything else
mkdir -p ~/.simple/bin
mv simple ~/.simple/bin/simple
```

### Verify Installation

```bash
simple --help
```

---

## Quick Start

```bash
# 1. Initialize a new workspace
simple init my-project && cd my-project

# 2. Create an application
simple new app com.mycompany.crm "Customer CRM"

# 3. Create a server-side action
simple new action com.mycompany.crm send-email "Send Email" \
  --scope mycompany \
  --env server
```

---

## Command Reference

### Global Flags

| Flag         | Description                                           |
| ------------ | ----------------------------------------------------- |
| `--json`     | Output results in JSON format (useful for scripts/CI) |
| `-h, --help` | Show help for any command                             |

---

### `simple build`

Build an application's actions and spaces. A Go action succeeds after its
metadata is generated; the note says the platform compiles its module at deploy.

A TypeScript action is built into its `build` folder: `release.wasm` when its
execution environment is `server` or `both`, and `release.async.wasm` when it
is `client` or `both`. For `client` and `both` the build also writes
`release.browser.wasm`, a browser file that hands each platform call to the
page and is called again with the answer. An action on `@simpleplatform/sdk`
below 2.0 gets no such file, and neither does one whose browser file cannot be
made; the build then says why and still succeeds. If the list of which actions
run where (`records/10_actions.scl`) cannot be read, the build stops.

**Usage:**

```bash
simple build [app-path] [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-path` | No | Path to the application directory. Defaults to current directory. |

**Flags:**
| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--concurrency` | `-c` | `NumCPU` | Number of concurrent build workers. |
| `--verbose` | `-v` | `true` | Enable verbose output. |
| `--json` | | `false` | Output build results in JSON. |

**Examples:**

```bash
# Build current app
simple build

# Build specific app with custom concurrency
simple build apps/com.company.crm --concurrency 8
```

---

### `simple lint`

Lint the workspace or one app, action, or space:

```bash
simple lint [target] [--fix]
```

The SCL check parses every `.scl` file in scope, runs the app record checks
used by `simple build`, and reports both locations when top-level blocks in
one app repeat the same kind and parser name. Parser errors include the
parser's line when available; otherwise the report says that no line was
provided. `--fix` does not rewrite `.scl` files.

---

### `simple validate`

Run the Space kind and Custom View configuration checks for a workspace or app.
Full app builds and `simple lint` run these checks too.

```bash
simple validate
simple validate com.company.crm
```

The CLI checks locally readable values. Expressions it cannot resolve are
validated when the records are installed.

---

### `simple test`

Run tests for applications, actions, or record behaviors.

Each target runs under its own test runner: TypeScript and JavaScript under
Vitest, Rust actions under `cargo test`. A Rust action's tests run on this
machine against the SDK's test seam, so they need no wasm build and no emulator.

**Usage:**

```bash
simple test [app-id] [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-id` | No | Target app ID. If omitted, runs all tests in the workspace. |

**Flags:**
| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--action` | `-a` | - | Run tests for a specific action. |
| `--behavior` | `-b` | - | Run tests for a specific record behavior. |
| `--coverage` | | `false` | Enable code coverage reporting. Vitest targets only; Rust coverage is a separate tool (`cargo-llvm-cov`), so Rust actions run without it and the run says so. |
| `--json` | | `false` | Output results in JSON format. |

**Examples:**

```bash
# Run all tests
simple test

# Run all tests for an app
simple test com.mycompany.crm

# Test specific action
simple test com.mycompany.crm --action send-email

# Test behavior
simple test com.mycompany.crm --behavior order
```

---

### `simple deps update`

Select dependency versions from each action or space `package.json` and write
the result to its `package-lock.json`. `simple build` and `simple test` install
from that lock with `npm ci --ignore-scripts`. If a folder has no lock file yet,
its first install uses `npm install --ignore-scripts` and creates one.

On macOS, `simple build` and `simple test` keep one shared copy of each locked
package set under `~/.simple/cache/npm` and clone it into each folder on APFS.
Linux and Windows run `npm ci --ignore-scripts` directly with no shared cache.
Set `SIMPLE_NO_NPM_CACHE=1` to turn the shared cache off on macOS.

```bash
simple deps update com.acme.crm/action-name
simple deps update com.acme.crm
simple deps update --all
```

The command prints each changed lock file. Commit those files before deploying;
deploy checks that every TypeScript action and space has a tracked, committed
lock file.

---

### `simple deploy`

Deploy an application to an environment: build its actions and spaces, bump the version in `app.scl`, upload the files the server does not have yet, publish the version, and install it. Deploy runs the same app build and agent checks as `simple build <app>` before it collects files. A failed build stops deploy, and `--dry-run` builds too.

**Usage:**

```bash
simple deploy <app-path> --env <environment> [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-path` | Yes | Path to the application directory, e.g. `apps/com.mycompany.crm`. |

**Flags:**
| Flag           | Default      | Description                                                                           |
| -------------- | ------------ | ------------------------------------------------------------------------------------- |
| `--env`        | _(required)_ | Target environment (`dev`, `staging`, `prod`).                                        |
| `--bump`       | -            | `patch`, `minor` or `major`. Required for the first deploy after a prod release.      |
| `--dry-run`    | `false`      | Show the version and the files a deploy would upload, and change nothing (see below). |
| `--no-install` | `false`      | Publish the version without installing it.                                            |
| `--progress`   | `auto`       | How progress is shown: `auto`, `tty` or `plain` (see below).                          |
| `--json`       | `false`      | Print one JSON document instead of progress (see below).                              |

**Progress output:**

A deploy runs as a list of steps: load project config, authenticate, bump version, collect files, connect, compare with server, upload files, publish version, install. Progress goes to stdout.

- **On a terminal** the list is drawn live and repainted in place: every step is shown, pending ones included, with a spinner, its duration, and a progress bar while files are collected and uploaded. When the deploy ends, the finished list stays on screen, followed by the result line.
- **Anywhere else** (a pipe, a file, a CI log) each event is one plain line with no escape sequences: `[n/N] Step` when a step starts, then `✓` done, `✗` failed, `-` skipped or `■` interrupted, with the step's detail and duration. Upload progress is printed at most every 10 seconds, and a step that has printed nothing for 30 seconds prints `still running (<duration>)`, so CI jobs do not time out on silence.
- `auto` picks the live view only when stdout is a terminal, `TERM` is not `dumb` and `CI` is unset, `false` or `0`. `--progress=tty` or `--progress=plain` overrides that choice. `--json` shows no progress at all.
- With `CI` set to `false` or `0`, the live view is drawn without colour: the colour library treats any non-empty `CI` as a non-terminal.

```text
🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
...
[7/9] Upload files
      104/312 files · 4.1/12.4 MB (33%)
      208/312 files · 8.3/12.4 MB (66%)
[7/9] ✓ Upload files: 312 files · 12.4 MB (28s)
[8/9] Publish version
[8/9] ✓ Publish version: com.acme.crm@1.4.3-dev.5 (18.3s)
[9/9] Install to dev
      still running (30s)
      still running (1m00s)
      still running (1m30s)
[9/9] ✓ Install to dev: 1.4.3-dev.5 (1m52s)
✅ Deployed com.acme.crm@1.4.3-dev.5 (Installed) in 3m21.86s
```

**Failures and interrupts:** when a deploy fails or is interrupted, it says what it left behind before the error: `app.scl` already bumped on disk, or a publish or install the server may still finish after the CLI stopped waiting, and the `simple install` command to run next. Ctrl+C or `SIGTERM` stops the deploy gracefully: the current step gets up to 2 seconds to stop (on a terminal, `Waiting for "<step>" to stop` shows while it does), and the error names where the interrupt stopped it, e.g. `deploy interrupted during "Upload files" after 4.2s`. A second Ctrl+C exits at once. The exit code is 1. On a terminal, Ctrl+Z suspends the deploy as usual.

**Dry run:** `--dry-run` builds the app, loads `simple.scl` and `app.scl`, computes the version a deploy would bump to, collects the files and lists them, sorted by path. It does not sign in (the environment's API key need not be set), does not connect to the server and does not write `app.scl`, so the listed `app.scl` hash is the file as it is on disk; a real deploy uploads it with the new version.

**JSON output (`--json`):** stdout carries at most one JSON document and nothing else, and no progress is printed. A `.env` file that fails to load is still reported, as a plain `warning: ...` line on stderr. Errors go to stderr as `{"error": "..."}` and the exit code is 1.

| Outcome                           | stdout                                                                                                                                               | Exit code |
| --------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- | --------- |
| Success                           | `{"status":"success","app_id","version","files":{"total","new","cached"},"duration_ms"}`, plus `"installed","install_success"` unless `--no-install` | 0         |
| Published, install failed         | `{"status":"error","error":"deploy successful but install failed: ...","app_id","version"}`                                                          | 1         |
| Dry run                           | `{"dry_run":true,"version","files":[{"path","hash","size"}]}`, files sorted by path                                                                  | 0         |
| Any other failure or an interrupt | nothing                                                                                                                                              | 1         |

When the connection drops or the reply times out during the install, the server may still be installing, and the error reads `deploy successful but the install result is unknown: ...` instead.

**Examples:**

```bash
# First deploy to dev after a prod release
simple deploy apps/com.mycompany.crm --env dev --bump patch

# Preview what would be uploaded
simple deploy apps/com.mycompany.crm --env dev --dry-run

# Plain progress lines, e.g. under a terminal-emulating CI runner
simple deploy apps/com.mycompany.crm --env staging --progress=plain
```

---

### `simple install`

Install the latest deployed version of an application in an environment (migrations, service configuration, cache warming). `simple deploy` installs by default; use this after `--no-install`, or to retry an install that failed.

**Usage:**

```bash
simple install <app-id> --env <environment> [flags]
```

**Flags:**
| Flag | Default | Description |
|------|---------|-------------|
| `--env` | _(required)_ | Target environment (`dev`, `staging`, `prod`). |
| `--progress` | `auto` | How progress is shown: `auto`, `tty` or `plain`, as for `simple deploy`. |
| `--json` | `false` | Print `{"status":"success","app_id","version","env","duration_ms"}` on success and nothing else on stdout; errors go to stderr as `{"error": "..."}`. |

The steps are load project config, authenticate, connect, and install. The server does not cancel an install when the CLI disconnects: after an interrupt, or a dropped connection, let it finish before running `simple install` again.

---

### `simple cleanup`

Permanently delete tables and fields, and their data, from an application in an environment. An install refuses a version that would drop a table or a field; this is the separate step that removes them on purpose. You name exactly what to remove, see everything that will be deleted, and confirm. Afterwards, install the version again.

**Usage:**

```bash
simple cleanup <app-id> --env <environment> [--table <table>]... [--field <table.field>]... [flags]
```

**Flags:**
| Flag | Default | Description |
|------|---------|-------------|
| `--env` | _(required)_ | Target environment (`dev`, `staging`, `prod`). |
| `--table` | | Table to remove. Repeat the flag for more tables. |
| `--field` | | Field to remove, written `table.field` (exactly one dot). Repeat the flag for more fields. At least one `--table` or `--field` is required. |
| `--yes` | `false` | Remove without asking for confirmation. Refused on a production environment. |
| `--json` | `false` | Never ask. Print one JSON document on stdout (see below); errors go to stderr as `{"error": "..."}`. |

The command loads the project config, authenticates, connects, and asks the server what the removal would delete. It prints that plan: each table or field with its row count (for a field, the rows that hold a value), the metadata that goes with it (fields, relationships and so on, as the server counts them), an `also removes from <app-id>: <count> <what>` line for each kind of record of another application that goes with it (for example `also removes from com.mycompany.billing: 2 db events`), and a `blocked:` line for each thing that stops it. An item that is not in the database any more shows as leftover metadata only.

- A plan with a blocked item removes nothing and exits 1, without asking.
- Otherwise the command asks you to type the app id. Anything else prints `Nothing was removed.` and exits 1.
- Without a terminal on stdin and without `--yes`, it prints the plan, says that nothing was removed and that `--yes` runs it, and exits 0.
- With `--yes`, it removes without asking. The request carries the fingerprint of the plan that was shown, so the server refuses it if the plan has changed since.
- The request also says how the removal was confirmed: `typed` when you typed the app id, `flag` when `--yes` let it through. On a production environment the server accepts a removal only when the app id was typed, so `--yes` is refused there: the command prints the server's message, removes nothing and exits 1. Run it on a terminal and type the app id.

After a removal it prints `Removed.` and the `simple install` command to run next. Ctrl+C or `SIGTERM` during the removal stops the CLI, not the server: when the CLI stops waiting before the server answers, it says the server may still be removing, and running the command again without `--yes` shows what is left.

**JSON output (`--json`):** the command never asks, and prints exactly one document on stdout.

| Outcome                           | stdout                                                                                                                                           | Exit code |
| --------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ | --------- |
| Plan only (no `--yes`)            | `{"plan":{"app_id","fingerprint","blocked","items":[{"kind","name","in_database","rows","metadata","other_apps","blockers"}]},"executed":false}` | 0         |
| Blocked plan                      | the same document, `"executed":false`                                                                                                            | 1         |
| Removed (`--yes`)                 | `{"plan":...,"executed":true}`, the plan the server removed                                                                                      | 0         |
| Any other failure or an interrupt | nothing                                                                                                                                          | 1         |

An item carries `other_apps`, a list of `{"app_id","what","count"}`, only when its removal also takes records of other applications.

**Examples:**

```bash
# See what removing a table and a field would delete; nothing is removed
simple cleanup com.mycompany.crm --table old_thing --field project.code --env dev --json

# Remove them, asking for the app id first
simple cleanup com.mycompany.crm --table old_thing --field project.code --env dev

# Remove them without asking, e.g. from a script
simple cleanup com.mycompany.crm --table old_thing --env staging --yes
```

---

### `simple auth`

Manages Proof-of-Possession (PoP) machine authentication for the Simple Platform.

---

#### `simple auth status`

Display currently enrolled cryptographic keypairs and cached JWT sessions.

**Usage:**

```bash
simple auth status
```

**Flags:**
| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Emit output as JSON for automation. |

---

#### `simple auth enroll`

Generate a machine keypair and enroll it with the Identity service.

**Usage:**

```bash
simple auth enroll --env <environment>
```

**Flags:**
| Flag | Default | Description |
|------|---------|-------------|
| `--env` | _(required)_ | Target environment (`dev`, `staging`, `prod`). |
| `--json` | `false` | Emit output as JSON for automation. |

---

#### `simple auth logout`

Clear the cached session token for an environment. The next deploy or install will re-authenticate automatically.

**Usage:**

```bash
simple auth logout --env <environment>
```

**Flags:**
| Flag | Default | Description |
|------|---------|-------------|
| `--env` | _(required)_ | Target environment (`dev`, `staging`, `prod`). |
| `--json` | `false` | Emit output as JSON for automation. |

---

### `simple init`

Initialize a new Simple Platform workspace.

**Usage:**

```bash
simple init <path>
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `path` | Yes | The directory to initialize. Can be `.` for current directory or a new folder name. |

**Examples:**

```bash
# Create a new project in a new folder
simple init my-new-project

# Initialize in current directory
simple init .
```

---

### `simple skills update`

Fetch the latest public `platform` skills from
[`simple-platform/simple-tools`](https://github.com/simple-platform/simple-tools)
and install or update them in your global agent skill directories
(`~/.agents/skills/` and `~/.gemini/config/skills/`). `install` works as an
alias (`simple skills install`).

**Usage:**

```bash
simple skills update [flags]
```

**Flags:**

| Flag         | Default | Description                                                                              |
| ------------ | ------- | ---------------------------------------------------------------------------------------- |
| `--internal` | `false` | Also fetch internal skills from `simple-platform/skills` (requires private repo access)  |
| `--dir`      | `""`    | Install skills into this directory instead of the default global agent skill directories |
| `--json`     | `false` | Print one JSON document with `targets`, `public`, optional `internal`, and `upToDate`       |

The command tracks files it installs in `~/.simple/skills-manifest.json` so
removed skills are pruned on later updates. Existing symlinks (for example,
links managed by `skills/install.sh`) and unmanaged skills are left untouched.

With `--internal`, authentication tries `GH_TOKEN` / `GITHUB_TOKEN` first, then
`git clone` over HTTPS and SSH. If the private repository is not accessible,
public skills are still updated and the command exits 1 with an access error.

**Examples:**

```bash
# Install or update public platform skills globally
simple skills update

# Also install internal skills (Simple Platform engineers only)
simple skills update --internal

# Install into a custom folder
simple skills update --dir ./my-skills
```

---

### `simple docs update`

Refresh the public `platform` skills shipped with the CLI. Run this from
any directory inside a workspace. Changed and missing skills are updated;
files added by the team are left alone. The tool owns files it ships in
`.agents/skills/` (and cleans up legacy `.simple/context/` and `.agent/` files
when upgrading older workspaces), and `simple docs update` overwrites edits to
them (`git diff` shows what changed). Put team guidance in `AGENTS.md` or new
files. The current root template is kept in `.agents/.cli/AGENTS.template.md`
for comparison. The command never touches packages. It changes nothing and says
why when a newer release of the CLI wrote the docs (update the CLI first), or
when a guidance folder or file is a link leading outside the repository.

**Usage:**

```bash
simple docs update
```

Use `--json` for one JSON document containing `updated`, `removed`, optional
`removalFailures`, and `upToDate` fields.

---

### `simple new app`

Create a new application within the workspace.

**Usage:**

```bash
simple new app <app-id> <name> [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-id` | Yes | Unique reverse-domain identifier (e.g., `com.mycompany.crm`). |
| `name` | Yes | Human-readable display name (e.g., "Customer CRM"). |

**Flags:**
| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--desc` | `-d` | `""` | A brief description of the application. |

**Examples:**

```bash
# Create a CRM app
simple new app com.mycompany.crm "Customer CRM"

# Create with description
simple new app com.mycompany.inventory "Inventory System" \
  --desc "Manages warehouses and stock"
```

---

### `simple new action`

Scaffold a new TypeScript action inside an application.

**Usage:**

```bash
simple new action <app> <name> <display_name> [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app` | Yes | The ID of the target application (must exist in `apps/`). |
| `name` | Yes | The action name in kebab-case (e.g., `send-email`). |
| `display_name` | Yes | Human-readable name for the UI (e.g., "Send Email"). |

**Flags:**
| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--scope` | `-s` | Required for `--lang ts` | The NPM scope for the package (without `@`). A Rust action's crate is named after the action and is never published to a registry, so it takes no scope. |
| `--env` | `-e` | `server` | Execution environment: `server`, `client`, or `both`. |
| `--desc` | `-d` | `""` | Description of the action. |
| `--lang` | `-l` | `ts` | Programming language: `ts` or `rust`. |

**Examples:**

```bash
# Create a server-side action
simple new action com.mycompany.crm send-invite "Send Invite" \
  --scope mycompany \
  --env server

# Create a client-side action (e.g., for UI logic)
simple new action com.mycompany.crm validate-form "Validate Form" \
  --scope mycompany \
  --env client

# Create a Rust action (a cargo crate; no NPM scope)
simple new action com.mycompany.crm close-lead "Close Lead" \
  --lang rust \
  --env server
```

**Making an action callable by an agent:** a scaffolded action is not a tool. It
becomes one when its doc comment says so, with the `@tool`, `@shortdesc` and
`@usewhen` tags the build carries into `action.json` — see [the action exposure vocabulary](docs/action-exposure-vocabulary.md).

The agent commands are `simple new agent`, `simple new task-type` (including
`--no-agent`), `simple new skill`, `simple new knowledge`, and `simple new tool`
(with optional `--task-type`); see [Agents](#agents) for examples.

### Agents

Create an agent, its kind of work, guidance, and tool links with these commands:

```bash
simple new agent com.acme.shop support "Support Agent"
simple new task-type com.acme.shop returns "Returns" --agent support
simple new task-type com.acme.shop approvals "Approvals" --no-agent
simple new skill com.acme.shop order-policy "Order Policy" --task-type returns
simple new knowledge com.acme.shop order-terms "Order Terms" --task-type returns
simple new tool com.acme.shop process-data --task-type returns
```

The generated persona, playbook, and shape files leave `TODO(simple):` lines to
replace with your app's details. Run `simple build <app>` to see what is left.

---

### `simple new behavior`

Create a new record behavior script and register it in SCL.

**Usage:**

```bash
simple new behavior <app-id> <table-name>
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-id` | Yes | Target App ID. |
| `table-name` | Yes | Name of the table to attach behavior to (e.g., `order`). |

**Examples:**

```bash
simple new behavior com.mycompany.crm order
```

---

### `simple new space`

Create a new React Space package under `apps/<app-id>/spaces/<name>/` and register its `dev_simple_system.space` record in `records/10_spaces.scl`.

**Usage:**

```bash
simple new space <app-id> <name> <display_name> [flags]
```

**Arguments:**
| Argument | Required | Description |
|----------|----------|-------------|
| `app-id` | Yes | Target App ID (must exist in `apps/`). |
| `name` | Yes | Space name in kebab-case (e.g., `sales-dashboard`). |
| `display_name` | Yes | Human-readable display name (e.g., `"Sales Dashboard"`). |

**Flags:**
| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--desc` | `-d` | `""` | Space description. |

**Examples:**

```bash
simple new space com.mycompany.crm sales-dashboard "Sales Dashboard" \
  --desc "Executive overview"
```

**Space kinds and Custom View wiring (`records/*.scl`):**

- `dev_simple_system.space` declares `kind` as `app` (default), `record`, or `embedded`:
  - `app`: Full-canvas Space on `/space/$id` (Page) or Panel; bound by `custom_view` with `type app` and `space_id` (`customization` disallows `view`, `views`, `actions`, and `createDialog`).
  - `record`: Full custom record body bound by a `type record` `custom_view.space_id`; supports `simple.ui.tabs` and `simple.ui.header.actions` (replacing persisted `customization.actions[]` when set) alongside `customization.header`.
  - `embedded`: Mounted inside a `record` view's `customization.view.config.tabs[]` (`kind: "space"`); shares `simple.records.current()` without `simple.ui.tabs` or `simple.ui.header.actions`.
- `dev_simple_system.custom_view` uses `customization.view` for `type record` (with `tabs[]` using `name` and `when`), `customization.views` for `type list`, and `customization.actions[]` for L0/L1 view actions (`name`, `label`, `logic`, optional `confirm`, `selection` on `list` views, and no `"is_active"` or `when` inside action JSON).

---

### `simple new trigger`

Create a new trigger that invokes an existing action.

**Usage:**

```bash
simple new trigger:<type> <app> <name> <display_name> --action <action_name> [flags]
```

**Types:**

#### 1. Timed Trigger (`trigger:timed`)

Runs an action on a schedule.

```bash
simple new trigger:timed <app> <name> <display_name> [flags]
```

**Flags:**
| Flag | Required | Default | Description | Example |
|------|----------|---------|-------------|---------|
| `--action` | Yes | - | The action to link this trigger to. | `--action sync-data` |
| `--frequency` | Yes | - | Schedule frequency: `minutely`, `hourly`, `daily`, `weekly`, `monthly`, `yearly` | `--frequency daily` |
| `--interval` | No | `1` | Number of periods between runs. | `--interval 2` (every 2 days) |
| `--time` | No | `00:00:00` | Time of day to run (HH:MM:SS). | `--time 14:30:00` |
| `--timezone` | No | `UTC` | IANA Timezone. | `--timezone America/New_York` |
| `--days` | No | - | Specific days (MON-SUN). | `--days MON,WED,FRI` |
| `--weekdays` | No | `false` | Run Mon-Fri. | `--weekdays` |
| `--weekends` | No | `false` | Run Sat-Sun. | `--weekends` |
| `--week-of-month` | No | - | For monthly: `first`, `second`, `third`, `fourth`, `fifth`, `last`. | `--week-of-month first` |
| `--start-at` | No | - | ISO8601 start time. | `--start-at 2024-01-01T00:00:00Z` |
| `--end-at` | No | - | ISO8601 end time. | `--end-at 2024-12-31T23:59:59Z` |
| `--on-overlap` | No | `skip` | overlap policy: `skip`, `queue`, `allow`. | `--on-overlap queue` |

**Examples:**

_Daily at 9 AM New York time:_

```bash
simple new trigger:timed com.company.crm daily-sync "Daily Sync" \
  --action sync-data \
  --frequency daily \
  --time "09:00:00" \
  --timezone "America/New_York"
```

_First Monday of every month:_

```bash
simple new trigger:timed com.company.crm monthly-review "Monthly Review" \
  --action run-review \
  --frequency monthly \
  --days MON \
  --week-of-month first
```

---

#### 2. Database Trigger (`trigger:db`)

Fires when a database record is created, updated, or deleted.

```bash
simple new trigger:db <app> <name> <display_name> [flags]
```

**Flags:**
| Flag | Required | Default | Description | Example |
|------|----------|---------|-------------|---------|
| `--action` | Yes | - | The action to link. | `--action process-order` |
| `--table` | Yes | - | Database table to watch. | `--table orders` |
| `--ops` | No | `insert` | Comma-separated operations: `insert`, `update`, `delete`. | `--ops insert,update` |
| `--condition` | No | - | JQ condition for the event. | `--condition '.record.status == "pending"'` |

**Example:**

_Trigger on order creation or update:_

```bash
simple new trigger:db com.company.crm on-order "On Order" \
  --action process-order \
  --table order \
  --ops insert,update \
  --condition '.record.status == "pending"'
```

---

#### 3. Webhook Trigger (`trigger:webhook`)

Creates an HTTP endpoint that triggers the action.

```bash
simple new trigger:webhook <app> <name> <display_name> [flags]
```

**Flags:**
| Flag | Required | Default | Description | Example |
|------|----------|---------|-------------|---------|
| `--action` | Yes | - | The action to link. | `--action handle-payment` |
| `--method` | No | `post` | HTTP method: `get`, `post`, `put`, `delete`. | `--method post` |
| `--public` | No | `false` | Make endpoint public. | `--public` |

**Example:**

_Public webhook for payment callbacks:_

```bash
simple new trigger:webhook com.company.crm payment-hook "Payment Hook" \
  --action handle-payment \
  --method post \
  --public
```

---

### `simple version`

Show the installed version of the CLI and whether a newer one has been released.

**Usage:**

```bash
simple version
simple version update
```

`simple version update` downloads the newest release for this machine and replaces the installed program with it. The download is checked against the SHA-256 published with the release before anything on disk is changed, and a download that does not match changes nothing.

The program is replaced where it is installed, so the account running the command must be able to write to that directory. On Windows a running program cannot be deleted, so the previous one is kept beside the new one as `simple.exe.old` and removed by a later run of the CLI.

**JSON output (`--json`):**

| Command                 | Document                                                               |
| ----------------------- | ---------------------------------------------------------------------- |
| `simple version`        | `{"version","latest","update_available"}`; `version` alone if offline  |
| `simple version update` | `{"status":"updated","from","to"}` or `{"status":"current","version"}` |

**Examples:**

```bash
# What is installed, and is there something newer?
simple version

# Install the newest release
simple version update
```

---

## Contributing

This section is for developers contributing to the **Simple CLI** codebase.

### Repository Structure

```
tools/simple-cli/
├── cmd/simple/         # Entry point (main.go)
├── internal/
│   ├── cli/            # Command implementations (Cobra)
│   ├── scaffold/       # Logic for file generation
│   ├── fsx/            # Filesystem interfaces (for testing)
│   └── scaffold/templates/ # Embedded templates
├── npm/                # The npm package: a launcher that downloads the released program
```

### Architecture Constraints

1.  **Dependency Injection**: Never use `os.Open` directly in logic. Use `fsx.FileSystem` interface.
2.  **Zero-IO Tests**: All unit tests must use `fsx.MockFileSystem`. We target 90%+ coverage.
3.  **Embedded Templates**: All scaffolding assets are compiled into the binary using `//go:embed`.

### Adding a Command

1.  Create `internal/cli/<command>.go`.
2.  Define the Cobra command struct.
3.  Implement logic using `fsx.FileSystem`.
4.  Add unit tests in `internal/cli/<command>_test.go` using mocks.

### Testing

```bash
# Run tests
go test -cover ./...

# Run the npm package's tests
node --test npm/program.test.js

# Lint
golangci-lint run ./...
```

See [AGENTS.md](../../AGENTS.md) for full engineering standards.

---

## License

Apache 2.0

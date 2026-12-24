# Review Rubric (`simple-tools`)

Every pull request — human or agent-authored — is evaluated against these gates before merge.

## 1. Grading oracles and governance
- Never delete, skip, or weaken Go, Elixir, or TypeScript tests to make checks pass.
- Changes to `REVIEW.md`, `AGENTS.md`, `.github/`, or scaffold templates require `@simple-platform/engineering` review via `CODEOWNERS`.

## 2. CLI, template, and docs parity (pre-PR sync)
- Scaffold templates (`templates/space/*`, `templates/AGENTS.md`, etc.) must stay aligned with the platform's canonical React 19, Tailwind v4, and `@simpleplatform/*` versions.
- Generated projects must compile and typecheck cleanly out of the box.
- Any PR changing CLI commands/flags, build/agent checks, or `scl_parser` syntax must update package `README.md`s in this PR and keep the coupled `https://simple.dev/docs` pages (`cli`, `testing-and-deployments`, `authoring-and-build-checks`, `scl`, `expressions-and-records`) in sync.
- Cross-cutting architectural changes must update (or propose creating) `architecture_history/<project-name>.md` with a dated decision entry.

## 3. Verification evidence
- Go changes must pass `go test ./...` and `go vet ./...`.
- Template changes must be verified by generating or building a sample project locally before opening the PR.

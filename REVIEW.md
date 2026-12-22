# Review Rubric (`simple-tools`)

Every pull request — human or agent-authored — is evaluated against these gates before merge.

## 1. Grading Oracles & Governance
- Never delete, skip, or weaken Go or TypeScript tests to make checks pass.
- Changes to `REVIEW.md`, `AGENTS.md`, `.github/`, or scaffold templates require `@simple-platform/engineering` review via `CODEOWNERS`.

## 2. CLI & Template Parity
- Scaffold templates (`templates/space/*`, etc.) must stay aligned with the platform's canonical React 19, Tailwind v4, and `@simpleplatform/*` versions.
- Generated projects must compile and typecheck cleanly out of the box.

## 3. Verification Evidence
- Go changes must pass `go test ./...` and `go vet ./...`.
- Template changes must be verified by generating or building a sample project locally before opening the PR.

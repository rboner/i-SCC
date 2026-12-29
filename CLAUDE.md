# CLAUDE.md

Working rules for agents in this repository. There is no product code yet. The reason for each rule is in `DECISIONS.md`.

## Commands

- `make check`: every deterministic check. Run it before calling a change done.
- `make hooks`: installs the commit hook. Needed once per clone; `make check` fails until it is done.
- `make precommit`: what the commit hook runs (hygiene, secret scan of staged changes).
- `make audit`: known vulnerabilities in the Go modules of `backend/`. Run it after adding or updating a Go module. It needs the network, so it is not part of `make check`.

The backend is Go and lives in `backend/`. `make backend` runs `gofmt`, `go vet`, the tests with the race detector and `golangci-lint` from pinned Docker images, so Go is not installed on the host. It fails if `backend/` has no `go.mod`, a second `go.mod`, or no test that Go can find. The frontend is an npm project in `frontend/`. `make frontend` runs `npm ci` and then its npm scripts `format:check`, `lint`, `typecheck` and `test` from a pinned Node image. It fails if `package.json`, `package-lock.json` or one of those four scripts is missing.

## Hazards

Only things an agent actually got wrong here. Each has an entry under "Agent mistakes" in `DECISIONS.md`.

- A denied tool call is an answer. Do not reach the same thing through a script or another tool.
- A tool that exits 0 may have checked nothing. gitleaks does this when git cannot read the repository, so `scripts/secret-scan.sh` fails on its error line. Keep that guard. For any new check, break the thing on purpose and see the check fail, for its own reason.
- Join a check and the step that depends on it with `&&`, and do not pipe the check into a filter first. With `;`, and later with `| grep`, a commit went through after a failed check.
- Copy commit hashes, versions and digests from command output. One record here named a commit that did not exist.
- A check that reads the repository through git obeys the repository's own git settings. With `color.ui=always` the secret scan read nothing and printed ok. Override the settings a check depends on, and make it fail when it read nothing.

## Never

- Read, print or edit `.env`, `.env.*`, `secrets/`, `*.pem` or `*.key`. Variable names go in `.env.example`, without values.
- Run `git push`, `git commit --no-verify`, `git reset --hard`, `git clean` or `rm -rf`.
- Call the real Claude API from a test. Model calls go through an interface with a fake implementation; `make` removes `ANTHROPIC_API_KEY` from the environment of every check.
- Add an allowlist entry to `.gitleaks.toml` or weaken a check without a `DECISIONS.md` entry in the same commit.

## Dependencies

Before adding a package, image, CI action or tool, follow `docs/dependencies.md` and add its line there. `make check` fails on a pinned tool that has no line.

## Review

- Every change gets one independent review before it goes into `main`. Use the `review-change` skill. For a change with Go files it also starts the `go-reviewer`, and for one with `.vue` files the `vue-reviewer`.
- What counts as a finding is defined in `docs/review-contract.md` and nowhere else.
- Show every reviewer reply to the developer unchanged. The developer decides on each blocking finding, as `docs/triage.md` says. Do not change code for a finding before that.
- A reviewer's reply does not replace the developer reading the diff. Say what changed and where, so that they can.

## Stop and ask when

- a secret or credential is needed;
- a check fails and the only fix you see is to change the check;
- the request conflicts with an approved design in `docs/superpowers/specs/`;
- a review finding is still unclear after you tried to verify it.

## Records

`DECISIONS.md` gets a dated entry for every choice that had an alternative, and an "Agent mistakes" entry whenever an agent gets something wrong.

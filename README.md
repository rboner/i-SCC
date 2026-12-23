# Agent harness

Working rules for building a product with coding agents, set up before any product code exists: one check command, a short context file, one independent reviewer with one contract, written triage of findings, and guardrails for secrets and dependencies.

This repository is the practice run. The design is in `docs/superpowers/specs/2026-12-23-agent-harness-design.md`, the reasons for each choice are in `DECISIONS.md`, and what was run to prove each piece is in `docs/acceptance.md`.

## Run it

Needs git, GNU Make, `jq`, and Docker running.

```bash
make hooks
```

```bash
make check
```

`make hooks` is needed once per clone. `make check` fails until it has been run. The first scan downloads the scanner image. `make check` takes about a minute, most of it the tests of the check scripts; the commit hook takes about one second. The first Go run downloads the Go image and the linter image (about 300 MB each) and fills three Docker volumes with caches: `harness-go-mod`, `harness-go-build` and `harness-golangci`. The first frontend run downloads the Node image (about 76 MB) and fills `harness-npm-cache`.

## How a change meets the parts

1. A session starts. Claude Code loads `CLAUDE.md` and applies the deny list in `.claude/settings.json`.
2. The work is done. A new dependency goes through `docs/dependencies.md` first, and a new or updated Go module through `make audit`.
3. `make check` runs hygiene, the secret scan, the tests of the check scripts and the checks of each area.
4. The `review-change` skill writes the diff to `.review/` and starts the `reviewer` agent with a short packet. The reviewer has no session history, can only read, and replies in the format of `docs/review-contract.md`. If the change touches Go files, the skill starts the `go-reviewer` next to it with the same packet, and for `.vue` files the `vue-reviewer`.
5. The reply is saved unchanged in `docs/reviews/`. Each blocking finding is verified in the code and gets a written outcome, as `docs/triage.md` says. Only then is code changed, and `make check` runs again.
6. `git commit` runs the hook, which runs `make precommit`: hygiene and a secret scan of the staged changes.
7. On a remote, CI runs `make check` and `make audit`.
8. A choice that had an alternative, or a mistake an agent made, gets an entry in `DECISIONS.md`.

## Files

| File | Why it exists |
| :- | :- |
| `Makefile` | One command runs every deterministic check, the same way locally, in the hook and in CI. |
| `scripts/hygiene.sh` | Checks the rules that need no toolchain: no tracked secret files, names only in `.env.example`, a short `CLAUDE.md`, a deny list that still covers `.env`, read-only reviewer agents, an installed hook, a recorded pin for every tool. |
| `scripts/secret-scan.sh` | Runs one pinned scanner for the hook, `make check` and CI, and fails when the scan did not happen. |
| `scripts/check-backend.sh` | Runs `gofmt`, `go vet`, the Go tests with the race detector and `golangci-lint` for `backend/` from pinned images, so Go is not installed on the host. With `audit` it runs `govulncheck` the same way. |
| `scripts/check-frontend.sh` | Runs `npm ci` and the frontend's own format, lint, type check and test scripts from a pinned Node image, so neither Node nor the tools are installed on the host. |
| `scripts/testdata/gomod/` | A three-file Go module that the self-test copies to `backend/`, so the Go checks are tested against real Go code. |
| `scripts/selftest.sh` | Breaks guards one at a time in a temporary copy of the repository and expects the check to fail, and prints how many cases ran. |
| `.gitleaks.toml` | The single scanner configuration, so the hook and CI cannot disagree. |
| `.githooks/pre-commit` | A versioned commit hook that calls `make precommit`. |
| `.gitignore` | Keeps `.env`, key files and review scratch files out of git. |
| `.env.example` | Lists the variable names the project needs, without values. |
| `.claude/settings.json` | Denies the agent secret files and the usual destructive commands. |
| `.claude/agents/reviewer.md` | A reviewer whose tools are Read, Grep and Glob, so it cannot change what it reviews. |
| `.claude/agents/go-reviewer.md` | A second read-only reviewer for Go code, because the developer is new to Go: it names the Go behaviour behind each finding and gives a test to confirm it. |
| `.claude/agents/vue-reviewer.md` | A read-only reviewer for Vue code, asked for by the developer: it names the Vue behaviour behind each finding and how to confirm it. |
| `.claude/skills/review-change/SKILL.md` | Tells the working session how to build a neutral packet, start the reviewers and save their replies. |
| `CLAUDE.md` | The commands, hazards and limits an agent needs in every session, in under 60 lines. |
| `docs/review-contract.md` | The one definition of severity, of a finding and of the reply format. |
| `docs/triage.md` | How a finding is verified and given a written outcome before code changes. |
| `docs/dependencies.md` | The rule for adding a dependency, and one line per dependency. |
| `docs/reviews/` | One file per review: packet, unchanged reply, triage. |
| `DECISIONS.md` | Dated decisions with reasons and alternatives, and the mistakes agents made. |
| `.github/workflows/check.yml` | Runs `make check` on pull requests and on pushes to `main`. |
| `docs/acceptance.md` | What was run for each "Done when" of the design, and what happened. |
| `docs/superpowers/` | The approved design and the implementation plan. |

## Limits

- Deny rules match the text of a command and the paths given to file tools. A script that opens `.env` itself is not stopped. They prevent the usual accident. They are not a sandbox.
- A person can skip the hook with `git commit --no-verify`. The deny list stops an agent from typing that flag, but not its short form `-n`. CI is the second line, once there is a remote.
- The scanner knows the key formats of its pinned version and nothing newer.
- The scanner reads what git prints as a diff. A file that git treats as binary is not scanned: one with a `-diff` attribute, for example.
- The scanner's own configuration skips some paths. `package-lock.json` is one: a token in it is not reported.
- `git cherry-pick`, and a merge that needs no manual step, create commits without running the hook. The history scan in `make check` and CI is what covers those commits.
- The hook's hygiene checks read the working copy, except the one for `.env.example`, which also reads what is staged. A staged change that the working copy no longer shows is caught by CI, or by `make check` on a clean checkout.
- A plain local `git clone` shares object files with its source through hard links. While Docker scans run in both at once, the scanner can fail with "Permission denied". It fails, it does not pass. Run it again, or clone with `--no-hardlinks`.
- Hygiene checks that the deny list still covers `.env`. Any other deny rule can be removed without a check failing.
- The self-test checks which steps `make check` lists and that a failing hygiene, history scan or area target stops it. It cannot check its own step: a `-` in front of the self-test recipe would let `make check` pass over a failing self-test.
- Not every branch of the check scripts has a self-test case. The ones without fail by themselves when hit: a missing `.env.example` or `CLAUDE.md`, a missing `jq`, a `gofmt` that cannot run.
- An untracked file with a key makes the self-test fail, with a message about the self-test and not about the key.
- The same rule is sometimes written in more than one file here. When they disagree, the script is right.
- Nothing forces a review to happen. The records in `docs/reviews/` show whether it did.
- The Go reviewer reads code. `make backend` compiles and tests the Go in `backend/`, and nothing else.
- `make frontend` runs whatever the frontend's four npm scripts say, on a copy of the folder. It cannot tell a real linter from a script that only prints a line, and a script that writes fixes, such as `eslint --fix`, repairs the copy and passes. The self-test runs the real Node image on a project without dependencies. The Vue tools themselves were run once, see `docs/acceptance.md`.
- `make audit` reports a vulnerability only when non-test code can reach the affected function, and only for what the database knows on that day. A vulnerable module that only tests use is not reported. It fails without a network connection.

## Untested

`.github/workflows/check.yml` has never run, because this repository has no remote. On its first run, confirm four things: the job has Docker and `jq`, the scan line says more than zero commits were scanned, a pull request with a fake key fails, and the job finishes inside its ten-minute limit although it has to download the Go, linter and Node images and build with a cold cache. The `make audit` step has never run there either.

## Deliberately absent

- Product code. `make backend` and `make frontend` say so while their folders do not exist.
- An AI review job in CI. It waits for a remote and real pull requests.
- Delivery pipelines, debates between agents, automatic clean-up, and rules extracted automatically from reviews.
- A behaviour check against a running app. It waits for the app.
- Claude Code hooks and sandbox settings.

## Carrying it into the next project

Copy everything except `docs/reviews/*`, `docs/acceptance.md` and `docs/superpowers/`, which belong to this practice run. Start `DECISIONS.md` again, keeping the entries that still apply. Then run `make hooks` and `make check`. Once there is a remote, move `git push` from `deny` to `ask` in `.claude/settings.json`.

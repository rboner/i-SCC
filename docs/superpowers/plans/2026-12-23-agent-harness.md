# Agent harness implementation plan

**Goal:** Build the seven harness pieces, the CI workflow and the README from the design, and prove each "Done when" by running it.

**Spec:** `docs/superpowers/specs/2026-12-23-agent-harness-design.md` (approved; this plan does not reopen it).

**Execution:** One session, tasks in order, one small commit per task. The brief fixed this, so there is no review stop between plan and build.

**Approach:** `make check` comes first because every later piece points at it. Shell and Make only: no runtime is added. The secret scanner runs from a pinned Docker image so nothing is installed on the machine.

## Global constraints (from the spec)

- GNU Make 3.81. No `.ONESHELL`, no `$(file ...)`, no grouped targets.
- Local git only. No remote, no push.
- No product code. No real secrets; fake values are removed after the checks.
- No toolchain installs. Docker, Node 22, `jq` and `gh` exist.
- `CLAUDE.md` under 60 lines.
- Settings, permission rules, skill and subagent syntax come from the current Claude Code docs (read on 2026-12-23), not from memory.
- Every file has a one-sentence reason. It goes in the README file table.

## Files

| File | Responsibility |
| :- | :- |
| `Makefile` | `check`, `precommit`, `hooks`, and one stub target per area (`backend`, `frontend`) |
| `scripts/hygiene.sh` | Checks that need no toolchain |
| `scripts/secret-scan.sh` | Runs the pinned scanner: `staged` for the hook, `repo` for `make check` and CI |
| `.gitleaks.toml` | The one scanner configuration |
| `.githooks/pre-commit` | Calls `make precommit` |
| `.gitignore`, `.env.example` | Keep secrets out of git; list variable names |
| `docs/dependencies.md` | Package rule and one line per dependency |
| `CLAUDE.md` | Agent context |
| `.claude/settings.json` | Deny list |
| `docs/review-contract.md` | The single review contract |
| `.claude/agents/reviewer.md` | Read-only reviewer (`tools: Read, Grep, Glob`) |
| `.claude/skills/review-change/SKILL.md` | Builds the packet, starts the reviewer, saves the report |
| `docs/triage.md` | Triage procedure |
| `docs/reviews/` | One file per review: report plus triage |
| `DECISIONS.md` | Decisions and agent mistakes |
| `.github/workflows/check.yml` | CI, untested |
| `README.md` | What, how, order, what is absent |
| `docs/acceptance.md` | What was run for each "Done when" and what happened |

## Tasks

- [x] **0. First commit.** Design file and this plan.
- [x] **1. `make check` and secrets (pieces 1, 6 partly, 7).** Verify the scanner against the package rule before pulling it and write its entry in `docs/dependencies.md`. Write `Makefile`, both scripts, `.gitleaks.toml`, the hook, `.gitignore`, `.env.example`. `make hooks` installs with `git config core.hooksPath .githooks`.
  Verify: `make check` exits 0 and names `backend` and `frontend` as unchecked. The scan fails, not skips, when Docker is unreachable.
- [x] **2. Settings (piece 6).** `.claude/settings.json` with deny rules for env files, `secrets/`, key files and destructive commands.
  Verify: reading a dummy `.env` is denied and `.env.example` stays readable. Try in this session first; if rules only load in a new session, run `claude -p` in the repo; if that is not possible either, write the manual check.
- [x] **3. Review contract, reviewer, skill, triage (pieces 3, 4, 5).** Contract first, then the agent and skill that point to it by path.
  Verify: `grep` shows the contract's rules exist in one file only.
- [x] **4. `CLAUDE.md` (piece 2).** Written last among the harness files so every line can point at something that already exists.
  Verify: line count under 60 (also a hygiene check); a table in `docs/acceptance.md` maps each line to its command or enforcement.
- [x] **5. CI workflow and README.** Workflow runs `make check` with full history. README marks it untested.
- [x] **6. Acceptance runs on throwaway branches.** Each branch is deleted afterwards.
  - failing check: `make check` exits non-zero;
  - fake secret: the hook blocks the commit;
  - planted bug plus a test that passes against a no-op: reviewer reports both with file and line; triage written in `docs/reviews/`;
  - clean change: reviewer reports no findings.
- [x] **7. `DECISIONS.md` and `docs/acceptance.md`.** Builder choices, mistakes made on the way, results per "Done when". Final `make check` on `main`, clean tree.

## Review focus

Conditions the spec implies but states no check for. Each gets a check in the task that owns it.

1. Fresh clone without `make hooks`: the secret scan would silently not run. `hygiene.sh` fails locally until the hook path is set (task 1).
2. Docker stopped: the scan must fail with a message, never pass (task 1).
3. Repository with no commits, and a git worktree: the scan must work in both, because the harness becomes the first commit of the next project and sessions there may run in worktrees (task 1).
4. `.env.example` caught by the `.env.*` deny rule: the agent must still be able to read it (task 2).
5. An area folder appears before its checks are wired: `make check` must fail instead of reporting the area as fine (task 1).

## What changed while building

- Each hygiene check landed in the commit that added the file it guards, not all in task 1. Otherwise the first harness commit would have failed its own hook.
- The reviewer could not be started from the building session, so the acceptance reviews ran in fresh `claude -p` sessions.
- An eighth step was added: the harness was reviewed by its own reviewer. Its findings led to `scripts/selftest.sh`, which was not in this plan.

Details are in `DECISIONS.md` and `docs/acceptance.md`.

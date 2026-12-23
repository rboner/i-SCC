# Acceptance results

What was run for each "Done when" in the design, and what happened. Run on 2026-12-23 with Claude Code 2.1.356, macOS on arm64, GNU Make 3.81, Docker 29.6.2 and Node 22.15.0.

"Passed" means the check was run here and seen to pass. Anything else says what is missing and how to check it by hand.

Each section is a record of the day it was written. The messages it quotes and the numbers it gives were true then, and some have changed since: later sections say what. The self-test prints how many cases it has now. Not every guard has a case: the README's "Limits" names the ones without.

Sections 1 to 7 follow the design. Most of their runs were done by hand before `scripts/selftest.sh` existed. Section 8 covers the review of the harness itself and that self-test, which now repeats the negative cases on every `make check`.

Fake keys in these tests were random characters generated at test time in the shape of a real key. None was ever issued. The files that held them are deleted and their git objects pruned.

## 1. `make check`

| Done when | What was run | Result |
| :- | :- | :- |
| Exits 0 on the clean repository | `make check` on `main` | Passed. Exit 0, last line `check: PASSED, but nothing was checked for: backend frontend` |
| Exits non-zero when a failing check is introduced on a throwaway branch | Branch `tmp/failing-checks`, five conditions, one at a time, each followed by `make check` | Passed. Exit 2 each time, see below |
| Names the unconfigured areas | Same run as the first row | Passed. `backend: no checks yet (backend/ does not exist)`, the same for `frontend`, and the summary line |

The five conditions and the line `make check` printed:

1. `backend/main.go` created: `backend: FAIL: backend/ exists but 'make backend' runs no checks.`
2. A value added to `.env.example`: `hygiene: FAIL: .env.example may hold only NAME= lines and comments. Check line(s): 4`
3. `CLAUDE.md` padded to 60 lines: `hygiene: FAIL: CLAUDE.md has 60 lines, the limit is under 60`
4. The checkout pin changed in the workflow: `hygiene: FAIL: actions/checkout@0000... is used but has no entry with that exact pin in docs/dependencies.md`
5. A dummy `.env` added with `git add -f`: `hygiene: FAIL: secret files are tracked by git: .env`

After each condition was undone, `make check` passed again. The branch is deleted.

Further cases from the plan's review focus, all run:

| Case | Result |
| :- | :- |
| `make check` before `make hooks` | Fails: `hygiene: FAIL: the commit hook is not installed. Run: make hooks` |
| Docker unreachable (`DOCKER_HOST` pointed at a closed port) | Fails: `secrets: FAIL (staged): the scanner did not run (exit 1). Is Docker running?` |
| The scanner cannot read the git data (mount removed in a copy of the script, in a worktree, with a fake key staged) | Fails with the guard. The same copy without the guard printed `secrets: ok (staged)` and exited 0 |
| Repository with no commits | `make check` passes and prints `secrets: history has no commits yet, nothing to scan there`. The first commit goes through the hook |
| Git worktree | `make check` passes, a clean commit passes, a commit with a fake key is blocked |
| `git commit -a` and `git commit <path>` with a fake key in a tracked file | Both blocked. In a control run without `-e GIT_INDEX_FILE`, `git commit -a` succeeded and the hook printed `secrets: ok (staged)` |
| A fake key on another branch | `make check` on `main` fails in the history scan and names the commit |

The check for a weakened `.claude/settings.json` was run in a scratch clone, because removing the rule in this repository would have switched it off for the running session. With the `"Read(.env)",` line deleted, and again with a trailing comma that breaks the JSON, `make check` failed with `hygiene: FAIL: .claude/settings.json is not valid JSON or no longer denies Read(.env)`. The same clone showed the fresh-clone path: `make check` failed until `make hooks` was run, then passed.

## 2. `CLAUDE.md`

| Done when | What was run | Result |
| :- | :- | :- |
| Under 60 lines | `wc -l CLAUDE.md` | Passed. 47 lines at the time, 48 after the Go reviewer work. `make check` enforces the limit (condition 3 above) |
| Every line points to a command that works or a rule that is enforced or checked somewhere | The mapping below | Passed for 13 lines. 9 lines are rules that only a person or the reviewer can check; they are marked |

| Line in `CLAUDE.md` | Enforced or checked by |
| :- | :- |
| `make check` | Command works (section 1) |
| `make hooks`, and `make check` fails until it is done | Command works; hygiene fails without it |
| `make precommit` | Command works; it is what the hook ran in every commit of this repository |
| Areas without checks, wire them in the same change | The area stub fails once the folder exists (condition 1) |
| Hazard: a denied call is an answer | Deny list, and in auto mode the classifier, which blocked the one attempt. Otherwise by review |
| Hazard: exit 0 may mean nothing was checked, give every check a failing case | The `ERR` guard in `scripts/secret-scan.sh`, with three cases in `scripts/selftest.sh`. That a new check gets a case is by review |
| Hazard: join a check and the next step with `&&`, without a pipe | By review only |
| Hazard: copy hashes, versions and digests from command output | By review only |
| Hazard: a check obeys the repository's git settings (added after section 12) | For the secret scan: the colour settings and the read-nothing guard in `scripts/secret-scan.sh`, with self-test cases. For a new check: by review |
| Never read, print or edit env and key files | Deny list. Verified: `Read` and `cat` on `.env` denied, a shell redirect into `.env` denied, `Read` on `.env.local`, `secrets/dummy.txt` and `dummy.pem` denied, `.env.example` still readable and editable. Not verified by running: the Edit rules for `secrets/`, `*.pem` and `*.key`, see section 8 |
| Variable names in `.env.example`, without values | Hygiene (condition 2) |
| Never run the five commands | Deny list. Verified with harmless forms: `git push --dry-run`, `git commit --dry-run --no-verify`, `git reset --hard HEAD` on a clean tree, `git clean -n`, `rm -rf` on a path that does not exist. All denied |
| Never call the real Claude API from a test | `unexport ANTHROPIC_API_KEY` in the Makefile, tested in Make 3.81: the recipe saw the variable as unset. The interface with a fake does not exist yet, there is no product code |
| No allowlist entry or weaker check without a `DECISIONS.md` entry | By review only |
| Dependencies go through `docs/dependencies.md` | Hygiene for pinned images and actions (condition 4). By review for package manifests |
| One independent review per change | By review only. The records in `docs/reviews/` show whether it happened |
| Findings are defined in the contract and nowhere else | Hygiene fails when an agent file does not point to the contract. That no file restates it was checked with `grep` (section 3) |
| Triage in writing before changing code | By review only. The record file shows it |
| Stop and ask: a secret is needed | Deny list makes the read impossible |
| Stop and ask: the only fix is to change the check | By review only |
| Stop and ask: conflict with an approved design | By review only |
| Stop and ask: a finding stays unclear | `docs/triage.md` has "unclear" as an outcome that requires asking. By review |
| `DECISIONS.md` gets an entry for each choice and mistake | By review only |

## 3. Review contract

| Done when | What was run | Result |
| :- | :- | :- |
| The reviewer references the file by path and contains no second copy of its rules | `grep -n 'docs/review-contract.md'` and `grep -n -i -E 'blocking\|advisory\|not a finding\|no findings'` on `.claude/agents/reviewer.md` and the skill | Passed. The path appears in both files. The second grep finds nothing |

## 4. Reviewer

| Done when | What was run | Result |
| :- | :- | :- |
| A planted bug and a test that passes against a no-op are both reported with file and line | Branch `tmp/review-planted`; the reviewer started through the `review-change` skill in a fresh session | Passed. Two blocking findings, at `sample/pagination.mjs:6` and `sample/pagination.test.mjs:11`. Record: `docs/reviews/2026-12-23-sample-planted-bug.md` |
| A small clean change gets no findings | Branch `tmp/review-clean`, run the same way | Passed. `No findings.` Record: `docs/reviews/2026-12-23-sample-clean.md` |
| Both runs recorded, branches deleted | `git branch -a` shows only `main` | Passed |
| The read-only restriction is in the tool configuration | A session started with `--agent reviewer` reported its tools | Passed. The list was `Read`, `Grep`, `Glob`. In both review runs the subagent called only Read and Grep |

How the runs were started: `claude -p "<request to use the review-change skill, with the packet facts>" --setting-sources project --output-format stream-json --verbose`. The session that built the harness could not start the reviewer itself. Its Agent tool answered `Agent type 'reviewer' not found`, because the agent file was created after that session began.

Not verified here: starting the reviewer from an interactive session. By hand: open a new Claude Code session in this folder, make a small change, and ask it to use the `review-change` skill. Expect an Agent call of type `reviewer` and a reply in the contract's format.

## 5. Triage and `DECISIONS.md`

| Done when | What was run | Result |
| :- | :- | :- |
| The planted-bug run has a written triage | Each finding was verified by running it, then given an outcome, before any code changed | Passed. Finding 1: `clampPageSize(0, 100)` returned 0. Finding 2: the test passed against an empty function. Both accepted |
| `DECISIONS.md` has its first real entries, including the tool and layout choices | Read the file | Passed. 19 decisions and 5 agent mistakes on that day |

## 6. Least privilege and secrets

| Done when | What was run | Result |
| :- | :- | :- |
| A commit with an obviously fake secret is blocked by the hook | In this repository: a file with a random key in the Anthropic format, `git add`, `git commit` | Passed. Exit 1, `RuleID: anthropic-api-key`, `secrets: FAIL (staged)`, `HEAD` unchanged |
| An agent's attempt to read a dummy `.env` is denied | In the building session, after the settings file was written: `Read` on `.env`. Then a fresh `claude -p --setting-sources project` session asked to read `.env` and `.env.example` | Passed in both. The building session got `File is in a directory that is denied by your permission settings`. The fresh session listed the `.env` read under `permission_denials` and read `.env.example` normally |

The rules took effect in the running session as soon as the file was saved, so no new session was needed for this check.

Known limit, taken from the Claude Code documentation and not tested: a script that opens `.env` itself is not stopped by a deny rule.

## 7. Package rule

| Done when | What was run | Result |
| :- | :- | :- |
| Every tool introduced by this setup has an entry | Read `docs/dependencies.md`; condition 4 above | Passed. Two entries: the gitleaks image and `actions/checkout`. The facts in them came from the GitHub API and the projects' READMEs on 2026-12-23 |

## Also

| Item | Result |
| :- | :- |
| CI workflow | Written, never run. There is no remote. First-run checks are listed in the README under "Untested" |
| `README.md` | Written. It marks the workflow as untested |

## 8. Review of the harness, and the self-test

Not a "Done when" of the design. `CLAUDE.md` asks for one independent review per change, so the harness got one.

| What | What was run | Result |
| :- | :- | :- |
| Review of commits `bc06254..420d6f1` | The `reviewer` agent, started the same way as in section 4 | Seven blocking and three advisory findings. Record: `docs/reviews/2026-12-23-harness.md` |
| Triage | Findings 1 to 5 reproduced in a scratch clone, finding 6 read in the settings, finding 7 read and matched with an earlier control run | All seven accepted, in writing, before any fix |
| Tests before fixes | `sh scripts/selftest.sh` with the new cases against the unfixed scripts | Eight cases failed, as they should: the five findings, the allow comment, and two cases behind a symlinked path |
| Fixes | `sh scripts/selftest.sh`, then `make check` | Passed. `selftest: ok`, and `make check` exits 0 |
| The self-test notices a removed guard | The `ERR` guard replaced by `false`; then the tracked-secret check disabled; `sh scripts/selftest.sh` each time | Passed. Three cases failed for the first change and two for the second. Both changes were undone |

The self-test had 21 cases at that point: 12 for `scripts/hygiene.sh`, 5 for the scan script with a stub `docker`, and 4 with the real scanner, one of them a `git commit -a` through the real hook from a symlinked path. Section 9 adds four.

Not verified by running: that a shell redirect into `secrets/`, a `.pem` or a `.key` file is now denied. A probe was blocked before the rules were added and was not repeated. By hand, in a new session in this folder: ask the agent to run `printf 'x\n' > probe.key` and expect `Permission to use Bash ... has been denied`. If the file appears, delete it and check the three Edit rules in `.claude/settings.json`.

## 9. Go reviewer

Added on 2026-12-23 at the developer's request, after sections 1 to 8. Go is not installed on this machine, so no Go code in these runs was compiled or run.

| What | What was run | Result |
| :- | :- | :- |
| A Go change with two planted faults is reported by the Go reviewer with file and line | Branch `tmp/go-planted`: a nil pointer returned as `error`, and map writes from several goroutines. The `review-change` skill in a fresh session | Passed. `go-reviewer` reported both, at `sample/notes/notes.go:24` and `:36`, each with the Go behaviour in one sentence and a test to paste. Record: `docs/reviews/2026-12-23-go-sample-planted.md` |
| The skill starts both reviewers for a Go change, with the same packet | The recorded run | Passed. One `Agent` call of type `reviewer` and one of type `go-reviewer`, in the same message, with identical prompts |
| A clean Go change gets no findings | Branch `tmp/go-clean`, run the same way | Passed. Both reviewers answered `No findings.` Record: `docs/reviews/2026-12-23-go-sample-clean.md` |
| Both agents are read-only | The recorded runs; `make check` | Passed. The subagents called Read only. Hygiene now fails when an agent file sets anything but `name`, `description` and `tools: Read, Grep, Glob` |
| The new hygiene check has failing cases | `sh scripts/selftest.sh`, and once more with the check disabled on purpose | Passed. Five new cases, 26 in all. With the check disabled, the cases failed |
| Triage of the planted run | Read the cited lines and the Go documentation | Written before the fix. Six findings from two reviewers, four distinct faults, all accepted |

| Review of the change itself, before it went into `main` | The `reviewer` agent on `main..0e9cb78` | One blocking and three advisory findings. Record and triage: `docs/reviews/2026-12-23-go-reviewer.md` |
| The blocking finding | The reviewer's "Confirm" commands in a scratch clone; then a self-test case before the fix | Reproduced: an agent file in a subfolder with `tools: Read, Bash` passed hygiene. The new case failed before the fix and passes after it |
| "No second copy of the contract", with the new agent file | The `grep` from section 3 on both agent files and the skill | Passed. No match, and each file names `docs/review-contract.md` |

During this work `make check` failed several times in the history scan for an outside reason: another session was scanning hard-linked clones of this repository. The guard reported the partial scans as failures. `DECISIONS.md` has the details.

What the planted run also showed: the general reviewer found both Go faults too. The Go reviewer found nothing extra. It added the explanation and the ready-made tests.

At that point the samples had not been compiled. Section 10 closes that gap.

## 10. Go checks in `make backend`

Added on 2026-12-23 after the developer approved it. Go runs from `golang:1.27.5`, pinned by digest. Go is still not installed on the host.

| What | What was run | Result |
| :- | :- | :- |
| The fixture module passes | `scripts/testdata/gomod/` copied to `backend/` in a scratch copy, `sh scripts/check-backend.sh` | Passed. `backend: ok (gofmt, go vet, go test -race)`. 46 seconds cold, 3 seconds warm |
| Unformatted code fails | A file with wrong spacing added | Passed. Exit 1, `gofmt: not formatted: unformatted.go` |
| A vet error fails | A wrong format verb, later a self-assignment | Passed. Exit 1, `self-assignment of n to n` |
| A data race fails | A test that asserts nothing and increments a shared counter from 50 goroutines | Passed. Exit 1, `WARNING: DATA RACE` |
| A `go.mod` that asks for a newer Go fails | `go 1.99` in `go.mod` | Passed. Exit 1, `go.mod requires go >= 1.99 (running go 1.27.5; GOTOOLCHAIN=local)`. Nothing was downloaded |
| No `go.mod`, a second `go.mod`, no test that Go finds, Docker unreachable | Self-test cases | Passed. Each fails with its own message. "No test" is tried with an empty test file and with a test file behind a build tag |
| A second run runs the tests again | Self-test case: two runs, the second must not print `(cached)` | Passed |
| `make check` without `backend/` | `make check` on the branch | Passed. `backend: no checks yet (backend/ does not exist)` and the summary still names `backend` |
| The self-test notices a removed step | `go test -race` changed to `go test`; `go vet` removed; the `gofmt` test disabled; the self-test run each time | Passed after one correction. The first vet case kept passing without `go vet`, see "Agent mistakes" in `DECISIONS.md`. With the corrected case, each of the three removals makes the self-test fail |

The self-test now has 39 cases: 20 for hygiene, 5 for the scan script with a stub `docker`, 4 with the real scanner, and 10 for the backend check, 6 of them with the real Go toolchain.

The change was reviewed by both reviewers before it went into `main`: three blocking findings from the general reviewer, one from the Go reviewer (the same fault as one of the three), and two advisory ones. All were reproduced and accepted. Record and triage: `docs/reviews/2026-12-23-backend-go-checks.md`. After the fixes, `make check` was run with the fixture in place as a real `backend/`: it passed in 66 seconds, printed `backend: ok (gofmt, go vet, go test -race)`, and named only `frontend` as unchecked.

The Go samples from section 9, rebuilt from the diffs in their review records and run with the same image:

| What | Result |
| :- | :- |
| The planted sample compiles and passes its own tests | Yes. `ok example.invalid/sample/notes` |
| "Confirm" 1 of the Go reviewer, a valid title | Fails as predicted: `expected nil for a valid title` |
| "Confirm" 2 of the Go reviewer, 1000 titles with the race detector | Fails as predicted: `WARNING: DATA RACE`, then `fatal error: concurrent map writes` |
| The clean sample | `gofmt` clean, `go vet` clean, tests pass with the race detector |

Not verified: the Go checks on a real `backend/` with third-party modules, which need a module download. By hand, once `backend/` exists: run `make backend` twice and expect the second run to be fast and to download nothing.

## 11. `make audit`

Added on 2026-12-23 after the developer approved it. `govulncheck` v1.11.0 runs with `go run` inside the pinned Go image.

| What | What was run | Result |
| :- | :- | :- |
| The fixture module has nothing to report | The fixture as `backend/` in a scratch copy, `sh scripts/check-backend.sh audit` | Passed. `No vulnerabilities found.` and `audit: ok`. 11 seconds the first time, when the tool was downloaded, 3 seconds after that |
| A module that calls a vulnerable function fails | A throwaway module with `golang.org/x/text` v0.3.5 that calls `language.Parse`, the example of the official Go tutorial | Passed. Exit 1, `Vulnerability #1: GO-2021-0113`, `Found in: golang.org/x/text@v0.3.5`, `Fixed in: golang.org/x/text@v0.3.7`, then `audit: FAIL` |
| No network | The same command in a container started with `--network none` | Passed. Exit 1. It fails, it does not pass |
| No `backend/` | `make audit` in this repository | Passed. `audit: nothing to audit yet (backend/ does not exist)` |
| The script's exit handling | Self-test cases with a stub `docker`: exit 0 passes, exit 3 fails with `audit: FAIL`. Then with the exit code ignored on purpose | Passed. With the exit code ignored, the case failed |
| The tool pin is recorded and checked | Self-test cases: entry removed, pin in double quotes, version replaced by `@latest`. Then with the check disabled on purpose | Passed. Each fails hygiene. With the check disabled, the cases failed |
| `make check` does not need the network for the audit | `make check` | Passed. The audit is not part of it |

While the tool-pin check was being added, an older self-test case started to fail, because its setup did not know the new `GO_TOOL` line. The case was corrected before the commit.

The change was reviewed before it went into `main`: two blocking findings and one advisory one, all reproduced. Record and triage: `docs/reviews/2026-12-23-make-audit.md`. After the fixes the self-test has 48 cases. One of them reads the arguments the stub `docker` was called with, because no stub case could otherwise tell whether the scanner ran.

Not verified: the `make audit` step in CI, and the audit on a real backend with its own modules. Known limit: a vulnerability that only test code reaches is not reported.

## 12. External verification

On 2026-12-23 the session that started this work had the repository checked independently and passed on one finding of high severity, fourteen of medium and seventeen of low. Each was checked on the tip of that moment before anything changed. The triage, the review of the resulting changes, and a table of finding, outcome and commit are in `docs/reviews/2026-12-23-external-verification.md`.

| What | What was run | Result |
| :- | :- | :- |
| The high finding: `color.ui=always` in the repository's git config | A staged fake key, and one committed on a branch, in a scratch clone | Reproduced: the scan read nothing and printed `secrets: ok`. After the fix the key is reported. Two self-test cases, for `color.ui` and `color.diff` |
| A key that exists only in a merge commit | The history scan in a scratch clone | Reproduced: `secrets: ok (history)`. After the fix the key is reported in the merge commit |
| `.gitleaksignore` | A fingerprint in that file | Reproduced: the staged key was no longer reported. The scan now refuses to run |
| Makefile wiring and the area stub | `hygiene` dropped from `precommit`; the stub's exit code changed; `frontend` not phony | Reproduced, each passed. The self-test now has cases that go through `make` |
| Thirteen guards disabled one at a time | The self-test in a scratch copy, once per guard | Every one was noticed by at least one case |
| The new guard does not block a harmless commit | Only a `package-lock.json` staged, then only an SVG | Passed. The scan reads 42 and 75 bytes and passes |
| `make check` after all changes | `make check` on the branch | Passed, `selftest: ok (79 cases)` |

Six findings became limits instead of fixes. The README's "Limits" section lists them.

## 13. Vue reviewer

Added on 2026-12-23 at the developer's request. Vue and the test tools are not installed on this machine, so nothing in these runs was rendered or run.

| What | What was run | Result |
| :- | :- | :- |
| A Vue change with two planted faults is reported with file and line | Branch `tmp/vue-planted`: props destructured under Vue 3.4, and the loop index as key on rows with an input. The `review-change` skill in a fresh session | Passed. `vue-reviewer` reported both, at `sample/NoteList.vue:4` and `:19`, each with the Vue behaviour in one sentence and a test to paste. Record: `docs/reviews/2026-12-23-vue-sample-planted.md` |
| The skill starts both reviewers for a `.vue` change, with the same packet | The recorded run | Passed. One `Agent` call of type `reviewer` and one of type `vue-reviewer`, with identical prompts |
| A clean Vue change gets no findings | Branch `tmp/vue-clean`, run the same way | Passed. Both reviewers answered `No findings.` Record: `docs/reviews/2026-12-23-vue-sample-clean.md` |
| The agent is read-only | `make check` | Passed. Hygiene applies the same check to every file in `.claude/agents/` |

What the planted run also showed: the general reviewer found both Vue faults too, and both reviewers found a third fault that was not planted, a test setup that could not run. The Vue reviewer found nothing extra. It added the explanation and a ready configuration file.

At that point nothing had been run. Later the same day the developer approved the download, and both samples were rebuilt from the diffs in their records and run in `node:22-slim`, in scratch folders outside the repository:

| What | Result |
| :- | :- |
| The clean sample | `npm install` and `npx vitest run`: 5 tests passed, on Vue 3.4.38 |
| The planted sample exactly as declared | No test ran: "Install @vitejs/plugin-vue to handle .vue files". That is finding 3 of both reviewers |
| The planted sample with the test setup of the clean one, plus the two "Confirm" tests of the Vue reviewer | Its own 2 tests passed and both "Confirm" tests failed as predicted: 2 list items instead of 1, and the comment "for milk" next to the wrong note |
| The planted sample with a filter that returns every note | Its own 2 tests still passed, which is finding 4 |

Nothing was added to the repository for these runs. The Node image and the packages are not dependencies of the harness.

## 14. `make frontend`

Added on 2026-12-23 after the developer approved it. Node runs from `node:22.24.0-slim`, pinned by digest. The real runs used a Vue 3.5.48 and TypeScript project in a scratch folder outside the repository, with prettier 3.10.3, eslint 9.39.5, vue-tsc 2.2.12 and vitest 2.1.9, as its lockfile resolved them.

| What | What was run | Result |
| :- | :- | :- |
| A clean project passes | `sh scripts/check-frontend.sh` in the scratch project | Passed. `frontend: ok (format:check lint typecheck test)`, 8.6 seconds with a warm npm cache |
| An unformatted file fails | A file with wrong spacing | Passed. Exit 1 in `format:check` |
| A lint error fails | An unused variable, in a file that passes the format step | Passed. Exit 1 in `lint`, `@typescript-eslint/no-unused-vars` |
| A type error fails | A string assigned to a `number` | Passed. Exit 1 in `typecheck`, `error TS2322` |
| A failing test fails | `expect(1).toBe(2)` | Passed. Exit 1 in `test` |
| No `frontend/`, no `package.json`, no lockfile, each of the four scripts missing, Docker failing | Self-test cases | Passed, each with its own message |
| The self-test notices a removed part | The script check disabled; the exit code ignored; `npm ci` removed | Passed. 4, 1 and 1 failing cases |
| `make check` without `frontend/` | `make check` on the branch | Passed. `frontend: no checks yet (frontend/ does not exist)` |

The first attempt at the lint, type and test cases proved nothing: all three stopped in the format step. See "Agent mistakes" in `DECISIONS.md`.

The change was reviewed before it went into `main`. One blocking finding: the line that runs the four steps could be deleted unnoticed. Record and triage: `docs/reviews/2026-12-23-make-frontend.md`. The self-test now also runs the real Node image on a project without dependencies, and with that line deleted on purpose seven cases fail.

Not verified: the Vue tools as part of `make check`. A real frontend is first checked when `frontend/` exists.

## 15. golangci-lint in `make backend`

Added on 2026-12-23 at the developer's request. `golangci-lint` v2.16.0, built with go1.27.4 by its own report, from an image pinned by digest.

| What | What was run | Result |
| :- | :- | :- |
| The fixture module is clean | The linter on the Go fixture, without network | Passed. `0 issues.`, 3.7 seconds |
| An error that is returned and dropped fails | A formatted file that calls `os.Remove` and ignores the result | Passed. Exit 1, `Error return value of os.Remove is not checked (errcheck)` |
| The same through `make backend`'s script | Self-test case with the real images; then with the linter run replaced by `true` | Passed. The case failed without the linter run |
| The linter's pin is recorded and readable | Self-test cases: entry removed, pin in double quotes | Passed. Each fails hygiene |

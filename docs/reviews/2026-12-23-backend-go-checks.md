# Review: Go checks in `make backend`

Date: 2026-12-23. Review of the change that wires `make backend` to the Go toolchain, commits `52a52c0..b6ba014` on the branch `go-backend`, before it went into `main`.

This is the first review started from the working session itself, with the Agent tool, as the `review-change` skill describes. The diff touches Go files, so both reviewers were started in the same message with the same packet. This session cannot list the tool calls of its subagents. That the reviewers are read-only rests on their tool lists, which hygiene checks. The harness named `advisor` among the tools the `reviewer` used. It is not in the agent's tool list, and this session does not know what it does.

The diff is not repeated here. `git diff 52a52c0..b6ba014` shows it.

## Packet

```
Request: The developer answered "Evet, bağla" ("yes, wire it") to the question whether to wire the `make backend` target to Go tools in Docker. They had been told that this needs the official `golang` image to be downloaded and that it means choosing Go as the backend language. The developer is new to Go. The repository's own rules apply: CLAUDE.md, DECISIONS.md and docs/review-contract.md.
Summary: `make backend` now runs scripts/check-backend.sh: gofmt, go vet and go test -race on backend/, from golang:1.27.5 pinned by digest. It says so when backend/ does not exist, and fails when backend/ has no go.mod or no test file. scripts/hygiene.sh now reads an IMAGE pin from every script that starts a container. scripts/testdata/gomod/ is a small Go module that scripts/selftest.sh copies to backend/ for eight new cases. CLAUDE.md, README.md, DECISIONS.md, docs/dependencies.md, docs/acceptance.md, one review record and the go-reviewer prompt are updated.
Diff: .review/change.diff (main..go-backend)
Changed files: .claude/agents/go-reviewer.md, CLAUDE.md, DECISIONS.md, Makefile, README.md, docs/acceptance.md, docs/dependencies.md, docs/reviews/2026-12-23-go-sample-planted.md, scripts/check-backend.sh, scripts/hygiene.sh, scripts/selftest.sh, scripts/testdata/gomod/go.mod, scripts/testdata/gomod/notes.go, scripts/testdata/gomod/notes_test.go
Decisions to validate: (1) the `docker run` call in scripts/check-backend.sh: source mounted read-only, network left on, two named volumes for the caches; (2) failing when backend/ has no `_test.go` file; (3) the way scripts/hygiene.sh now finds the scripts that pin an image; (4) the Go module in scripts/testdata/gomod/: is it correct, and are its tests real; (5) leaving out a linter beyond go vet, and govulncheck.
Check results: `make check` passed on the branch: hygiene ok, self-test ok (36 cases, 4 of them with the real Go toolchain), secret scan ok for staged changes and history, `backend: no checks yet (backend/ does not exist)`, no checks yet for frontend. The fixture was run as backend/ in a scratch copy: gofmt clean, go vet clean, go test -race ok. With `go test -race` changed to `go test`, with `go vet` removed, and with the gofmt test disabled, the self-test failed each time.
```

## Reply of `reviewer`, unchanged

````
Verdict: partly
`make backend` runs gofmt, go vet and `go test -race` from the pinned image as asked, and the image has its dependency entry. But `make check` will fail as soon as a real `backend/` exists, because the new self-test cases assume there is none.

Findings:
1. [blocking] scripts/selftest.sh:194 - a real, correct `backend/` exists in the working tree (the next step this change prepares for) -> `fresh()` (lines 17-26) copies it into the temporary repository, so the backend cases no longer start from an empty state. The case at line 195 expects "backend/ does not exist" and fails. At line 198 `mkdir backend` errors, the script goes on (no `set -e`), the real `go.mod` is found, and `must_fail 'no go.mod'` fails. `backend_fixture` (lines 188-192) copies the fixture over the real code and replaces its `go.mod`, so the later cases test a mixture. `make selftest`, and with it `make check` and CI, fails on correct backend code. The recorded runs miss this: `make check` ran without `backend/`, and the fixture-as-`backend/` run used `scripts/check-backend.sh` alone. Fix: remove `backend/` from the temporary copy before every backend case, including the first two. Confirm: in a scratch clone with the hook installed, `cp -R scripts/testdata/gomod backend && make selftest`; it should pass, and it fails on "backend/ does not exist" and "no go.mod".
2. [blocking] scripts/check-backend.sh:24 - `backend/` whose only `_test.go` file holds just `package notes`, or whose only `_test.go` file is in a place `./...` skips (`testdata/`, or a nested folder with its own `go.mod`) -> the `find` guard is satisfied, `go test` runs no test and exits 0, and the script prints `backend: ok (gofmt, go vet, go test -race)`. That is the case the guard exists to stop, and CLAUDE.md:11 says the check fails when there is "no test". In the nested-module case that module's code is not vetted or tested either. Fix: decide from what Go itself finds, for example require at least one test from `go test -list . ./...` inside the container, and refuse or iterate over nested `go.mod` files. Add a self-test case. Confirm: in a scratch clone, `cp -R scripts/testdata/gomod backend && echo 'package notes' > backend/notes_test.go && sh scripts/check-backend.sh`; it exits 0 with `backend: ok`.
3. [blocking] scripts/hygiene.sh:73 - no script in `scripts/` matches `docker run` -> the new failure "no script with a pinned image was found" is the only thing that stops a pass with no image checked, and no self-test case reaches it. The two 'no image pin' cases stop at line 70. If line 73 breaks, nothing notices. Fix: add a case that makes both scripts stop matching and expects that message. Confirm: delete line 73 and run `make selftest`; it still passes.
4. [advisory] scripts/hygiene.sh:68 - a script starts its container with `docker container run`, or lies in a subfolder of `scripts/` -> the script is not selected, so its unrecorded pin passes silently as long as another script matches. For `scripts/secret-scan.sh` this is weaker than before, when its pin was always read. No current script triggers it. Fix: also select scripts that have an `IMAGE=` line, and search subfolders.

Not checked:
- Nothing was run: I can only read files. The check results in the packet, the timings and the outcomes predicted above come from the packet or from reading the code.
- Whether the digest belongs to `golang:1.27.5`, whether the image sets `GOTOOLCHAIN=local` and ships a C compiler, and the licence and release facts in docs/dependencies.md: no network or Docker access.
- Module downloads into `harness-go-mod` with third-party dependencies: the fixture has none.
- Behaviour in CI, including whether a cold image pull and build fit the 10-minute limit in .github/workflows/check.yml: the workflow has never run.
- gofmt, go vet and the tests on `scripts/testdata/gomod/` where it lies: `make backend` covers `backend/` only. By reading, the fixture is correct, and its tests fail if `Validate` or `CountWords` does nothing.
````

## Reply of `go-reviewer`, unchanged

````
Verdict: does what was asked
`make backend` runs `gofmt -l`, `go vet ./...` and `go test -race ./...` from the pinned image, and a failure in any of them reaches the exit code. The guard against "nothing was tested" has a gap (finding 1).

Findings:
1. [blocking] scripts/check-backend.sh:24 - `backend/` has Go code and its only `_test.go` file starts with `//go:build integration` (or lies in a `testdata/` folder or a nested module, or holds no `Test...` function) -> `find` sees the file, so the guard passes. `go test -race ./...` runs no test and exits 0, and the script prints `backend: ok (gofmt, go vet, go test -race)`. This is the empty pass the guard is there to stop. Go behaviour: `go test ./...` silently leaves out files whose build tag is not set, `testdata` folders and nested modules, and a package without tests counts as a success. Fix: ask Go instead of `find`: inside the container, fail when `go test -race -list '^Test' ./...` prints no line starting with `Test`. Keep its exit code, so that a compile error still fails. Add the build-tag case to `scripts/selftest.sh`. Confirm: paste this at the repository root. It works in a temporary copy. Today it prints `[no test files]`, then `backend: ok`, then `exit 0`; after the fix it must end with `exit 1`.
```sh
(
  d=$(mktemp -d) && cp -R scripts "$d/" && cd "$d" && git init -q . &&
  mkdir backend && cp scripts/testdata/gomod/* backend/ &&
  { printf '//go:build integration\n\n'; cat scripts/testdata/gomod/notes_test.go; } >backend/notes_test.go &&
  sh scripts/check-backend.sh
  echo "exit $?"
)
```
2. [advisory] scripts/check-backend.sh:42 - a test with a data race that happens to pass once, followed by another `make backend` with unchanged code -> the second run does not execute the test. It prints the stored `ok ... (cached)`, so the race gets no second chance to show up. The same holds for a test whose result depends on a network service. Go behaviour: `go test ./...` stores passing results in the build cache and replays them while the code, and the files and environment variables the test read, are unchanged; the `harness-go-build` volume keeps that cache between runs. Fix: `go test -race -count=1 ./...`. Compiled packages still come from the cache. Confirm: paste this at the repository root. Today the second run shows `(cached)`; after the fix neither run does.
```sh
(
  d=$(mktemp -d) && cp -R scripts "$d/" && cd "$d" && git init -q . &&
  mkdir backend && cp scripts/testdata/gomod/* backend/ &&
  sh scripts/check-backend.sh && sh scripts/check-backend.sh
)
```

Decisions, as far as they concern Go:
- (1) `docker run` call: the read-only source works with `go vet` and `go test`, which write to the caches and a temporary folder. The two volumes are mounted at Go's default cache paths for root in this image. The network is needed to download modules. The kept build cache causes finding 2.
- (2) Failing without a test file: right aim, but the file-name search does not achieve it (finding 1).
- (3) Finding the pinned images: shell, not Go. See "Not checked".
- (4) Go fixture: correct. Its tests are real: a `Validate` that always returns nil fails `TestValidateRejectsBlankTitle`, and a `CountWords` that returns nil fails `TestCountWords`. The self-assignment case does depend on `go vet`, because that check is not in the subset `go test` runs by itself.
- (5) No further linter and no `govulncheck`: no failure in this change follows from it. Both gaps are written down in `DECISIONS.md` and `README.md`.

Not checked:
- Any run: I can only read files. The results above come from reading the code and from known Go behaviour. The passing checks are taken from the packet.
- Whether the image digest is genuine and also covers the CI machine's processor type: that needs a registry lookup.
- Third-party modules (`go.sum`, private modules, cgo packages): the fixture has no dependencies.
- The shell logic in `scripts/hygiene.sh` (decision 3) and the documentation, beyond their Go statements: left to the other reviewer.
````

## Triage

Written before any code was changed. Every blocking finding was reproduced by running the reviewer's own "Confirm" part.

### Finding 1 of `reviewer`: the self-test breaks once a real `backend/` exists
- Verified: in a scratch clone, `cp -R scripts/testdata/gomod backend && make selftest` exited 2 with the two failures the reviewer predicted.
- Outcome: accept, different fix
- Fix or reason: leave `backend/` and `frontend/` out of the temporary copy altogether. The copy exists to test the check scripts, so it does not need product code, and it stays small when the product grows. Removing `backend/` before each backend case would fix this finding only.

### Finding 2 of `reviewer` and finding 1 of `go-reviewer`: a test file is not a test
- Verified: with `backend/notes_test.go` holding only `package notes`, the script printed `[no tests to run]`, then `backend: ok`, and exited 0. With the test file behind `//go:build integration`, it printed `[no test files]`, then `backend: ok`, and exited 0.
- Outcome: accept
- Fix or reason: ask Go which tests it finds, inside the container, and fail when it lists none. Refuse a second `go.mod` below `backend/`, outside `testdata/`, because `./...` does not enter a nested module. Self-test cases for the empty test file, the build tag and the nested module.

### Finding 3 of `reviewer`: one new failure in hygiene has no case
- Verified: with that line deleted in a scratch clone, `make selftest` still printed `selftest: ok`.
- Outcome: accept
- Fix or reason: a case in which no script starts a container, expecting that message.

### Advisory findings
- `go-reviewer` 2 (cached test results): acted on. Verified with its "Confirm" part: the run printed `(cached)`. The script now passes `-count=1`, so tests run every time. A data race that shows up only sometimes gets a new chance on every run.
- `reviewer` 4 (scripts are selected by the text `docker run`): acted on. Scripts are now selected when they have an `IMAGE=` line or start a container in either spelling, in subfolders too.

### Not checked by the reviewers
- The digest: read from the registry by this session. It is an image index that covers linux/amd64 and linux/arm64. `go version`, the C compiler and `GOTOOLCHAIN=local` were read from the pulled image.
- Third-party modules and CI: still open. `docs/acceptance.md` and the README say so.
- Go tools on the fixture where it lies: the self-test runs them on a copy of it as `backend/`.

### What this run says about the Go reviewer
- This time it found something the other reviewer did not: test results replayed from the cache. Both found the empty-test gap. Only the general reviewer found the two faults in the shell scripts.

## After the triage

- Tests first: the self-test got cases for an empty test file, a test file behind a build tag, a nested module, a second run that must not print `(cached)`, and no script that starts a container. Run against the unfixed scripts, the first four failed. The last passed at once, because that finding was a missing case and not a fault.
- After the fixes all cases pass. With the test listing disabled, with `-count=1` removed and with the nested-module check disabled, the self-test failed each time.
- Finding 1 was confirmed the reviewer's way after the fix: with the fixture in place as a real `backend/`, `make check` passed, ran the Go checks on it, and named only `frontend` as unchecked.
- While this record was being committed, the history scan failed once more with "Permission denied", for the outside reason described in `DECISIONS.md`. This time the commit did not happen until the check passed.

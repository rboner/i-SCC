# Review: `make audit`

Date: 2026-12-23. Review of the change that adds `make audit`, commits `7d84279..e383169` on the branch `go-audit`, before it went into `main`. Started from the working session with the Agent tool, as the `review-change` skill describes. The diff touches no Go file, so only the `reviewer` ran.

The diff is not repeated here. `git diff 7d84279..e383169` shows it.

## Packet

```
Request: The developer answered "Evet, ekle" ("yes, add it") to the question whether to add a govulncheck audit for Go modules. The design in docs/superpowers/specs/2026-12-23-agent-harness-design.md says that language-specific audit commands are added when the backend language is chosen, and the backend language is now Go. The repository's own rules apply: CLAUDE.md, DECISIONS.md and docs/review-contract.md.
Summary: Adds `make audit`, which runs `scripts/check-backend.sh audit`: govulncheck v1.11.0 with `go run` inside the pinned Go image, on backend/. It is not part of `make check`. scripts/hygiene.sh now also reads a `GO_TOOL='...'` pin and requires a version in it. scripts/selftest.sh has seven new cases. The CI workflow gets a second step, `make audit`. docs/dependencies.md has the entry for govulncheck. CLAUDE.md, README.md, DECISIONS.md and docs/acceptance.md are updated.
Diff: .review/change.diff (main..go-audit)
Changed files: .github/workflows/check.yml, CLAUDE.md, DECISIONS.md, Makefile, README.md, docs/acceptance.md, docs/dependencies.md, scripts/check-backend.sh, scripts/hygiene.sh, scripts/selftest.sh
Decisions to validate: (1) keeping `make audit` out of `make check` and running it as a second CI step; (2) passing the tool to the container as `go run $GO_TOOL ./...` inside a double-quoted shell string; (3) pinning the tool by version and relying on the Go checksum database, not by a digest; (4) the new GO_TOOL handling in scripts/hygiene.sh; (5) the refactoring of scripts/check-backend.sh into two modes that share the preconditions.
Check results: `make check` passed on the branch: hygiene ok, self-test ok (46 cases), secret scan ok for staged changes and history, `backend: no checks yet (backend/ does not exist)`, no checks yet for frontend. `make audit` in the repository prints `audit: nothing to audit yet (backend/ does not exist)`. In scratch copies: on the Go fixture as backend/ the audit printed `No vulnerabilities found.` and exited 0; on a throwaway module that calls `language.Parse` from golang.org/x/text v0.3.5 it reported GO-2021-0113 and exited 1; with `--network none` it exited 1. With the audit's exit code ignored on purpose, and with the tool-pin check disabled on purpose, the self-test failed.
```

## Reply of `reviewer`, unchanged

````
Verdict: does what was asked
`make audit` runs the pinned govulncheck on `backend/` through `scripts/check-backend.sh audit`, turns a non-zero exit into a failure, and is wired into CI as a second step. Two guards around it are weaker than the change claims.

Findings:
1. [blocking] scripts/selftest.sh:234 - The audit command at scripts/check-backend.sh:66 is lost or broken, for example replaced by `in_go "true" || rc=$?` -> every self-test case still passes, because the stub `docker` (scripts/selftest.sh:172) ignores its arguments and only returns `STUB_OUT` and `STUB_RC`. Hygiene also passes, because the `GO_TOOL=` line is still there. `make audit` then prints `audit: ok` without scanning anything. The cases prove the exit-code handling, not that govulncheck runs (contract item 4, and the CLAUDE.md hazard about a tool that exits 0 without checking). The scratch-copy runs were manual and do not guard against this. Fix: let the stub record its arguments, and assert that the audit call contains `go run`, the pinned govulncheck path and `./...`. This needs no network. Confirm: in a scratch copy, make that replacement on line 66 and run `sh scripts/selftest.sh`; it should print `selftest: ok`.
2. [blocking] scripts/hygiene.sh:75 - `GO_TOOL='golang.org/x/vuln/cmd/govulncheck@v1'` (or `@v1.11`), with the same string in docs/dependencies.md -> the pattern `*@v[0-9]*` accepts it and hygiene passes. Go treats `@v1` as a version prefix and resolves it to the newest matching release, so the tool floats much like the rejected `@latest`. The error text asks for `@v1.2.3`, and DECISIONS.md says the pin has to name a version. Fix: require a full `vX.Y.Z` with an optional suffix, anchored at the end, and add a self-test case that changes both files. Confirm: in a scratch copy with the hook installed, change `govulncheck@v1.11.0` to `govulncheck@v1` in both scripts/check-backend.sh and docs/dependencies.md, then run `sh scripts/hygiene.sh`; it should print `hygiene: ok`. Changing only one file triggers the "has no entry" failure instead.
3. [advisory] scripts/check-backend.sh:66 - A module that only `_test.go` files import, with a known vulnerability that the tests reach -> govulncheck leaves test files out unless it gets `-test`, so the audit prints `audit: ok`. docs/dependencies.md:17 tells the reader to run the audit after adding any Go module, and the limits in README.md and DECISIONS.md do not mention this. Fix: pass `-test`, or write the limit down. Confirm: move the `language.Parse` call of the throwaway module into a `_test.go` file and run the audit.

Decisions:
- (1) Holds. The reason for keeping it out of `make check` is written down, and CI runs it after `make check`.
- (2) Holds. `GO_TOOL` is a constant without shell metacharacters, so expanding it on the host is safe. `go run` changes the tool's exit code to 1, but the script only tests for non-zero.
- (3) Holds for a full version, and the weaker guarantee compared with a digest is written down. Finding 2 is the gap in enforcing it.
- (4) A missing entry, double quotes and `@latest` are caught. A partial version is not (finding 2).
- (5) Holds. Both modes share the preconditions, and the commands of the default mode are unchanged.

Not checked:
- The check results, the scratch-copy audits and the self-test runs: I can only read files. The confirm steps above come from tracing the code and from knowledge of Go's documented behaviour; I did not run them.
- The version, release date, licence and origin of govulncheck in docs/dependencies.md: they need network access.
- Whether govulncheck exits 0 when `./...` matches no package, for example when `backend/` holds only a `go.mod`: the tool's source is not in the repository.
- The `make audit` step in CI, including the ten-minute limit: the workflow has never run.
````

## Triage

Written before any code was changed.

### Finding 1: nothing checks that the audit command runs the scanner
- Verified: in a scratch copy the command was replaced by `in_go "true"`. With the stub `docker` and with the real one, `sh scripts/check-backend.sh audit` printed `audit: ok`. The stub is three lines and ignores its arguments, so no self-test case can notice.
- Outcome: accept
- Fix or reason: the stub records the arguments it was called with, and a case expects the audit call to hold `go run`, the pinned tool and `./...`.

### Finding 2: a version prefix passes as a pin
- Verified: with `govulncheck@v1` in both `scripts/check-backend.sh` and `docs/dependencies.md`, hygiene had no complaint.
- Outcome: accept
- Fix or reason: require a full `vX.Y.Z` at the end of the pin, and add the case with both files changed.

### Advisory findings
- 3 (test files are left out): acted on by writing the limit down, not by passing `-test`. Verified the finding: with the vulnerable call moved into a `_test.go` file, the audit printed `No vulnerabilities found`. Then tried the suggested flag: with `-test` the tool listed the test packages as roots, still named only the sample's own module as scanned, and again found nothing. A flag whose failing case I cannot produce is not added. README and `DECISIONS.md` now say that the audit covers what non-test code can reach.

### Not checked by the reviewer
- The facts in `docs/dependencies.md` came from the Go module proxy and the GitHub API on 2026-12-23.
- A `backend/` with only a `go.mod`: not tried. The Go checks fail there first, because Go finds no test.
- CI: still untested.

## After the triage

- Tests first: the self-test stub now records the arguments it was called with. A case expects the audit call to hold `go run`, the pinned tool and `./...`, and a case with `@v1` in both files expects hygiene to fail. The second failed against the unfixed check. The first passed at once, because that finding was a missing case.
- After the fix all cases pass. With the audit command replaced by `true` on purpose, the new case fails.

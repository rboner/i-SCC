# Review: `make frontend`

Date: 2026-12-23. Review of the change that wires `make frontend`, commit `3414348` on the branch `vue-frontend` (`git diff ab4ab6a..3414348`), before it went into `main`. Started from the working session with the Agent tool. The diff has no `.vue` or Go file, so only the `reviewer` ran.

## Packet

```
Request: The developer answered "Evet, bağla" ("yes, wire it") to the question whether to wire the `make frontend` target to Vue tools in Docker. Until now that target was a stub that failed once frontend/ existed. The design asks for format, lint, type check and tests per area. The repository's own rules apply: CLAUDE.md, DECISIONS.md and docs/review-contract.md.
Summary: `make frontend` now runs scripts/check-frontend.sh: inside node:22.24.0-slim, pinned by digest, it copies frontend/ (without node_modules), runs `npm ci` and then the npm scripts format:check, lint, typecheck and test. It says so when frontend/ does not exist, and fails when package.json, package-lock.json or one of the four scripts is missing. scripts/selftest.sh has cases for those conditions with a stub docker, and no case with real tools. docs/dependencies.md has the entry for the Node image. Makefile, CLAUDE.md, README.md, DECISIONS.md and docs/acceptance.md are updated.
Diff: .review/change.diff (main..vue-frontend)
Changed files: CLAUDE.md, DECISIONS.md, Makefile, README.md, docs/acceptance.md, docs/dependencies.md, scripts/check-frontend.sh, scripts/selftest.sh
Decisions to validate: (1) the harness fixes four npm script names and the Node image, and leaves the choice of tools to frontend/package.json; (2) copying the read-only source inside the container before `npm ci`, and leaving node_modules out; (3) the shell quoting that passes the step names into the container command in scripts/check-frontend.sh; (4) no Vue fixture in the repository and no real-tool case in the self-test, with the real runs recorded in docs/acceptance.md only; (5) Node 22 instead of the newest long-term line.
Check results: `make check` passed on the branch: hygiene ok, `selftest: ok (90 cases)`, secret scan ok for staged changes and history, `frontend: no checks yet (frontend/ does not exist)`. On a real Vue 3.5.48 and TypeScript project in a scratch folder, `sh scripts/check-frontend.sh` passed in 8.6 seconds, and failed in the right step for an unformatted file, an unused variable, a type error and a failing test. With the script check disabled, with the exit code ignored and with `npm ci` removed, the self-test failed (4, 1 and 1 cases).
```

## Reply of `reviewer`, unchanged

````
Verdict: does what was asked
`make frontend` calls `scripts/check-frontend.sh`, which runs `npm ci` and then the format, lint, type check and test scripts in a digest-pinned Node image. It fails on a missing manifest, lockfile or script. The part that runs the four steps has no test that would notice its removal (finding 1).

Findings:
1. [blocking] scripts/selftest.sh:367 - `npm run --silent "$step" || exit 1` is deleted from scripts/check-frontend.sh:50, or only its `|| exit 1` is dropped -> the self-test still passes. The word `npm run` is also in the `echo "frontend: npm run $step"` line, so the grep on the stub's arguments matches without the real command. With the line deleted, `make frontend` runs no format, lint, type check or test and prints `frontend: ok`. With only `|| exit 1` dropped, a failure in any step but the last is ignored. Fix: add cases that run the real container on a fixture with no dependencies: a `package.json` whose four scripts are `node -e ""`, plus a matching minimal lockfile. Expect a pass, then set each script in turn to exit 1 and expect a failure that names that step. At the least, grep for `npm run --silent "$step" || exit 1`. Confirm: delete line 50 of `scripts/check-frontend.sh`, run `sh scripts/selftest.sh`, see it end in `selftest: ok`, then restore the line.
2. [advisory] scripts/check-frontend.sh:46 - `frontend/package.json` has a fixing lint script such as `"lint": "eslint . --fix"`, and a source file has an auto-fixable lint error -> ESLint repairs the throwaway copy in `/work` and exits 0, so the check prints `frontend: ok` while the file in the repository still has the error. The documented limit covers a script that only prints a line, not one that fixes the copy. Fix: fail when a step changed a source file in `/work`, or state in `CLAUDE.md` that the four scripts must not write fixes. Confirm: in the scratch project set `lint` to `eslint . --fix`, add a formatted file that breaks an auto-fixable rule set to error (for example `prefer-const`), and run `sh scripts/check-frontend.sh`.

Decisions:
- (1) Four fixed script names, tools left to `frontend/package.json`: sound. The lockfile pins the tools and a missing or empty script fails. The cost is that the harness trusts what the scripts do, see finding 2.
- (2) Copy inside the container, `node_modules` left out: sound for `npm ci`, and the host folder stays unchanged. `--exclude=./node_modules` covers only the top-level folder. The pipeline returns the status of the second `tar` only, so a read error in the first one would not stop the check by itself. The copy is also what makes finding 2 possible.
- (3) Quoting: correct. The single-quoted text closes around `"$STEPS"`, the host shell inserts the constant, and the container shell splits it into four words. `$step` stays literal until the container runs it. `STEPS` is a constant without shell metacharacters, so nothing can be injected.
- (4) No Vue fixture: reasonable. No case in a real container: not justified by the reason given. A fixture without dependencies has a lockfile of a few lines, and its `npm ci` has no package to download, so once the image is present it needs neither thousands of lines nor the network. It would test the loop and the exit codes, not the Vue tools. See finding 1.
- (5) Node 22: works for the recorded run and is written down as an open decision. Node 22 is scheduled to reach end of life in April 2027, about four months from now. The `DECISIONS.md` entry does not say so, and the developer needs it to decide.

Not checked:
- `make check`, the self-test, the scratch-project runs and the confirm steps above: I cannot run commands. The results in the packet are the author's.
- The Node image digest, its update date and licence in `docs/dependencies.md`: they need the network. I confirmed only that the script and the entry have the same pin.
- What the four steps do on a real `frontend/`: the folder does not exist and the scratch project was not in the packet.
- Behaviour in CI on Linux: the workflow has never run.
- Whether an unreadable source file on the host makes the first `tar` fail under Docker Desktop: it depends on its file sharing.
- The Node 22 end-of-life date and npm's handling of a lockfile without dependencies: from my own knowledge, not looked up.
````

## Triage

Written before any code was changed.

### Finding 1: nothing notices when the four steps no longer run
- Verified: by reading. The stub case greps the arguments for `npm run`, and the `echo` line of the script holds the same words. Also checked what the suggested fix depends on: in the pinned image, with `--network none`, `npm ci` on a project without dependencies exited 0.
- Outcome: accept
- Fix or reason: cases in the real container on a project with four scripts and no dependencies: all pass, then each script in turn exits 1 and the check has to stop in that step.

### Advisory findings
- 2 (a script that writes fixes repairs the copy and passes): acted on as a limit in the README. Detecting changed files in the copy is more than this needs now.
- From decision 5: Node 22 ends on 2027-04-30 by the Node release schedule, read on 2026-12-23. `DECISIONS.md` now says so.

## After the triage

- The script itself needed no change. Nine cases were added that run the real Node image: all four steps pass, then each step in turn fails and has to be the last one that started.
- With the step line deleted on purpose seven cases fail, and with only its `|| exit 1` dropped six fail.

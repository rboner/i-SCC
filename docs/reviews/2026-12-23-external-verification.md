# Triage: external verification of the harness

Date: 2026-12-23. The session that started this work ran an independent check of the repository and passed its findings on for triage. By its account: four reviewers worked on their own clones of `main` at `6a564ab` and `52a52c0`, and a fifth tried to refute every finding of medium severity or above. Its summary of what held: `make check` passes on a clean copy and fails for every kind of check that was broken, the hook blocks a fake secret, `CLAUDE.md` is under 60 lines, the reviewers point to one contract, and no self-test case is hollow.

The findings below are claims from another session. Each was checked against the tip at the time of triage, `d1f37ba`, in a scratch clone made with `--no-hardlinks`, before anything was changed. The same message explained the "Permission denied" failures of the history scan: its reviewers had cloned the repository with hard links.

This file is not a reply of the `reviewer` agent, so it has no packet. The findings are quoted as received.

## Findings as received

```
1. [high, confirmed] With color.ui=always or color.diff=always in the repository's own git config, the secret scan sees nothing and reports ok. Git then colours the diff even when piped and the scanner cannot parse it. A commit with a key passes the hook with 'secrets: ok (staged)', and the history scan also says ok ('0 commits scanned' in a repository with 17 commits). The same setting in the global config did not cause it, because the container does not see that file.

2. [medium, confirmed] make check does not fail on an unlisted image pinned in scripts/. Adding scripts/other.sh with IMAGE='docker.io/example/unlisted:v1' and a docker run, without a line in docs/dependencies.md, passes. So does a 'container: example/unlisted:v1' line in the CI workflow. CLAUDE.md, docs/dependencies.md and DECISIONS.md say such a pin fails the check.

3. [medium, confirmed, reported by two reviewers] The history scan does not see a secret that exists only in a merge commit. A key added while concluding a merge with the hook skipped or absent, and deleted in the next commit, stays in history and make check reports 'secrets: ok (history)'. 'Every commit on every ref' is therefore not true. Your own earlier triage left this question open.

4. [medium, imprecise] Commit 6a564ab (the self-test plus fixes to hygiene.sh, secret-scan.sh, Makefile and settings.json) has no independent review of its own. The verifier's correction: this followed the documented flow of review, triage, fix, make check, so it is not a breach. What remains is a gap in the rule: a fix, including a new 161-line script, counts as covered by the review that preceded it.

5. [medium, confirmed] The self-test covers fewer guards than the documents say. README says it breaks each guard and the header of scripts/secret-scan.sh says every failing path is tested. The most important untested guard is the area stub.

6. [medium, confirmed] Files that git treats as binary are skipped without a warning: a '-diff' attribute in .gitattributes (for example '*.lock -diff'), or UTF-16 text. A key in such a file passes the hook, the history scan and make check.

7. [medium, confirmed] A .gitleaksignore file silences the scan, outside the one documented exception path (.gitleaks.toml). It is the same kind of hole as the inline allow comment that you closed on purpose.

8. [medium, confirmed] The scanner's default path allowlist skips lockfiles, SVGs and node_modules, and the README does not say so. A registry URL with a token in a lockfile is a realistic leak in a Vue project.

9. [medium, confirmed] .env.example with real values passes in any folder except the root. .gitignore allows that name at any depth, hygiene checks only the root file, and the scanner does not recognise a plain password.

10. [medium, confirmed] Most Makefile wiring can be removed without make check noticing. Changing 'precommit: hygiene secrets-staged' to 'precommit: secrets-staged', then force-adding a dummy .env, still prints 'check: PASSED'. The same happens when precommit or secrets-history is dropped from check, or when '-' is put before the hygiene or secrets-history recipe. README says a guard cannot stop working unnoticed.

11. [medium, confirmed] The history scan can stop scanning history and the self-test still passes. Changing history mode from 'scan' to 'scan --pre-commit --staged' or to 'scan --log-opts=HEAD', with a fake key committed on another branch, gives 'secrets: ok (history)' and exit 0.

12. [medium, confirmed] The area stub, the guard against unchecked product code, has no test. With its 'exit 1' changed to 'exit 0', or $(AREAS) dropped from .PHONY, from the check prerequisites or from the AREAS list, backend/main.go without checks passes. With .PHONY changed, make treats the existing backend/ folder as an up-to-date target. (Tested before your Go checks were added: re-check on the current tip.)

13. [medium, confirmed] Four of the tracked-secret patterns have no self-test case: 'secrets/', '*.key', the '.env.*' suffix, and the match on nested folders. Each can be removed with make check still at 0.

14. [medium, confirmed] The external-index guard and the usage error in secret-scan.sh are untested. If the 'index is outside the repository' branch loses its exit 1, a fake key staged through an outside GIT_INDEX_FILE ends with 'secrets: ok (staged)'. If the usage branch exits 0, a mistyped mode such as 'stagd' scans nothing and returns success.

15. [medium, confirmed] Removing --redact goes unnoticed and prints found keys in clear, while the failure message still says the values are redacted.

Low severity, not verified (titles only; triage them in bulk):
a. acceptance.md says the self-test repeats the negative cases on every make check, but several have no case
b. acceptance.md quotes a message the script no longer prints for a repository without commits
c. Self-test case counts in the records disagree with each other and with the script
d. An untracked file with a key fails make check as a broken self-test
e. Eight CLAUDE.md lines have no enforcement, and 'by review' is weak backing
f. The reviewer must check decisions, but the reply format has no place for them
g. CLAUDE.md says every rule has its reason in DECISIONS.md, and some do not
h. Several statements in the records do not match the repository
i. The same rules are written in several places and can drift
j. jq is a new hard requirement with no recorded reason
k. README says the next make check catches a staged-only change, but a local make check does not
l. git cherry-pick and a clean git merge create commits without running the hook, and this is not documented
m. hygiene.sh misses tracked key files with a double quote or backslash in the name, and prints ok outside a git repository
n. The self-test fails for reasons unrelated to the guards, with misleading messages
o. make check accepts a self-test that ran no cases or whose failures are ignored
p. Several smaller hygiene branches have no failing case, although CLAUDE.md asks for one for every new check
q. Deny rules other than Read(.env), and the reviewer's read-only tool list, can be removed unnoticed
```

The letters a to q were added here for reference. The sender also asked that nothing new be downloaded or installed for this, and gave its own view: close the high finding, make the documents say only what is enforced, add tests only for the guards that matter most, and record the rest as known limits in one short list.

## Triage

Written before any code was changed. "Limit" below means: the claim is true, nothing is built against it, and the README's "Limits" section names it.

### Finding 1: forced colours blind the scan
- Verified: with `git config color.ui always` in the clone and a fake key staged, the scan printed `scanned ~0 bytes` and `secrets: ok (staged)`. With the key committed on a branch, the history scan printed `0 commits scanned` and `secrets: ok (history)`. `color.diff always` alone did the same. With colours back to default both scans failed on the key.
- Outcome: accept
- Fix or reason: the scan passes git two settings that switch colours off inside the container, which the repository's own config cannot override. Tried in a copy of the script: the key is found again. A second guard for the whole class: the scan fails when lines are staged, or commits exist, and the scanner reports that it read nothing. Cases for both.

### Finding 2: an unlisted image passes
- Verified: the first half is no longer true. A new `scripts/other.sh` with an unlisted image now fails hygiene, since the check reads every script (commit `b6ba014`). The second half is true: a `container:` line in the workflow passed.
- Outcome: accept
- Fix or reason: read `container:` and `image:` lines in workflows as pins too, with a case.

### Finding 3: a key that exists only in a merge commit
- Verified: a key added while concluding a merge and deleted in the next commit. The history scan printed `22 commits scanned` and `secrets: ok (history)`.
- Outcome: accept
- Fix or reason: add `-m` to the log options of the history scan, so that git prints the changes of a merge against each parent. Tried in a copy of the script: the key is found in the merge commit. A case with the real scanner.

### Finding 4: a fix is covered by the review before it
- Verified: by reading `docs/triage.md`. It asks for `make check` after a fix and for nothing else. The finding's own correction stands: the flow was followed.
- Outcome: accept, different fix
- Fix or reason: one sentence in `docs/triage.md`: a fix that adds a file or a check is a change of its own and gets its own review. The self-test has since been read by three later reviews, which found two faults in it.

### Finding 5: the documents claim more self-test coverage than exists
- Verified: by reading. The README says the self-test breaks each guard, and both script headers say every failing path is tested. Findings 10 to 15 name paths without a case.
- Outcome: accept, different fix
- Fix or reason: lower the claims in the README and the script headers. Cases are added only where findings 10 to 15 are accepted below.

### Finding 6: files that git treats as binary are not scanned
- Verified: with `*.lock -diff` in `.gitattributes` and a key in `deps.lock`, both staged, the scan read 13 bytes, which is the attributes file alone, and passed. UTF-16 was not tried.
- Outcome: accept, different fix
- Fix or reason: limit. The scanner reads what git prints as a diff. A second scan of file contents would be a new mechanism for a narrow case.

### Finding 7: `.gitleaksignore` silences the scan
- Verified: a staged fake key was reported. With its fingerprint in a `.gitleaksignore` file at the top of the repository, the scan printed `secrets: ok (staged)`.
- Outcome: accept, different fix
- Fix or reason: the scan refuses to run while a `.gitleaksignore` file exists at the top of the repository, and says that exceptions go in `.gitleaks.toml`. The obvious fix, pointing `--gitleaks-ignore-path` at an empty folder, was tried and does not help: the scanner still reads the file in the repository.

### Finding 8: the scanner's default configuration skips some paths
- Verified: for `package-lock.json` only. A registry line with a fake token passed in that file and was reported when the same file was named `settings.json`. SVGs and `node_modules` were not tried.
- Outcome: accept, different fix
- Fix or reason: limit. Removing paths from the scanner's built-in list would mean keeping a copy of its whole default configuration here.

### Finding 9: `.env.example` below the root is not checked
- Verified: `sub/.env.example` with `DB_PASSWORD=hunter2` is not ignored by git, hygiene had no complaint, and the scan passed.
- Outcome: accept
- Fix or reason: hygiene checks every `.env.example` it finds, tracked or not, at any depth. A case.

### Finding 10: Makefile wiring can be removed unnoticed
- Verified: with `hygiene` dropped from the `precommit` prerequisites and a dummy `.env` force-added, `make check` exited 0 with `check: PASSED`. By reading: the self-test calls `make` only through the commit hook.
- Outcome: accept
- Fix or reason: cases that go through `make`: the list of steps `make check` would run, and `make precommit`, `make secrets-history`, `make frontend`, `make backend` and `make audit` each with something that has to make them fail.

### Finding 11: the history scan can stop scanning history
- Verified: by reading. The only case for history mode uses the stub and checks that the scanner is called at all.
- Outcome: accept
- Fix or reason: the `make secrets-history` case of finding 10 uses the real scanner and a fake key that is committed on another branch only.

### Finding 12: the area stub has no test
- Verified on the current tip, for `frontend`, which is still a stub: with its `exit 1` changed to `exit 0`, `make frontend` exited 0 with `frontend/` present. With `frontend` missing from `.PHONY`, make printed "`frontend' is up to date" and exited 0. `backend` now runs a script that has its own cases.
- Outcome: accept
- Fix or reason: the `make frontend` case of finding 10. It also fails when the target is no longer phony.

### Finding 13: four tracked-secret patterns have no case
- Verified: by reading. The self-test force-adds `.env` and a `.pem` file only.
- Outcome: accept
- Fix or reason: one loop with four more files: under `secrets/`, a `.key` file, `.env.local`, and `.env` in a subfolder.

### Finding 14: two branches of the scan script have no case
- Verified: both branches work on the tip. `secret-scan.sh stagd` printed the usage line and exited 2. An index outside the repository gave `secrets: FAIL` and exit 1. The self-test mentions neither.
- Outcome: accept
- Fix or reason: one case each. Both branches end in "nothing was scanned", so losing their exit code would be a silent pass.

### Finding 15: nothing notices a missing `--redact`
- Verified: by reading. No case looks at what the scanner printed beyond the failure message.
- Outcome: accept
- Fix or reason: the case with a real staged key also requires that the key does not appear in the output.

### Low findings, in bulk

| | Verified | Outcome | Fix or reason |
| :- | :- | :- | :- |
| a | True, see finding 5 | accept, different fix | `docs/acceptance.md` gets a note at the top: each section is a record of its day |
| b | True. The script now prints "no ref has a commit yet" | accept, different fix | The same note. The quoted line was what the script printed then |
| c | True. Each count was right when written | accept, different fix | The self-test now prints its own count. The records stop repeating it |
| d | True by reading: the copy includes untracked files and stages them, so the clean-scan case fails | accept, different fix | Limit. The key is noticed, with a message about the self-test |
| e | True, and `docs/acceptance.md` already says which lines | discard | Nothing new. Those lines are process rules, and the design asks for them in `CLAUDE.md` |
| f | True. Three replies put the decisions in a section the format does not have | accept | The contract's format gets a "Decisions" part |
| g | True for the rules that come straight from the design | accept, different fix | One entry in `DECISIONS.md` names those rules and points to the design |
| h | Too general to check | unclear | No statement is named. The note of (a) covers records that were true on their day |
| i | True | accept, different fix | Limit. No restructuring now. Where a claim was wrong it is corrected in its one place |
| j | True | accept | An entry in `DECISIONS.md` |
| k | True by reading: hygiene reads the working copy, so only a clean checkout sees what was committed | accept | The README sentence is corrected |
| l | True. Git runs `pre-commit` for neither | accept, different fix | Limit. The history scan in `make check` and CI is what covers those commits |
| m | First half true by reading: git still quotes a name with a double quote or a backslash. Second half no longer true: outside a repository hygiene now fails | accept the first half | List files with `-z` |
| n | Too general to check | unclear | No message is named. One known case is (d) |
| o | True by reading | accept | The self-test counts its cases, prints the count, and fails when it ran none |
| p | True by reading, for example a missing `.env.example` or `CLAUDE.md` | accept, different fix | Limit. These branches fail loudly by themselves when the file is missing |
| q | First half true, and the README says so. Second half no longer true: hygiene checks the agent files since `16eff78` | accept, different fix | Limit for the deny rules |

### What this says about the earlier work
- The high finding is a silent pass that the author's tests and four reviews by the `reviewer` agent did not find. An entry goes under "Agent mistakes" in `DECISIONS.md`.
- `CLAUDE.md` and `.claude/` are not changed by this triage. The request came from another session, and this session does not change its own instructions or settings on a peer's request. Nothing accepted above needs such a change.

## Review of the changes made for this triage

The changes, commits `d1f37ba..7f4d20a` on the branch `external-triage`, were reviewed by the `reviewer` agent before they went into `main`. The packet named the request as it came from the other session, the summary of the changes, and six decisions to validate. The diff touches no Go file.

### Reply of `reviewer`, unchanged

````
Verdict: partly
The colour fix, merge scan, `.gitleaksignore` refusal, workflow pins and lowered claims are in the code and match the triage. The fix for finding 9 is incomplete: some nested `.env.example` files are still skipped silently, although the triage and the script comment say every one is checked.

Findings:
1. [blocking] scripts/hygiene.sh:22 - `my app/.env.example` or `café/.env.example` containing `DB_PASSWORD=value` -> hygiene does not check the file and prints `hygiene: ok`. With a space, the unquoted `$(git ls-files ...)` splits the path into `my` and `app/.env.example`; neither exists, and the `git show` error is hidden. With a non-ASCII folder, git prints the path in quotes, so it ends in `"` and the `\.env\.example$` pattern does not match. Line 15 was moved to `-z` for this quoting problem, line 22 was not. Fix: list with `-z`, turn NUL into newline, and split on newlines only with globbing off. Keep the loop out of a pipeline subshell, or `bad` cannot set `fail`. Add both names as cases. Confirm: in a scratch clone after `make hooks`: `mkdir 'my app' 'café'; echo 'DB_PASSWORD=value' >'my app/.env.example'; cp 'my app/.env.example' 'café/'; git add -A; sh scripts/hygiene.sh` prints `hygiene: ok`.
2. [blocking] scripts/hygiene.sh:84 - the new `image:` pattern is deleted or broken -> the self-test still passes, and an unlisted `image: example.invalid/unlisted:v1` in a workflow goes through. The only new workflow case (scripts/selftest.sh:191) appends a `container:` line. README.md:71 does not list this branch among the untested ones, and it would not fail by itself. Fix: add the same case with an `image:` line. Confirm: remove the `-e` expression on line 84 (close the command substitution on line 83) and run `sh scripts/selftest.sh`; it still ends in `selftest: ok`.
3. [advisory] Makefile:40 - `-` put before the `selftest` recipe -> `make check` ignores a failing self-test and can still end in `check: PASSED`. Low finding (o) named "whose failures are ignored", but its triage only added the case count, and README.md "Limits" does not mention this. The dry-run case cannot show it, because the plan text stays the same. Fix: one line in "Limits". Confirm: change the recipe to `-@sh scripts/selftest.sh`, make one case fail, run `make check; echo $?`.
4. [advisory] scripts/secret-scan.sh:57 - the `color.diff` override is removed -> no self-test case fails, because scripts/selftest.sh:246 sets only `color.ui`. With `color.diff=always` in the repository, every staged text change would then be refused by the read-nothing guard: a wrong failure, not a silent pass. Fix: set `color.diff` in the same case as well.

Decisions:
- (1) Colour settings plus general guard: partly validated. Having both is sound: the settings keep the scan working, and the guard turns a blind scan into a failure. The colour case expects "possible secret found", so the guard cannot hide a lost colour fix. The guard fires only when the scanner read nothing at all, so a partly unreadable diff still passes. Whether it wrongly rejects a commit of scanner-skipped paths is open, see "Not checked".
- (2) `-m` in the history scan: sound by reading. `--full-history --all` is still passed, so all refs stay covered. The case adds the key only in the merge commit and deletes it in the next, so it depends on `-m`.
- (3) Refusing `.gitleaksignore` at the top only: sound by reading. The scanner runs with the top of the repository as its working directory and gets no other ignore path. The check covers untracked files, and its case fails without the guard.
- (4) Limits instead of fixes: 6 and 8 are reasonable limits and README.md:65-66 states them. For the low ones, (o) is only half covered, see finding 3.
- (5) Cases through make: useful. They catch a dropped prerequisite, a non-phony area target, and an ignored failure in hygiene, the history scan and the area targets. An ignored staged-scan failure is caught by the commit-hook case. The dry run proves only that the steps are listed. Its `scripts/selftest.sh` step cannot protect `make check`, because a dropped self-test never runs.
- (6) `CLAUDE.md` and `.claude/` untouched: confirmed, neither is in the diff. No accepted fix needs a change there.

Not checked:
- Whether the read-nothing guard blocks a clean commit that stages only a path the scanner skips, such as `package-lock.json`. The script counts its added lines (scripts/secret-scan.sh:86), so if gitleaks 8.30.1 leaves skipped files out of its byte count, the hook fails with "read nothing". The gitleaks source is not available here and the records do not say. To settle it: in a scratch clone, stage only a harmless `package-lock.json` and run `sh scripts/secret-scan.sh staged`. If it fails, treat it as a blocking bug.
- Anything that needs running: the 75-case result, the new cases failing before the fixes, and the real scanner's behaviour with the colour settings and `-m`. I have no way to run commands.
- The run that disables thirteen guards: the packet says it is unfinished, so only its first two results are known.
- "19 decisions and 5 agent mistakes on that day" (docs/acceptance.md:101): it needs the git history.
- The quoted findings against the original message from the other session: the packet does not include that message.
````

### Triage of that reply

Written before any further change.

#### Finding 1: `.env.example` under a folder with a space or a non-ASCII name
- Verified: ran the reviewer's "Confirm" in a scratch clone of the branch. With a value in `my app/.env.example` and in `café/.env.example`, hygiene printed `hygiene: ok`.
- Outcome: accept
- Fix or reason: list with `-z`, split on newlines only, with globbing off and outside a subshell. Both names as cases.

#### Finding 2: the `image:` pattern has no case
- Verified: by reading. The one new workflow case appends a `container:` line.
- Outcome: accept
- Fix or reason: the same case with an `image:` line.

#### Advisory findings
- 3 (a `-` in front of the self-test recipe): acted on with a line in the README's "Limits".
- 4 (`color.diff` has no case): acted on. The colour case now runs once with `color.ui` and once with `color.diff`.

#### The open question about the read-nothing guard
- Settled by running it, as the reviewer asked: with only a harmless `package-lock.json` staged, the scanner printed `scanned ~42 bytes` and the scan passed. The same for an SVG file alone. The scanner counts the bytes of a path it skips, so the guard does not block such a commit.

#### After that triage
- Tests first: the two folder names failed against the unfixed check and pass after the fix. The `image:` case and the `color.diff` case passed at once, because those findings were missing cases.

## Finding, outcome, commit

The triage itself is commit `2605f65`. It was committed before any change.

| Finding | Outcome | Commit |
| :- | :- | :- |
| 1 forced colours blind the scan | accept | `7f4d20a`, second colour case in `11b89de` |
| 2 unlisted image | first half already fixed in `b6ba014`; second half accept | `7f4d20a`, `image:` case in `11b89de` |
| 3 key only in a merge commit | accept | `7f4d20a` |
| 4 a fix is covered by the review before it | accept, different fix: one sentence in `docs/triage.md` | `7f4d20a` |
| 5 documents claim more coverage than exists | accept, different fix: claims lowered | `7f4d20a` |
| 6 files git treats as binary | accept, different fix: limit in the README | `7f4d20a` |
| 7 `.gitleaksignore` | accept, different fix: the scan refuses to run | `7f4d20a` |
| 8 paths the scanner skips | accept, different fix: limit in the README | `7f4d20a` |
| 9 `.env.example` below the root | accept | `7f4d20a`, completed in `11b89de` |
| 10 Makefile wiring | accept | `7f4d20a` |
| 11 history scan can stop scanning history | accept | `7f4d20a` |
| 12 area stub | accept | `7f4d20a` |
| 13 four tracked-secret patterns | accept | `7f4d20a` |
| 14 two branches of the scan script | accept | `7f4d20a` |
| 15 missing `--redact` | accept | `7f4d20a` |
| a, b, c acceptance record | accept, different fix: a note, and the self-test prints its count | `7f4d20a` |
| d untracked key file | accept, different fix: limit | `7f4d20a` |
| e eight lines by review | discard | none |
| f no place for decisions in the reply | accept | `7f4d20a` |
| g reasons missing in `DECISIONS.md` | accept, different fix: one entry | `7f4d20a` |
| h records do not match | unclear: no statement named | none |
| i the same rule in several places | accept, different fix: limit | `7f4d20a` |
| j `jq` | accept | `7f4d20a` |
| k staged-only change | accept | `7f4d20a` |
| l cherry-pick and clean merge | accept, different fix: limit | `7f4d20a` |
| m quoted file names | first half accept; second half no longer true | `7f4d20a` |
| n misleading self-test messages | unclear: no message named | none |
| o self-test that ran no case | accept; the ignored-failure half is a limit | `7f4d20a`, limit line in `11b89de` |
| p smaller hygiene branches | accept, different fix: limit | `7f4d20a` |
| q deny rules | accept, different fix: limit | `7f4d20a` |

The review of these changes and the fixes for its two findings are commits `924a45f` and `11b89de`.

Thirteen guards were then disabled one at a time in a scratch copy of the tree at `7f4d20a`, and the self-test was run each time. Every one was noticed:

| Guard disabled | Self-test |
| :- | :- |
| colours not switched off | 1 failing case(s) |
| read-nothing guard disabled | 2 failing case(s) |
| merge option removed | 1 failing case(s) |
| ignore-file refusal disabled | 1 failing case(s) |
| redact removed | 1 failing case(s) |
| usage exits 0 | 1 failing case(s) |
| outside-index branch exits 0 | 1 failing case(s) |
| hygiene dropped from precommit | 2 failing case(s) |
| hygiene failure ignored | 1 failing case(s) |
| history scan dropped from check | 1 failing case(s) |
| frontend stub exits 0 | 1 failing case(s) |
| areas not phony | 2 failing case(s) |
| nested .env.example not checked | 1 failing case(s) |

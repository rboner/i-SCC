# Review: records of the real Vue sample runs

Date: 2026-12-23. Review of a records-only change, commit `712892a` on the branch `vue-samples-run` (`git diff e68e583..712892a`), before it went into `main`. Started from the working session with the Agent tool. Only the `reviewer` ran.

## Packet

```
Request: The developer answered "Evet, indir" ("yes, download") to the question whether to download Vue and its test tools in Docker to run the two Vue samples from the acceptance runs of the vue-reviewer agent. The samples exist only as diffs inside docs/reviews/2026-12-23-vue-sample-planted.md and docs/reviews/2026-12-23-vue-sample-clean.md. The repository's own rules apply: CLAUDE.md, DECISIONS.md and docs/review-contract.md.
Summary: Records only. docs/acceptance.md, the two sample records and one entry in DECISIONS.md now say what happened when the samples were run in node:22-slim in scratch folders outside the repository. No script, no dependency entry and no agent file changed.
Diff: .review/change.diff (main..vue-samples-run)
Changed files: DECISIONS.md, docs/acceptance.md, docs/reviews/2026-12-23-vue-sample-clean.md, docs/reviews/2026-12-23-vue-sample-planted.md
Decisions to validate: (1) adding no line to docs/dependencies.md for the Node image and the npm packages, because they were used once in scratch folders and nothing in the repository refers to them; (2) adding to two earlier review records under a dated "Added later" note instead of leaving them untouched.
Check results: `make check` passed on the branch: hygiene ok, `selftest: ok (79 cases)`, secret scan ok for staged changes and history, no checks yet for backend and frontend. The runs behind the new text: clean sample, `npm install` then `npx vitest run`, 5 tests passed on Vue 3.4.38; planted sample as declared, no test ran, with the message "Install @vitejs/plugin-vue to handle .vue files"; planted sample with the clean sample's package.json and vitest.config.js plus the Vue reviewer's two Confirm tests, 2 passed and 2 failed, with "expected ... to have a length of 1 but got 2" and "expected 'for milk' to be ''".
```

## Reply of `reviewer`, unchanged

```
Verdict: does what was asked
The four files record the results of running both samples, and the new text matches the check results in the packet and the sample diffs kept in the records, apart from the overstatement in finding 1. The diff adds no script, manifest, dependency entry or agent change.

Findings:
1. [advisory] docs/reviews/2026-12-23-vue-sample-planted.md:158 - a reader checks which triage outcomes were confirmed by running -> "The findings were run ... All outcomes stand" reads as covering all four accepted findings, but the packet and docs/acceptance.md:249-253 show runs for findings 1, 2 and 3 only. Finding 4's "Confirm" (replace the `computed` body with `notes` and see both existing tests still pass) is not reported as run anywhere. Fix: say findings 1 to 3 were run and finding 4 still rests on reading, or run its "Confirm" and record the result.

Decisions:
- (1) No line in docs/dependencies.md: valid. The rule covers adding a dependency. No script, workflow or manifest in the diff refers to `node:22-slim` or the npm packages; they appear only in records. docs/acceptance.md:255 states this. If the runs ever become a script or `make frontend`, the image and packages need pins and entries.
- (2) Adding to earlier review records: valid in principle, with one inaccuracy in the packet. Packets and reviewer replies are unchanged, and docs/reviews/2026-12-23-go-sample-planted.md:131 already has the same "Added later the same day" heading. Only the planted record uses such a note, though. In docs/reviews/2026-12-23-vue-sample-clean.md:54 the original "Still open" sentence was replaced in place, while line 7 of that file still says nothing in the record was rendered or run.

Not checked:
- The runs themselves (`npm install`, `npx vitest run`, the 5 passes, the 2 passes and 2 failures, the error text, Vue 3.4.38): I cannot run commands and no run output is in the repository. The results are taken from the packet. They agree with what the sample code should do when read.
- That the scratch copies matched the recorded diffs exactly, and that the scratch folders were outside the repository: neither is visible to me.
- The `make check` result and the 79 cases: taken from the packet.
- That `.review/change.diff` covers all of `main..vue-samples-run`: I cannot run git. For the two sample records, docs/acceptance.md and the DECISIONS.md entry, the diff matches the files on disk.
```

## Triage

No blocking findings.

### Advisory findings
- 1 (finding 4 was not run): acted on by running it. With the filter replaced by one that returns every note, the planted sample's own two tests still passed. The record now says so.
- From the reviewer's remark on decision 2: the clean record said both that nothing was run and that the tests passed. Its opening now says the first was true at the time of the review, and the later run is marked as added later.

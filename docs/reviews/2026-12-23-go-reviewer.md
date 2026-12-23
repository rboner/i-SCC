# Review: adding the Go reviewer

Date: 2026-12-23. Review of the change that adds the `go-reviewer` agent, commits `main..0e9cb78` on the branch `go-reviewer`, before it went into `main`. Run like the earlier reviews: a fresh `claude -p` session with project settings only and the `review-change` skill from step 3. The change has no Go file, so the skill started the `reviewer` only. The recorded run shows it called Read fifteen times and Glob once.

The diff is not repeated here. `git diff 6a564ab..0e9cb78` shows it.

## Packet

```
Request: The developer asked: "add a go reviewer since my familiarity with it is quite low". The repository's own rules apply: CLAUDE.md, DECISIONS.md, docs/review-contract.md, and the design in docs/superpowers/specs/2026-12-23-agent-harness-design.md.
Summary: Adds .claude/agents/go-reviewer.md, a second read-only reviewer for Go code that explains the Go behaviour behind each finding. The review-change skill starts it next to the reviewer when a change touches Go files. The contract gains a "Confirm" part for blocking findings and asks for relative paths in the whole reply. scripts/hygiene.sh now fails unless every agent file is a read-only reviewer that points to the contract, with four new cases in scripts/selftest.sh. Two review records hold the acceptance runs on a Go sample. README.md, DECISIONS.md, CLAUDE.md, docs/triage.md and docs/acceptance.md are updated.
Diff: .review/change.diff (main..go-reviewer)
Changed files: .claude/agents/go-reviewer.md, .claude/skills/review-change/SKILL.md, docs/review-contract.md, docs/triage.md, scripts/hygiene.sh, scripts/selftest.sh, CLAUDE.md, README.md, DECISIONS.md, docs/acceptance.md, docs/reviews/2026-12-23-go-sample-planted.md, docs/reviews/2026-12-23-go-sample-clean.md
Decisions to validate: (1) a second agent instead of a Go section in the one reviewer; (2) the list of places to look in .claude/agents/go-reviewer.md: is each item correct Go, and is anything there that a newcomer does not need; (3) the new agent check in scripts/hygiene.sh, including the awk and sed that read the frontmatter; (4) the "Confirm" part added to the contract for every reviewer, not only the Go one.
Check results: `make check` passed on the branch (hygiene ok, self-test ok with 25 cases, secret scan ok for staged changes and history; no checks yet for backend and frontend). No Go file is part of this change. The Go samples in the two review records were never compiled or run, because Go is not installed on this machine.
```

## Reply of `reviewer`, unchanged

````
Verdict: partly
The Go reviewer exists, is read-only, points to the contract, and is started by the skill for `.go`, `go.mod` and `go.sum` changes. The new hygiene check misses agent files in subfolders. On the decisions:
- (1) A separate agent is workable and its limits are recorded honestly.
- (2) The list is correct Go except for one imprecise item (finding 2), and I found nothing a newcomer does not need.
- (3) The awk and sed fail closed on extra, reordered or multi-line keys, CRLF, and a missing or unclosed header.
- (4) "Confirm" suits both reviewers, because triage has to verify every blocking finding.

Findings:
1. [blocking] scripts/hygiene.sh:45 - an agent file in a subfolder, such as `.claude/agents/extra/extra.md` with `tools: Read, Bash` -> the glob `.claude/agents/*.md` matches only the top level, so hygiene prints `ok`. Claude Code also loads agents from subfolders, so an agent that can write passes the check. `DECISIONS.md:151` says every file in `.claude/agents/` is checked. Fix: fail on any subfolder in `.claude/agents/`, or collect the files with `find`. Do not pipe `find` into the loop, because `fail=1` would be lost in the subshell. Add a nested-file case to `scripts/selftest.sh`. Confirm: from the repository root, run the commands below. The second line prints `hygiene: ok` now and should fail after the fix.

   ```sh
   mkdir -p .claude/agents/extra && printf '%s\n' '---' 'name: extra' 'description: x' 'tools: Read, Bash' '---' 'See docs/review-contract.md' > .claude/agents/extra/extra.md
   sh scripts/hygiene.sh
   rm .claude/agents/extra/extra.md && rmdir .claude/agents/extra
   ```

2. [advisory] .claude/agents/go-reviewer.md:26 - two goroutines that only read the same map, or that use `sync/atomic` on a counter -> both match "touch the same variable, slice or map without a lock or a channel", but neither is a data race. A developer new to Go could not tell that such a report is false. Fix: say "at least one of them writes, and nothing synchronises them (lock, channel, atomic or WaitGroup)".
3. [advisory] scripts/hygiene.sh:46 - `tools: Read, Bash` is staged in `.claude/agents/reviewer.md`, then the working copy is restored without staging it -> the check reads only the working copy, so the commit hook passes and the writable agent is committed. The `.env.example` check at line 22 reads both versions. Fix: check the staged version as well.
4. [advisory] docs/acceptance.md:66 - a reader looks for proof that no agent file restates the contract -> the row cites the `grep` in section 3, but that run covered only `.claude/agents/reviewer.md` and the skill, not `go-reviewer.md`. Fix: rerun that `grep` with `go-reviewer.md` included and record it. By reading, I found none of the searched terms in that file.

Not checked:
- `make check`, the self-test and the commands in finding 1: I cannot run anything. I traced the scripts by reading.
- Loading of agents from subfolders: this is from my knowledge of Claude Code, not from a file in this repository. The gap between the check and `DECISIONS.md:151` holds either way.
- Whether the Go samples compile, and whether their tests and "Confirm" blocks behave as described: Go is not installed.
- The claims about the recorded sessions (same message, identical prompts, Read only) and the lookups on go.dev: the transcripts are not in the packet.
- Whether the developer was told that this goes beyond the approved design, which has one reviewer: `DECISIONS.md:137` records the widening, but the packet does not show the conversation.
````

## Triage

Written before any code was changed.

### Finding 1: an agent file in a subfolder is not checked
- Verified: ran the reviewer's "Confirm" commands in a scratch clone of the branch. With `.claude/agents/extra/extra.md` setting `tools: Read, Bash`, `sh scripts/hygiene.sh` printed `hygiene: ok` and exited 0. The Claude Code documentation says `.claude/agents/` is scanned recursively.
- Outcome: accept
- Fix or reason: fail when `.claude/agents/` has a subfolder. The harness has two agent files and no need for folders, and one rule is simpler than walking a tree. A nested file gets a case in `scripts/selftest.sh` first.

### Advisory findings
- 2 (the goroutine item also matches code that is not a data race): acted on. The item now requires that at least one goroutine writes and that nothing synchronises them. For a reader new to Go a false report is worse than for others, because they cannot dismiss it by reading.
- 3 (the agent check reads the working copy, not what is staged): not acted on. The same is true of every hygiene check except the one for `.env.example`, which got a staged check because a committed value cannot be taken back. A widened agent file that slips through the hook is caught by the next `make check` and by CI, and can be reverted. The README now names this limit.
- 4 (the "no second copy" grep did not cover `go-reviewer.md`): acted on. Rerun with all three files: no match for the contract's terms, and each file points to `docs/review-contract.md`. `docs/acceptance.md` is corrected.

### Not checked by the reviewer
- It could not run anything. `make check` and the self-test were run by the author before the review, and finding 1 was run during triage.
- Agents in subfolders: confirmed in the Claude Code documentation, see finding 1.
- The Go samples: still not compiled or run. Go is not installed.
- Whether the developer knows that a second reviewer goes beyond the approved design: the final message of the building session says so, and `DECISIONS.md` records it.

## After the triage

- The self-test got a case with an agent file in a subfolder. It failed against the unfixed check and passes after the fix.
- The first version of this record named a commit that does not exist. The author had typed a hash instead of reading it. The range above is corrected. See "Agent mistakes" in `DECISIONS.md`.
- While this record was being committed, `make check` failed in the history scan and the commit went through anyway, because the check was piped into a filter. The cause of the failure and of the slip are in `DECISIONS.md`.

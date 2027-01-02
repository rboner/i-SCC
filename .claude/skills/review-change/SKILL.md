---
name: review-change
description: Get one independent review of a finished change from the read-only reviewer agent, and a second one from the Go or React reviewer when such files changed, then put what they report to the developer. Use when a change is complete and `make check` passes, before it is committed to main or merged.
---

# Review a change

A reviewer starts with no session history and can only read files. It judges the change by `docs/review-contract.md`. Your part is to hand over a neutral packet and to show the developer what comes back.

1. Run `make check`. If it fails, stop and fix that first.
2. Write the diff to a file, because the reviewer cannot run git. `.review/` is ignored by git.
   - Committed work: `mkdir -p .review && git diff <base>..HEAD > .review/change.diff`
   - Uncommitted work: stage the change with `git add <paths>`, then `mkdir -p .review && git diff --cached > .review/change.diff`
3. Start the `reviewer` subagent with the Agent tool. If the diff touches a `.go` file, `go.mod` or `go.sum`, start the `go-reviewer` subagent as well. If it touches a `.tsx` or `.jsx` file, another file that imports from `react` or `@mui/`, or changes `react` or `@mui/material` in a `package.json` or its lockfile, start the `react-reviewer` subagent as well. Start them all in the same message, so that none sees another's reply. Use these agent types, never a fork of this conversation. Send each of them this packet and nothing else:

   ```
   Request: <what was asked, in the requester's words>
   Summary: <what changed, in two or three sentences>
   Diff: .review/change.diff (<base>..<head>, or "staged")
   Changed files: <paths>
   Decisions to validate: <choices you made that could be wrong, or "none">
   Check results: <the last lines of `make check`, and of the tests if they are not part of it yet>
   ```

   Leave out your opinion of the change, where you think it is safe, and anything else from this session.
4. Show the developer each reply, unchanged.
5. Follow `docs/triage.md`: verify each blocking finding, decide about it in writing, and fix what is true. The developer looks at the decisions when they merge.

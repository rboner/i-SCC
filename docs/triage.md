# Triage of review findings

The session that wrote the change decides what happens with a finding. The developer looks at these decisions when they merge the pull request, and changes one if need be. A reviewer is an agent, and its finding is a claim until it has been checked in the code.

1. The agent shows each reviewer's reply to the developer unchanged: as a comment on the pull request, or in the session when there is none. What was said and decided before there was a pull request is posted on it when it is opened, so that it is there at the merge.
2. The agent verifies each blocking finding before it changes code: it reads the cited lines, and runs the "Confirm" command or test from the finding.
3. It decides, and writes the decision under the reply:

   | Outcome | Meaning |
   | :- | :- |
   | accept | True. Fix it as suggested. |
   | accept, different fix | True, but another fix is better. Say which and why. |
   | accept, not fixed | True, and the cure costs more than it is worth. Say why, and where the limit is written down. The comment stays open: the developer decides at the merge. |
   | discard | False, or outside the change. Give the evidence. |
   | unclear | Could not confirm or refute. Say what is missing, and ask the developer. |

4. Then the code is changed, and `make check` runs again. A fix that adds a file or a check is a change of its own and gets its own review.
5. Advisory findings need no decision. When two reviewers report the same fault, it gets one decision.
6. A decision that changes direction, and an agent's mistake that could repeat, get an entry in `docs/decision-log.md`.
7. When the fix for a finding is pushed, the agent marks the comment that reported it as resolved on the pull request. A comment is marked when every blocking finding in it is fixed. That includes a comment without a blocking finding. One with a blocking finding that was discarded stays open until the merge, with the decision under it: nobody but the session has looked at that decision. What is still open on a pull request is then what still waits.

There is no separate record file. The raw session record is the record.

## Marking a comment as resolved

A review thread on a line is resolved with "Resolve conversation". A comment outside a thread, such as the one the AI review job posts, is hidden with the reason "Resolved". The ids come from `gh pr view <number> --json comments`.

```
gh api graphql -f id=<comment id> -f query='mutation($id: ID!) { minimizeComment(input: {subjectId: $id, classifier: RESOLVED}) { minimizedComment { isMinimized minimizedReason } } }'
```

A hidden comment stays on the pull request and can be opened again; nothing is deleted.

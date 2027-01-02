# Triage of review findings

The developer decides what happens with a finding. A reviewer is an agent, and its finding is a claim until a person has checked it.

1. The agent shows each reviewer's reply to the developer in the session, unchanged.
2. For each blocking finding the agent says how to verify it: the cited lines, and the "Confirm" command or test from the finding. It may run that and report what happened. It does not change code yet.
3. The developer reads the cited code and decides, in their own words:

   | Outcome | Meaning |
   | :- | :- |
   | accept | True. Fix it as suggested. |
   | accept, different fix | True, but another fix is better. Say which and why. |
   | discard | False, or outside the change. Give the evidence. |
   | unclear | Could not confirm or refute. Say what is missing. |

4. Only then is code changed. Then `make check` runs again. A fix that adds a file or a check is a change of its own and gets its own review.
5. Advisory findings need no decision. When two reviewers report the same fault, it gets one decision.
6. A decision that changes direction, and an agent's mistake that could repeat, get an entry in `docs/decision-log.md`.
7. When the fix for a finding is pushed, the agent marks the comment that reported it as resolved on the pull request. A comment is marked when no blocking finding in it still waits: each is fixed, or discarded with the decision written under the comment. That includes a comment without a blocking finding. What is still open on a pull request is then what still waits.

There is no separate record file. The raw session record is the record.

## Marking a comment as resolved

A review thread on a line is resolved with "Resolve conversation". A comment outside a thread, such as the one the AI review job posts, is hidden with the reason "Resolved". The ids come from `gh pr view <number> --json comments`.

```
gh api graphql -f id=<comment id> -f query='mutation($id: ID!) { minimizeComment(input: {subjectId: $id, classifier: RESOLVED}) { minimizedComment { isMinimized minimizedReason } } }'
```

A hidden comment stays on the pull request and can be opened again; nothing is deleted.

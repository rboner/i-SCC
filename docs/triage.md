# Triage of review findings

Whoever asked for the review does this, human or agent, before changing any code. The record lives in `docs/reviews/YYYY-MM-DD-<short-name>.md`, below the reviewer's unchanged reply.

1. Verify each blocking finding in the code. Read the cited lines. If the claim is not obvious from reading, run the input that is said to fail, or write a throwaway test for it. Note what was run and what happened.
2. Write one outcome per blocking finding:

   | Outcome | Meaning |
   | :- | :- |
   | accept | True. Fix it as suggested. |
   | accept, different fix | True, but another fix is better. Say which and why. |
   | discard | False, or outside the change. Give the evidence. |
   | unclear | Could not confirm or refute. Say what is missing and ask the developer. |

3. Advisory findings need no outcome. Mention the ones you act on. When two reviewers report the same fault, give it one outcome and name both findings.
4. Only now change code. Then run `make check` again. A fix that adds a file or a check is a change of its own and gets its own review.
5. If a finding shows the agent got something wrong in a way that could repeat, add an entry under "Agent mistakes" in `DECISIONS.md`.

Each entry has this shape:

```
### Finding 1: <short name>
- Verified: <what was read or run, and the result>
- Outcome: accept | accept, different fix | discard | unclear
- Fix or reason: <one or two sentences>
```

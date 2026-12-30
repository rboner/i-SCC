# Review contract

Every review of a change in this repository follows this file, whoever or whatever does the review. Reviewer prompts point here and do not restate it.

## Severity

There are two levels.

**blocking**: it is fixed, or discarded in writing, before the change goes in; one that is right and not fixed waits for the developer (see `docs/triage.md`). Only four things block:

1. A bug: an input or state for which the change does the wrong thing.
2. A security problem.
3. A secret in the change.
4. New or changed behaviour with no test that would fail without it. A test that still passes when the implementation does nothing counts as no test.

**advisory**: anything else worth saying. The author may ignore it without a note.

## What a finding contains

1. Severity.
2. File and line.
3. The failure: which input or state, and what visibly goes wrong.
4. A minimal direction for the fix, not a rewrite.
5. For a blocking finding, a way to confirm it: a command or a short test the author can run. The reviewer cannot run it.

Without item 3 there is no finding.

## What is not a finding

- Anything a formatter, linter or type checker enforces. `make check` owns those.
- A preference about style, naming or structure.
- Praise.
- Speculation: "might", "could" or "consider" with no input or state that triggers a failure.
- Code the change did not touch, unless the change breaks it.

## No findings

"No findings" is a valid result, and the expected one for a correct change. A reviewer does not lower the bar to have something to report.

## What was not checked

A reviewer says what it could not verify and why. Not checked is not the same as clean.

## Output format

Every path in a reply is relative to the repository root.

```
Verdict: does what was asked | does not do what was asked | partly
<One or two sentences: what was confirmed in the code, or what is missing.>

Findings:
1. [blocking] path/to/file:LINE - <input or state> -> <what goes wrong>. Fix: <direction>. Confirm: <command or short test>.
2. [advisory] path/to/file:LINE - <same shape, Confirm optional>
(or the single line: No findings.)

Decisions:
- <one line for each decision the packet asked to validate>
(leave this part out when the packet named none)

Not checked:
- <what, and why>
(or the single line: Nothing.)
```

## Project rules

A rule specific to this project is added here only after a finding of that kind proved true in triage. None yet.

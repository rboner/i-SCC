# Review: a hazard line from the colour incident

Date: 2026-12-23. Review of the change that adds one hazard line to `CLAUDE.md`, commit `af35cc0` on the branch `hazard-line` (`git diff c71f3a5..af35cc0`), before it went into `main`. Started from the working session with the Agent tool. The diff touches no Go file, so only the `reviewer` ran.

## Packet

```
Request: The developer answered "Evet, ekle" ("yes, add it") to the question whether to add a hazard line to CLAUDE.md from the colour-setting incident. In that incident the secret scan read nothing and printed ok when the repository's own git config had color.ui=always. docs/reviews/2026-12-23-external-verification.md and the entry "A silent pass that the author's tests and four reviews had missed" in DECISIONS.md describe it. The design says a hazard line is added only after an agent actually got that thing wrong, together with a DECISIONS.md entry, and that CLAUDE.md stays under 60 lines.
Summary: Adds one line to the "Hazards" list in CLAUDE.md. Adds one row for it to the mapping table in docs/acceptance.md, and one sentence to the existing mistake entry in DECISIONS.md.
Diff: .review/change.diff (main..hazard-line)
Changed files: CLAUDE.md, DECISIONS.md, docs/acceptance.md
Decisions to validate: (1) the wording of the hazard line: is it true to what happened, and does it tell an agent what to do; (2) saying in docs/acceptance.md that the line is backed by the colour settings and the read-nothing guard for the secret scan, and by review for a new check.
Check results: `make check` passed on the branch: hygiene ok, `selftest: ok (79 cases)`, secret scan ok for staged changes and history, no checks yet for backend and frontend. CLAUDE.md has 50 lines.
```

## Reply of `reviewer`, unchanged

```
Verdict: does what was asked
The hazard line is in CLAUDE.md (50 lines, limit is under 60). It rests on an existing "Agent mistakes" entry in DECISIONS.md, which now records the line and the developer's approval, as the design requires.

Findings:
No findings.

Decisions:
- (1) Wording of the hazard line: validated. It matches the triage record, where the scan printed `scanned ~0 bytes` and `secrets: ok (staged)` with `color.ui=always`. It gives two actions, override the settings and fail when nothing was read, and scripts/secret-scan.sh:55-57 and :77-80 do both. The line is shorter than the script's actual rule: the script fails only if there was something to read, so an empty staging area still passes.
- (2) Backing named in docs/acceptance.md: validated. The colour settings have cases for `color.ui` and `color.diff` (scripts/selftest.sh:251-255). The read-nothing guard has stub cases for staged and history mode (scripts/selftest.sh:218 and :229). Nothing automatic applies the rule to a new check, so "by review" is accurate.

Not checked:
- The `make check` result and the 79 cases: I cannot run commands, so I rely on the packet.
- The developer's approval ("Evet, ekle"): it is quoted in the packet, and I did not see the conversation.
```

## Triage

No blocking findings, so there is nothing to verify or decide. The reply is the first to use the "Decisions" part that the contract gained the same day.

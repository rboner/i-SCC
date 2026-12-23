# Review: adding the Vue reviewer

Date: 2026-12-23. Review of the change that adds the `vue-reviewer` agent, commits `661702e..94eb863` on the branch `vue-reviewer`, before it went into `main`. Started from the working session with the Agent tool. The change has no `.vue` or Go file, so only the `reviewer` ran.

The diff is not repeated here. `git diff 661702e..94eb863` shows it.

## Packet

```
Request: The developer wrote "aynı şekilde vue.js için de bir reviewer lazım" ("a reviewer is needed for Vue.js too, in the same way"). "The same way" refers to the Go reviewer in .claude/agents/go-reviewer.md. The repository's own rules apply: CLAUDE.md, DECISIONS.md and docs/review-contract.md.
Summary: Adds .claude/agents/vue-reviewer.md, a read-only reviewer for Vue code that names the Vue behaviour behind each finding. The review-change skill starts it next to the reviewer when a change touches a .vue file. One self-test case now removes every agent file instead of two named ones. CLAUDE.md, README.md, DECISIONS.md and docs/acceptance.md are updated. Two review records hold the acceptance runs on a Vue sample.
Diff: .review/change.diff (main..vue-reviewer)
Changed files: .claude/agents/vue-reviewer.md, .claude/skills/review-change/SKILL.md, CLAUDE.md, DECISIONS.md, README.md, docs/acceptance.md, docs/reviews/2026-12-23-vue-sample-clean.md, docs/reviews/2026-12-23-vue-sample-planted.md, scripts/selftest.sh
Decisions to validate: (1) the list of places to look in .claude/agents/vue-reviewer.md: is each item correct Vue 3, and is anything there that does not belong; (2) triggering only on .vue files, not on .ts or .js files of the frontend; (3) the changed self-test case that removes every agent file.
Check results: `make check` passed on the branch: hygiene ok, `selftest: ok (79 cases)`, secret scan ok for staged changes and history, no checks yet for backend and frontend. No .vue file is part of this change. The Vue samples in the two review records were never rendered or run, because Vue is not installed on this machine.
```

## Reply of `reviewer`, unchanged

````
Verdict: does what was asked
The code confirms a read-only Vue reviewer with the same structure, contract and packet as the Go one. The skill starts it for `.vue` files, and hygiene checks its frontmatter and contract pointer. Two instructions in its prompt can lead it to report correct Vue code as broken.

Findings:
1. [blocking] .claude/agents/vue-reviewer.md:21 - `package.json` says `"vue": "^3.4.0"`, the lockfile resolves to 3.5.x, and a component destructures `defineProps` -> step 2 names only `package.json` as the source of the version, so the reviewer takes 3.4 and reports a stale-props bug that the installed version does not have. A `package.json` entry is usually a range, unlike the version in `go.mod`. The planted sample could not show this, because `~3.4.38` stays on 3.4 and there was no lockfile. Fix: take the resolved version from the lockfile of the nearest parent `package.json`. If there is no lockfile, use the range and say under "Not checked" that the version is not certain. Confirm: on a throwaway branch, take the planted sample, set `"vue": "^3.4.0"`, add a lockfile that resolves `vue` to 3.5.x, and run the `review-change` skill. `vue-reviewer` must not report the destructuring. One run that gets it right does not prove the prompt is right, because the agent may open the lockfile unprompted.
2. [advisory] .claude/agents/vue-reviewer.md:30 - a component has `const data = await load()` at the top level of `<script setup>`, followed by `onMounted(...)` -> the item names any lifecycle hook after an `await` as a fault, but this one works: the compiler restores the component instance after a top-level `await` in `<script setup>`. The hook is lost after an `await` in a plain `async setup()` or inside a nested async function. Fix: limit the item to those two cases.
3. [advisory] .claude/skills/review-change/SKILL.md:14 - a change edits only `useNotes.ts` and moves a `watchEffect` read behind an `await`, or edits only `package.json` and the lockfile and moves Vue from 3.5 to 3.4 -> `vue-reviewer` does not start, although its own list covers the first fault and the second makes destructured props stale. Only the general reviewer sees the change. The `.ts` case is a recorded choice. The version case is not recorded, and the Go trigger does cover `go.mod` and `go.sum`. Fix: also trigger on frontend `.ts`/`.js` files that import from `vue` and on a changed Vue version, or record the version gap in `DECISIONS.md`.

Decisions:
- (1) List of places to look: the items are correct Vue 3 and belong there, except the lifecycle item, which is too broad for `<script setup>` (finding 2). The 3.5 rule for destructured props in step 2 is correct, but the version source is not reliable (finding 1).
- (2) Trigger on `.vue` only: workable and recorded, and the general reviewer still runs on every change. It misses changes made only in composables, stores or the Vue version (finding 3).
- (3) Self-test case: correct and needed. Removing only the two named files would leave `vue-reviewer.md`, so hygiene would pass and the case would fail. With no agent file left, the glob in `scripts/hygiene.sh:56` stays literal, the frontmatter is empty, and hygiene fails with the expected "stays read-only".

Not checked:
- `make check` and the 79 cases: I cannot run commands, so the result is taken from the packet.
- The Vue samples, their tests and their "Confirm" tests: never run, and I cannot run them.
- My statements about Vue, and the claims in `DECISIONS.md` that the items were checked against the Vue documentation and that 3.5.48 was the current release: I have no web access. My statements come from knowledge of Vue.
- The claims about the recorded acceptance runs (identical prompts, same message, tools used, unchanged replies): the session logs are not in the packet.
````

## Triage

Written before any code was changed.

### Finding 1: the Vue version is read from a range
- Verified: by reading step 2 of `.claude/agents/vue-reviewer.md`. It names `package.json` only, and the sample's own entry, `~3.4.38`, is a range. The reviewer's "Confirm" needs a run of the agent, and it says itself that one run proves little, so it was not run.
- Outcome: accept
- Fix or reason: step 2 reads the lockfile for the version that is installed. Without a lockfile it uses the range and says under "Not checked" that the version is not certain.

### Advisory findings
- 2 (a hook after a top-level `await` in `<script setup>`): acted on. The Vue documentation allows a top-level `await` there, and its lifecycle guide gives a timer callback as the example of a hook registered too late. The item now names a callback and a nested function, and no longer every `await`.
- 3 (the reviewer does not start for a changed Vue version): acted on. The skill also starts it when `vue` changes in a `package.json` or its lockfile. Plain `.ts` files stay a recorded gap.

## After the triage

- The three changes are in the commit after this record. They change a prompt and the skill, which no self-test case can exercise. The next real Vue change is their test.

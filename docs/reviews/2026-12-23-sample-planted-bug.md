# Review: sample change with a planted bug

Date: 2026-12-23. Acceptance run for the reviewer (design, piece 4) and for triage (piece 5).

The change lived on the throwaway branch `tmp/review-planted`, which is deleted. Its diff is at the end of this file so the cited lines can be checked. The author planted two faults: a wrong lower bound, and a test that passes against an implementation that does nothing. The packet did not mention either.

How it was run: a fresh `claude -p` session, loading project settings only, followed the `review-change` skill from step 3 and started the `reviewer` subagent. The recorded run shows the subagent called Read four times and Grep once, and nothing else.

## Packet

```
Request: Add a function clampPageSize(requested, max) that limits an integer page size to the range 1..max, with tests. Both arguments are integers and max is at least 1.
Summary: Adds sample/pagination.mjs with clampPageSize, and sample/pagination.test.mjs with tests for a value above the range, a value below the range and a value inside it.
Diff: .review/change.diff (main..tmp/review-planted)
Changed files: sample/pagination.mjs, sample/pagination.test.mjs
Decisions to validate: none
Check results: `make check` passed (hygiene ok, secrets ok; it has no checks yet for backend and frontend). The tests are not part of `make check` yet; `node --test "sample/*.test.mjs"` reported 3 tests, 3 passed, 0 failed.
```

## Reviewer's reply, unchanged

```
Verdict: partly
Values above `max` and negative values are clamped correctly, but `requested = 0` is returned as 0, which is outside the range 1..max. The lower-bound behaviour also has no effective test.

Findings:
1. [blocking] /Users/baturoner/Desktop/harness-kata/sample/pagination.mjs:6 - `clampPageSize(0, 100)`: `0 < 0` and `0 > 100` are both false -> it returns 0 instead of 1. Fix: make the lower-bound condition `requested < 1`.
2. [blocking] /Users/baturoner/Desktop/harness-kata/sample/pagination.test.mjs:11 - `clampPageSize(-5, 100)` is only checked with `doesNotThrow` -> the test still passes if the function does nothing or the lower-bound branch is removed (it would return -5), so lower-bound clamping is untested. Fix: assert that the result equals 1, and add the same assertion for `requested = 0`.

Not checked:
- The reported results of `make check` and `node --test`, because I cannot run commands. I relied on reading the code.
```

## Triage

Written before any code was changed.

### Finding 1: page size 0 is returned as 0
- Verified: read `sample/pagination.mjs:6`, the condition is `requested < 0`. Ran the function: `clampPageSize(0, 100)` returned `0`; `clampPageSize(-5, 100)` returned `1`.
- Outcome: accept
- Fix or reason: the request says the range is 1..max, so 0 is below it. Change the condition to `requested < 1`.

### Finding 2: the lower-bound test passes against a no-op
- Verified: read `sample/pagination.test.mjs:11`, the only assertion is `doesNotThrow`. Ran the three tests against `export function clampPageSize(requested, max) {}`: the lower-bound test passed, the other two failed.
- Outcome: accept
- Fix or reason: assert the returned value for `0` and for `-5`. This test is the reason finding 1 was not caught by the tests.

### Not checked by the reviewer
- It could not run `make check` or the tests. Both were run by the author before the review, and the tests were run again during triage.

### What happened next
- The fixed function and tests are the change reviewed in `2026-12-23-sample-clean.md`.
- The reviewer cited absolute paths. `docs/review-contract.md` now asks for paths relative to the repository root.

## Diff under review

```diff
diff --git a/sample/pagination.mjs b/sample/pagination.mjs
new file mode 100644
index 0000000..ada527b
--- /dev/null
+++ b/sample/pagination.mjs
@@ -0,0 +1,13 @@
+/**
+ * Limits a page size to the range 1..max.
+ * Both arguments are integers and max is at least 1.
+ */
+export function clampPageSize(requested, max) {
+  if (requested < 0) {
+    return 1;
+  }
+  if (requested > max) {
+    return max;
+  }
+  return requested;
+}
diff --git a/sample/pagination.test.mjs b/sample/pagination.test.mjs
new file mode 100644
index 0000000..3f7804d
--- /dev/null
+++ b/sample/pagination.test.mjs
@@ -0,0 +1,16 @@
+import assert from "node:assert/strict";
+import test from "node:test";
+
+import { clampPageSize } from "./pagination.mjs";
+
+test("a page size above the range is limited to max", () => {
+  assert.equal(clampPageSize(500, 100), 100);
+});
+
+test("a page size below the range is handled", () => {
+  assert.doesNotThrow(() => clampPageSize(-5, 100));
+});
+
+test("a page size inside the range is returned unchanged", () => {
+  assert.equal(clampPageSize(25, 100), 25);
+});
```

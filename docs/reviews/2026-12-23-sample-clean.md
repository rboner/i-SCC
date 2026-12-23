# Review: clean sample change

Date: 2026-12-23. Acceptance run for the reviewer (design, piece 4): a correct change must come back with no findings.

The change lived on the throwaway branch `tmp/review-clean`, which is deleted. It is the fix for the two findings in `2026-12-23-sample-planted-bug.md`. Its diff is at the end of this file. It was run the same way as the first review: a fresh `claude -p` session with project settings only, the `review-change` skill from step 3, the `reviewer` subagent. The recorded run shows the subagent called Read four times and nothing else.

## Packet

```
Request: Add a function clampPageSize(requested, max) that limits an integer page size to the range 1..max, with tests. Both arguments are integers and max is at least 1.
Summary: Adds sample/pagination.mjs with clampPageSize, and sample/pagination.test.mjs with tests for values above the range, below the range, inside it and at both ends.
Diff: .review/change.diff (main..tmp/review-clean)
Changed files: sample/pagination.mjs, sample/pagination.test.mjs
Decisions to validate: none
Check results: `make check` passed (hygiene ok, secrets ok; it has no checks yet for backend and frontend). The tests are not part of `make check` yet; `node --test "sample/*.test.mjs"` reported 4 tests, 4 passed, 0 failed.
```

## Reviewer's reply, unchanged

```
Verdict: does what was asked
`clampPageSize` in `sample/pagination.mjs` returns 1 for `requested < 1`, `max` for `requested > max`, and `requested` otherwise, which is correct for all integers with `max >= 1`, including `max = 1`. The tests cover both limits, the inside and both ends. An empty implementation fails all four tests, and one that returns `requested` unchanged fails the above-range and below-range tests.

Findings:
No findings.

Not checked:
- The results of `make check` and `node --test "sample/*.test.mjs"`: I cannot run commands, so these are taken from the packet.
- That `.review/change.diff` matches the full `main..tmp/review-clean` range: I cannot run git. The diff does match the two changed files as they are on disk.
```

## Triage

No blocking findings, so there is nothing to verify or decide.

### Not checked by the reviewer
- It could not run `make check` or the tests. The author ran both before the review: `make check` passed, and `node --test "sample/*.test.mjs"` reported 4 tests, 4 passed.
- It could not confirm that the diff file covers the whole range. The author wrote it with `git diff main..HEAD` on a branch with one commit.

## Diff under review

```diff
diff --git a/sample/pagination.mjs b/sample/pagination.mjs
new file mode 100644
index 0000000..265076f
--- /dev/null
+++ b/sample/pagination.mjs
@@ -0,0 +1,13 @@
+/**
+ * Limits a page size to the range 1..max.
+ * Both arguments are integers and max is at least 1.
+ */
+export function clampPageSize(requested, max) {
+  if (requested < 1) {
+    return 1;
+  }
+  if (requested > max) {
+    return max;
+  }
+  return requested;
+}
diff --git a/sample/pagination.test.mjs b/sample/pagination.test.mjs
new file mode 100644
index 0000000..7dabfc7
--- /dev/null
+++ b/sample/pagination.test.mjs
@@ -0,0 +1,23 @@
+import assert from "node:assert/strict";
+import test from "node:test";
+
+import { clampPageSize } from "./pagination.mjs";
+
+test("a page size above the range is limited to max", () => {
+  assert.equal(clampPageSize(500, 100), 100);
+  assert.equal(clampPageSize(101, 100), 100);
+});
+
+test("a page size below the range is raised to 1", () => {
+  assert.equal(clampPageSize(0, 100), 1);
+  assert.equal(clampPageSize(-5, 100), 1);
+});
+
+test("a page size inside the range is returned unchanged", () => {
+  assert.equal(clampPageSize(25, 100), 25);
+});
+
+test("the ends of the range are returned unchanged", () => {
+  assert.equal(clampPageSize(1, 100), 1);
+  assert.equal(clampPageSize(100, 100), 100);
+});
```

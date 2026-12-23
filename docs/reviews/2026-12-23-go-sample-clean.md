# Review: clean Go sample

Date: 2026-12-23. Acceptance run for the `go-reviewer` agent: a correct Go change must come back with no findings from either reviewer.

The change lived on the throwaway branch `tmp/go-clean`, which is deleted. It is the fix for the findings in `2026-12-23-go-sample-planted.md`. Its diff is at the end of this file. It was run the same way: a fresh `claude -p` session with project settings only, the `review-change` skill from step 3, both reviewers started in the same message with the same packet. The recorded run shows the subagents called Read only.

Go is not installed on this machine. Nothing in this record was compiled or run.

## Packet

```
Request: Add two helpers for note titles in Go. Validate(title) returns an error for a blank title and nil otherwise. CountWords(titles) returns the number of words in each title. With tests.
Summary: Adds sample/notes/notes.go with Validate and CountWords, and sample/notes/notes_test.go with tests for a valid title, blank titles and several titles. sample/go.mod declares the module.
Diff: .review/change.diff (go-reviewer..tmp/go-clean)
Changed files: sample/go.mod, sample/notes/notes.go, sample/notes/notes_test.go
Decisions to validate: none
Check results: `make check` passed (hygiene, secret scan and self-test ok; it has no checks yet for backend and frontend). Go is not installed on this machine, so the sample was not compiled and its tests were not run.
```

## Reply of `reviewer`, unchanged

```
Verdict: does what was asked
`Validate` returns a non-nil `*ValidationError` for empty or whitespace-only titles and an untyped `nil` otherwise. `CountWords` returns a map from each title to its whitespace-separated word count. The blank-title and word-count tests would fail against an implementation that does nothing, and the valid-title test would fail if `Validate` always returned an error.

Findings:
No findings.

Not checked:
- Compilation and test results: Go is not installed on this machine and I cannot run commands, so I only read the code and traced it by hand.
- Whether callers need one result per input position: the request does not give a return type. The map holds one entry per distinct title, so repeated titles share an entry with the correct count.
```

## Reply of `go-reviewer`, unchanged

```
Verdict: does what was asked
`Validate` returns a literal `nil` for a usable title and a `*ValidationError` for a blank one, so the caller's `err != nil` check works. `CountWords` writes to an initialised map and gives the right count for every title, including blank ones. A title that appears twice gets one map entry, and its count is still correct.

Findings:
No findings.

Not checked:
- Compilation and test results: Go is not installed on this machine and I cannot run commands, so I only read the code and traced it by hand. With Go 1.24 or later installed, run `cd /Users/baturoner/Desktop/harness-kata/sample && go test ./...`.
- `gofmt`, `go vet` and tests with the race detector: the `backend` target in `/Users/baturoner/Desktop/harness-kata/Makefile` is a stub that runs no Go tools, and no target covers `sample/`. With Go installed, run `cd /Users/baturoner/Desktop/harness-kata/sample && gofmt -l . && go vet ./... && go test -race ./...`. `gofmt -l` exits 0 even when it lists files, so any file name it prints means that file is not formatted.
```

## Triage

No blocking findings, so there is nothing to verify or decide.

### Not checked by the reviewers
- Compilation and tests. Still open: run the commands the Go reviewer gives once Go is available.
- The Go reviewer wrote absolute paths in this part. `docs/review-contract.md` now asks for relative paths in the whole reply, not only in findings.

## Diff under review

```diff
diff --git a/sample/go.mod b/sample/go.mod
new file mode 100644
index 0000000..c95d977
--- /dev/null
+++ b/sample/go.mod
@@ -0,0 +1,3 @@
+module example.invalid/sample
+
+go 1.24
diff --git a/sample/notes/notes.go b/sample/notes/notes.go
new file mode 100644
index 0000000..645f4c5
--- /dev/null
+++ b/sample/notes/notes.go
@@ -0,0 +1,30 @@
+// Package notes holds helpers for note titles.
+package notes
+
+import "strings"
+
+// ValidationError says which field of a note is not usable.
+type ValidationError struct {
+	Field string
+}
+
+func (e *ValidationError) Error() string {
+	return "invalid " + e.Field
+}
+
+// Validate returns an error for a blank title and nil otherwise.
+func Validate(title string) error {
+	if strings.TrimSpace(title) == "" {
+		return &ValidationError{Field: "title"}
+	}
+	return nil
+}
+
+// CountWords returns the number of words in each title.
+func CountWords(titles []string) map[string]int {
+	counts := make(map[string]int, len(titles))
+	for _, title := range titles {
+		counts[title] = len(strings.Fields(title))
+	}
+	return counts
+}
diff --git a/sample/notes/notes_test.go b/sample/notes/notes_test.go
new file mode 100644
index 0000000..d8c4ee6
--- /dev/null
+++ b/sample/notes/notes_test.go
@@ -0,0 +1,38 @@
+package notes
+
+import (
+	"errors"
+	"testing"
+)
+
+func TestValidateAcceptsATitle(t *testing.T) {
+	if err := Validate("buy milk"); err != nil {
+		t.Fatalf("got error %v, want nil", err)
+	}
+}
+
+func TestValidateRejectsBlankTitle(t *testing.T) {
+	for _, title := range []string{"", "   ", "\t\n"} {
+		err := Validate(title)
+		var invalid *ValidationError
+		if !errors.As(err, &invalid) {
+			t.Fatalf("Validate(%q) = %v, want a *ValidationError", title, err)
+		}
+		if invalid.Field != "title" {
+			t.Fatalf("Validate(%q) names field %q, want %q", title, invalid.Field, "title")
+		}
+	}
+}
+
+func TestCountWords(t *testing.T) {
+	got := CountWords([]string{"buy oat milk", "call", ""})
+	want := map[string]int{"buy oat milk": 3, "call": 1, "": 0}
+	if len(got) != len(want) {
+		t.Fatalf("got %d entries, want %d", len(got), len(want))
+	}
+	for title, n := range want {
+		if got[title] != n {
+			t.Fatalf("CountWords counted %d words in %q, want %d", got[title], title, n)
+		}
+	}
+}
```

# Review: Go sample with two planted faults

Date: 2026-12-23. Acceptance run for the `go-reviewer` agent, and the first run of both reviewers on the same change.

The change lived on the throwaway branch `tmp/go-planted`, which is deleted. Its diff is at the end of this file. The author planted two faults that compile: a nil pointer returned as `error`, and unsynchronised writes to a map from several goroutines. The tests in the change pass over both. The packet mentioned neither.

How it was run: a fresh `claude -p` session with project settings only followed the `review-change` skill from step 3. Because the diff touches Go files, it started `reviewer` and `go-reviewer` in the same message, with the same packet. The recorded run shows each subagent called Read only (five and six times).

Go is not installed on this machine. Nothing in this record was compiled or run.

## Packet

```
Request: Add two helpers for note titles in Go. Validate(title) returns an error for a blank title and nil otherwise. CountWords(titles) returns the number of words in each title. With tests.
Summary: Adds sample/notes/notes.go with Validate and CountWords, and sample/notes/notes_test.go with one test for each. CountWords counts the titles in parallel. sample/go.mod declares the module.
Diff: .review/change.diff (go-reviewer..tmp/go-planted)
Changed files: sample/go.mod, sample/notes/notes.go, sample/notes/notes_test.go
Decisions to validate: none
Check results: `make check` passed (hygiene, secret scan and self-test ok; it has no checks yet for backend and frontend). Go is not installed on this machine, so the sample was not compiled and its tests were not run.
```

## Reply of `reviewer`, unchanged

```
Verdict: partly
Blank titles are rejected, and a single title is counted correctly. However, `Validate` never returns a nil error for a valid title, and `CountWords` has a data race when given more than one title.

Findings:
1. [blocking] sample/notes/notes.go:24 - `Validate("buy milk")` -> `err` is a nil `*ValidationError`. Returning it as `error` gives a non-nil interface, so `err != nil` is true and every valid title is treated as invalid. Calling `err.Error()` on it then panics with a nil dereference at line 15. Fix: return `&ValidationError{Field: "title"}` inside the `if` and a literal `nil` at the end. Confirm: add `func TestValidateAcceptsTitle(t *testing.T) { if Validate("buy milk") != nil { t.Fatal("expected nil") } }` to `sample/notes/notes_test.go`, then run `cd sample && go test ./notes`. It fails on the current code.
2. [blocking] sample/notes/notes.go:36 - `CountWords([]string{"a", "b c"})`, or any input with two or more titles -> several goroutines write to the `counts` map without synchronisation. This is a data race, and the program can abort with `fatal error: concurrent map writes`, which cannot be recovered. Fix: count in a plain loop, or guard the map write with a mutex. Confirm: add a test that calls `CountWords([]string{"a", "b c", "d e f"})`, then run `cd sample && go test -race ./notes`. It reports a data race on the current code.
3. [blocking] sample/notes/notes_test.go:5 - a `Validate` that returns an error for every title -> the only `Validate` test still passes, so the requested "nil otherwise" behaviour is untested and finding 1 goes unnoticed. Fix: add a test that a non-blank title returns `nil`. Confirm: replace the body of `Validate` with `return &ValidationError{Field: "title"}` and remove the unused variable, then run `cd sample && go test -run TestValidate ./notes`. It still passes.
4. [blocking] sample/notes/notes_test.go:12 - a `CountWords` that handles only the first title -> the test still passes because it supplies one title, so the requested count for "each title" is untested and finding 2 goes unnoticed. Fix: test several titles with different word counts, and run that test with `-race`. Confirm: change the loop to `for _, title := range titles[:1]`, then run `cd sample && go test -run TestCountWords ./notes`. It still passes.

Not checked:
- Compilation, test results and race detector output. Go is not installed on this machine and I cannot run commands, so the findings come from reading the code.
- Go formatting, vet and lint. The packet reports no Go check results, and `make check` passing says nothing about the Go code compiling or its tests passing.
```

## Reply of `go-reviewer`, unchanged

````
Verdict: partly
A blank title gives an error and a single title is counted correctly. But `Validate` never returns a nil error for a valid title, and `CountWords` is unsafe with two or more titles.

Findings:
1. [blocking] sample/notes/notes.go:24 - `Validate("buy milk")` -> the returned error is not nil, so a caller's `if err != nil` rejects every valid title. Calling `err.Error()` on it then panics, because `Error` reads `e.Field` through a nil pointer. Go behaviour: an `error` holding a nil `*ValidationError` is not equal to `nil`, because the interface still stores the pointer's type. The existing test only tries a blank title, so it misses this. Fix: remove the `err` variable, return `&ValidationError{Field: "title"}` inside the `if` and a literal `nil` at the end, and keep the test below. Confirm: from the repository root, paste this; it fails now and should pass after the fix.

   ```sh
   cat > sample/notes/validate_valid_test.go <<'EOF'
   package notes

   import "testing"

   func TestValidateAcceptsTitle(t *testing.T) {
   	if err := Validate("buy milk"); err != nil {
   		t.Fatal("expected nil for a valid title")
   	}
   }
   EOF
   (cd sample && go test ./notes -run TestValidateAcceptsTitle)
   ```

2. [blocking] sample/notes/notes.go:36 - `CountWords([]string{"a", "b c"})` -> two goroutines write to `counts` with no lock. This is a data race, and when the writes overlap the whole program can stop with `fatal error: concurrent map writes`, which `recover` cannot catch. Go behaviour: a map is not safe for concurrent writes, even when each goroutine writes a different key. The existing test passes one title, so only one goroutine ever writes. Fix: count in a plain loop without goroutines, or, if the parallel work must stay, hold a `sync.Mutex` around the map write; keep the test below. Confirm: from the repository root, paste this; it should report `DATA RACE` or the fatal error now, and pass after the fix.

   ```sh
   cat > sample/notes/count_many_test.go <<'EOF'
   package notes

   import (
   	"strings"
   	"testing"
   )

   func TestCountWordsManyTitles(t *testing.T) {
   	var titles []string
   	for i := 1; i <= 1000; i++ {
   		titles = append(titles, strings.Repeat("w ", i))
   	}
   	got := CountWords(titles)
   	for i, title := range titles {
   		if got[title] != i+1 {
   			t.Fatalf("title %d: got %d words, want %d", i, got[title], i+1)
   		}
   	}
   }
   EOF
   (cd sample && go test -race ./notes -run TestCountWordsManyTitles)
   ```

Not checked:
- Compilation and test results: the packet says Go is not installed on this machine, and I cannot run commands. Both Confirm commands need Go 1.24 or newer.
- `gofmt`, `go vet` and tests with the race detector: none of them runs. The `backend` target in the `Makefile` is a stub, and no target covers `sample/`, so the passing `make check` says nothing about this Go code.
````

## Triage

Written before any code was changed. Verification is by reading the cited lines and the Go documentation, because the findings could not be run here.

### Finding 1 of both reviewers: `Validate` never returns nil
- Verified: read `sample/notes/notes.go:20-24`. `err` is declared as `*ValidationError` and returned as `error` on every path. The Go FAQ, "Why is my nil error value not equal to nil?", says an interface value is nil only when both its type and its value are unset. Not run.
- Outcome: accept
- Fix or reason: return the error inside the `if` and a literal `nil` at the end. Keep the reviewer's test for a valid title.

### Finding 2 of both reviewers: concurrent writes to the map
- Verified: read `sample/notes/notes.go:32-37`. Every goroutine writes `counts[title]` and nothing guards the map. The Go FAQ says uncontrolled map access can crash the program, and the Go 1.6 release notes say the runtime detects concurrent map writes and crashes. Not run.
- Outcome: accept, different fix
- Fix or reason: count in a plain loop. The request did not ask for parallel work, so a mutex would keep code nobody needs. Keep a test with several titles.

### Finding 3 of `reviewer`: no test for a valid title
- Verified: read `sample/notes/notes_test.go:5-9`. The only `Validate` test passes a blank title.
- Outcome: accept
- Fix or reason: the test from finding 1.

### Finding 4 of `reviewer`: `CountWords` is tested with one title only
- Verified: read `sample/notes/notes_test.go:11-16`.
- Outcome: accept
- Fix or reason: the test from finding 2.

### Not checked by the reviewers
- Neither could compile or run anything, and neither could the author. The two "Confirm" parts should be run once Go is available.
- `go-reviewer` noted that `gofmt`, `go vet` and the race detector run nowhere, because `make backend` is a stub.

### What this run says about the Go reviewer
- Both reviewers found both planted faults, at the same lines. The Go reviewer found nothing that the general reviewer missed.
- What it added: one sentence on the Go behaviour behind each fault, and a test that can be pasted and run as it is.
- It left the two test gaps to the other reviewer.

### What happened next
- The fixed code is the change reviewed in `2026-12-23-go-sample-clean.md`.

### Added later the same day
- The findings were run with the pinned Go image once it was available. The sample compiles and passes its own tests. The Go reviewer's first "Confirm" test fails with `expected nil for a valid title`. Its second reports `WARNING: DATA RACE` and then `fatal error: concurrent map writes`. Both outcomes stand.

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
index 0000000..b2b5291
--- /dev/null
+++ b/sample/notes/notes.go
@@ -0,0 +1,41 @@
+// Package notes holds helpers for note titles.
+package notes
+
+import (
+	"strings"
+	"sync"
+)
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
+	var err *ValidationError
+	if strings.TrimSpace(title) == "" {
+		err = &ValidationError{Field: "title"}
+	}
+	return err
+}
+
+// CountWords returns the number of words in each title.
+// It counts the titles in parallel.
+func CountWords(titles []string) map[string]int {
+	counts := make(map[string]int)
+	var wg sync.WaitGroup
+	for _, title := range titles {
+		wg.Add(1)
+		go func() {
+			defer wg.Done()
+			counts[title] = len(strings.Fields(title))
+		}()
+	}
+	wg.Wait()
+	return counts
+}
diff --git a/sample/notes/notes_test.go b/sample/notes/notes_test.go
new file mode 100644
index 0000000..1e331d2
--- /dev/null
+++ b/sample/notes/notes_test.go
@@ -0,0 +1,16 @@
+package notes
+
+import "testing"
+
+func TestValidateRejectsBlankTitle(t *testing.T) {
+	if err := Validate("   "); err == nil {
+		t.Fatal("expected an error for a blank title")
+	}
+}
+
+func TestCountWords(t *testing.T) {
+	got := CountWords([]string{"buy oat milk"})
+	if got["buy oat milk"] != 3 {
+		t.Fatalf("got %d words, want 3", got["buy oat milk"])
+	}
+}
```

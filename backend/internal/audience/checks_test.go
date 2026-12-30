package audience

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The version of the checks is made of the source as it is, of every file of
// this package that has a part in what is used of an answer. A new file has
// to be put into the list, or be named here.
func TestTheVersionOfTheChecks(t *testing.T) {
	rule, err := os.ReadFile("../segment/rule.go")
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{string(rule)}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") || slices.Contains([]string{"prompt.go", "schema.go", "checks.go"}, name) {
			continue // the first two have a version of their own
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, string(source))
	}
	if len(parts) < 8 || ChecksVersion() != versionOf(parts) {
		t.Errorf("the version %q is not that of the %d files on the disk", ChecksVersion(), len(parts))
	}
}

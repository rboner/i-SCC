package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/reconcile"
)

// What a person reads of a comparison: no more than ten cases of one check,
// and a warning for a second in which the provider got more than it takes.
func TestWhatAReconciliationSays(t *testing.T) {
	var wrong []string
	for i := range 12 {
		wrong = append(wrong, fmt.Sprintf("row %d", i))
	}
	said := describe(1, reconcile.Report{
		Checks:  []reconcile.Check{{What: "a check", Wrong: wrong}, {What: "another"}},
		Busiest: map[string]int{"sms": reconcile.Limit + 1, "email": reconcile.Limit},
	})
	for text, want := range map[string]bool{
		"  WRONG  a check\n": true, "  ok     another\n": true,
		"row 9\n": true, "row 10\n": false, "and 2 more\n": true,
		"for sms: 101 requests, more than the 100 it takes\n": true, "for email: 100 requests\n": true,
	} {
		if strings.Contains(said, text) != want {
			t.Errorf("%q in the report: want %v\n%s", text, want, said)
		}
	}
}

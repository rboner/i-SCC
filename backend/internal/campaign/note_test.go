package campaign

import (
	"strings"
	"testing"
)

// A condition gets a note when it does nothing, and when it does nearly
// everything: from 95 of 100 people on, and not one before.
func TestTheNoteOfACondition(t *testing.T) {
	for _, c := range []struct {
		with, without int
		any           bool
		people        int
		note          string
	}{
		{100, 100, false, 0, "kimseyi elemiyor"}, {99, 100, false, 1, ""}, {6, 100, false, 94, ""}, {5, 100, false, 95, "neredeyse herkesi"}, {0, 0, false, 0, "kimseyi elemiyor"},
		{100, 100, true, 0, "kimse eklenmiyor"}, {100, 99, true, 1, ""}, {100, 6, true, 94, ""}, {100, 5, true, 95, "neredeyse tamamı"},
	} {
		got := conditionReach(c.with, c.without, c.any)
		if got.People != c.people || (got.Note == "") != (c.note == "") || !strings.Contains(got.Note, c.note) {
			t.Errorf("%d with it and %d without, any %v: %+v, want %d and %q", c.with, c.without, c.any, got, c.people, c.note)
		}
	}
}

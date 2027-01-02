package campaign

import (
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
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

// Nine in ten need the word for everyone, and one less does not. Nobody of
// nobody is not everyone, unless somebody has asked for everyone.
func TestNearlyEveryone(t *testing.T) {
	for _, c := range []struct {
		scope        segment.Scope
		matched, all int
		want         bool
	}{
		{segment.Filtered, 0, 0, false}, {segment.Filtered, 0, 10, false}, {segment.Filtered, 9, 10, true}, {segment.Filtered, 17, 19, false}, {segment.Filtered, 18, 20, true},
		{segment.Filtered, 4499, 5000, false}, {segment.Filtered, 4500, 5000, true}, {segment.Filtered, 5000, 5000, true}, {segment.Everyone, 0, 0, true},
	} {
		if got := nearlyEveryone(c.scope, c.matched, c.all); got != c.want {
			t.Errorf("%s, %d of %d: %v", c.scope, c.matched, c.all, got)
		}
	}
}

// The sentence of a refusal says what is different and nothing about the rest.
func TestWhatADifferenceSays(t *testing.T) {
	for want, c := range map[string]Changed{
		"the campaign is not what the review showed":                                                                                                 {},
		"the campaign is not what the review showed: its brief, audience, offer or a text was saved again":                                           {Edited: true},
		"the campaign is not what the review showed: the audience is every customer now, or nearly":                                                  {Everyone: true, EveryoneNow: true},
		"the campaign is not what the review showed: the audience is not nearly every customer any more, 2 messages less, another text for 1 people": {Everyone: true, LeftCount: 2, Texts: 1},
		"the campaign is not what the review showed: 3 messages more":                                                                                {JoinedCount: 3, EveryoneNow: true},
	} {
		if got := c.Error(); got != want {
			t.Errorf("%+v says %q, want %q", c, got, want)
		}
	}
}

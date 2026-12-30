package evalrun

import (
	"slices"
	"time"

	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// Raw is one call to the model and its answer, word for word.
type Raw struct {
	Brief string `json:"brief"`
	// Step is audience, sms or email.
	Step string `json:"step"`
	// Run is the number of the reading, from 1.
	Run          int    `json:"run"`
	Model        string `json:"model"`
	StopReason   string `json:"stop_reason"`
	Text         string `json:"text"`
	Error        string `json:"error,omitempty"`
	InputTokens  int64  `json:"input_tokens"`
	CachedTokens int64  `json:"cached_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Milliseconds int64  `json:"milliseconds"`
}

// Case is one brief and all its readings.
type Case struct {
	Brief eval.Brief `json:"brief"`
	// Apart is set for a brief that was kept out of the repository.
	Apart  bool    `json:"apart,omitempty"`
	Scores []Score `json:"scores"`
	// Texts are written once, for the first reading that leaves nothing open.
	Texts []Text `json:"texts,omitempty"`
	// Cut says that the run ended before the texts were all written.
	Cut bool `json:"cut,omitempty"`
}

// AllRight says whether every reading was right, and AllSame whether they
// all came to the same. To be steady is not to be right.
func (c Case) AllRight() bool {
	return !slices.ContainsFunc(c.Scores, func(s Score) bool { return !s.Class.Right() })
}

// AllSame is described with AllRight.
func (c Case) AllSame() bool {
	return !slices.ContainsFunc(c.Scores, func(s Score) bool { return !s.sameAs(c.Scores[0]) })
}

// Text is one text and what the code found in it.
type Text struct {
	Channel string         `json:"channel"`
	Outcome writer.Outcome `json:"outcome"`
	Subject string         `json:"subject,omitempty"`
	Body    string         `json:"body,omitempty"`
	// Calls is how many it took. One more than the first is a correction, or
	// a repeat of an answer that did not arrive whole.
	Calls int `json:"calls"`
	// Problems are the rules it breaks, for a text that could not be sent.
	Problems []string `json:"problems,omitempty"`
	// Offer is what it says otherwise than the offer that is written down in
	// the case. That is not the offer the model read.
	Offer []string `json:"offer,omitempty"`
	// ToFind is an offer without a number or a code, such as free shipping.
	// It can be said in many ways, so a person has to look for it.
	ToFind string `json:"to_find,omitempty"`
}

// Report is a whole run.
type Report struct {
	Mode         string    `json:"mode"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at"`
	Reader       string    `json:"reader"`
	Writer       string    `json:"writer"`
	ReaderPrompt string    `json:"reader_prompt"`
	WriterPrompt string    `json:"writer_prompt"`
	Runs         int       `json:"runs"`
	Cases        []Case    `json:"cases"`
	Neighbours   int       `json:"neighbours"`
	Same         int       `json:"same_neighbours"`
	Calls        int       `json:"calls"`
	InputTokens  int64     `json:"input_tokens"`
	CachedTokens int64     `json:"cached_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	USD          float64   `json:"usd"`
	// Unfinished says why not everything was measured.
	Unfinished string `json:"unfinished,omitempty"`
	// Incomplete has the briefs that were not read as often as the others.
	// They are in no sum, and what was seen of them is not hidden.
	Incomplete []Case `json:"incomplete,omitempty"`
}

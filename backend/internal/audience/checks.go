package audience

import (
	"embed"
	"slices"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

//go:embed audience.go repair.go text.go values.go warnings.go
var checks embed.FS

// ChecksVersion changes whenever the code does that decides what of an answer
// is used. It is made from the source itself, for the reason that
// PromptVersion gives: a number that somebody has to remember to raise would
// be forgotten one day. The price is that a changed comment asks the model
// once more.
func ChecksVersion() string {
	parts := []string{segment.CheckSource}
	for _, name := range []string{"audience.go", "repair.go", "text.go", "values.go", "warnings.go"} {
		source, err := checks.ReadFile(name)
		if err != nil {
			panic(err) // the names are those of the line above
		}
		parts = append(parts, string(source))
	}
	return versionOf(slices.Clip(parts))
}

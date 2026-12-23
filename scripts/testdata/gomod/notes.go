// Package notes holds helpers for note titles.
package notes

import "strings"

// ValidationError says which field of a note is not usable.
type ValidationError struct {
	Field string
}

func (e *ValidationError) Error() string {
	return "invalid " + e.Field
}

// Validate returns an error for a blank title and nil otherwise.
func Validate(title string) error {
	if strings.TrimSpace(title) == "" {
		return &ValidationError{Field: "title"}
	}
	return nil
}

// CountWords returns the number of words in each title.
func CountWords(titles []string) map[string]int {
	counts := make(map[string]int, len(titles))
	for _, title := range titles {
		counts[title] = len(strings.Fields(title))
	}
	return counts
}

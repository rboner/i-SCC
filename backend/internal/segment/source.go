package segment

import _ "embed" // for CheckSource

// CheckSource is the source of Check. Whoever stores a rule that was checked
// can tell by it whether the check is still the same.
//
//go:embed rule.go
var CheckSource string

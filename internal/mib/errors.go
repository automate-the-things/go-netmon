package mib

import "strconv"

// DisplayHintError reports a DISPLAY-HINT clause that does not conform to the
// grammar in RFC 2579.
type DisplayHintError struct {
	Hint   string
	Reason string
}

func (e *DisplayHintError) Error() string {
	return "mib: invalid DISPLAY-HINT " + strconv.Quote(e.Hint) + ": " + e.Reason
}

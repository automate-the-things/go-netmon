package mib

import (
	"errors"
	"strings"
	"testing"
)

// A malformed DISPLAY-HINT error must carry the hint text.
func TestDisplayHintErrorMessage(t *testing.T) {
	err := &DisplayHintError{Hint: "1x:", Reason: "missing format character"}

	got := err.Error()
	if !strings.Contains(got, `"1x:"`) {
		t.Errorf("Error() = %q, want the hint quoted so trailing punctuation is visible", got)
	}
	if !strings.Contains(got, "missing format character") {
		t.Errorf("Error() = %q, want it to carry the reason", got)
	}
	if !strings.HasPrefix(got, "mib: ") {
		t.Errorf("Error() = %q, want it to identify the package it came from", got)
	}
}

// TestDisplayHintErrorQuotesEmptyHint covers the case the parser reports for an
// absent hint: the quotes are what stop the message reading as though a reason
// were missing too.
func TestDisplayHintErrorQuotesEmptyHint(t *testing.T) {
	got := (&DisplayHintError{Hint: "", Reason: "empty"}).Error()

	if !strings.Contains(got, `""`) {
		t.Errorf("Error() = %q, want an empty hint to render as a visible empty string", got)
	}
}

func TestDisplayHintErrorIsMatchable(t *testing.T) {
	_, err := ParseDisplayHint("", false)
	if err == nil {
		t.Fatal("parsing an empty hint reported success")
	}

	var target *DisplayHintError
	if !errors.As(err, &target) {
		t.Fatalf("got %T, want *DisplayHintError", err)
	}
	if target.Reason == "" {
		t.Error("the parser produced an error with no reason")
	}
}

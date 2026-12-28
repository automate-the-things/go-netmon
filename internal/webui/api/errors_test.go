package api

import (
	"errors"
	"testing"
)

// TestPollerDetachErrorNamesTheOperation: a failed detach reads differently for a delete, which did not happen, and a rename, which did.
func TestPollerDetachErrorNamesTheOperation(t *testing.T) {
	cause := errors.New("poller is down")
	tests := []struct {
		name    string
		renamed bool
		want    string
	}{
		{
			"delete", false,
			`poller: device "bastion" was not deleted because the poller could not be told to stop polling it: poller is down`,
		},
		{
			"rename", true,
			`poller: device "bastion" was renamed but may still be polled under this name` +
				` because the poller could not be told to stop polling it: poller is down`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := &PollerDetachError{Device: "bastion", Renamed: tt.renamed, Err: cause}
			if got := err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
			if !errors.Is(err, cause) {
				t.Error("PollerDetachError does not unwrap its cause")
			}
		})
	}
}

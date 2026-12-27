package storage

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
)

// A list returns the records it can read and names the ones it cannot, by key
// only: a device record holds credentials.
func TestListsWarnAboutUnreadableRecords(t *testing.T) {
	ctx := context.Background()
	const secret = "s3cr3t"

	tests := []struct {
		name   string
		prefix string
		list   func(*Storage) (int, error)
	}{
		{"ListDevices", PrefixDevice, func(s *Storage) (int, error) {
			rows, err := s.ListDevices(ctx)
			return len(rows), err
		}},
		{"ListMIBs", PrefixMIB, func(s *Storage) (int, error) {
			rows, err := s.ListMIBs(ctx)
			return len(rows), err
		}},
		{"ListDeviceProfiles", PrefixProfile, func(s *Storage) (int, error) {
			rows, err := s.ListDeviceProfiles(ctx)
			return len(rows), err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newCatalogStore(t)
			set := func(id int64, value string) string {
				t.Helper()
				key := tt.prefix + formatID(id)
				if err := s.db.Set([]byte(key), []byte(value), pebble.Sync); err != nil {
					t.Fatalf("store %s: %v", key, err)
				}
				return key
			}
			set(1, `{"id":1,"name":"good"}`)

			var logged bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(previous) })

			if n, err := tt.list(s); err != nil || n != 1 {
				t.Fatalf("list = %d records, %v; want 1", n, err)
			}
			if logged.Len() != 0 {
				t.Errorf("a list of readable records logged %q", logged.String())
			}

			// The decoder quotes a bad time in its error, and a truncated
			// record is not JSON at all.
			badTime := set(2, `{"id":2,"community":"`+secret+`","created_at":"`+secret+`","imported_at":"`+secret+`"}`)
			truncated := set(3, `{"id":3,"community":"`+secret)

			if n, err := tt.list(s); err != nil || n != 1 {
				t.Fatalf("list = %d records, %v; want 1", n, err)
			}
			line := logged.String()
			if got := strings.Count(line, "\n"); got != 1 {
				t.Errorf("logged %d lines, want 1: %q", got, line)
			}
			for _, key := range []string{badTime, truncated} {
				if strings.Count(line, `"`+key+`"`) != 1 {
					t.Errorf("the warning %q does not name %s once", line, key)
				}
			}
			if strings.Contains(line, secret) {
				t.Errorf("the warning %q holds record contents", line)
			}
		})
	}
}

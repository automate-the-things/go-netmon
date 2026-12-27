package importer

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSupportListReaderSortsTheNames(t *testing.T) {
	const page = "<ul><li>UDP-MIB</li><li>IF-MIB</li><li>TCP-MIB</li><li>CISCO-SMI-MIB</li><li>IP-MIB</li></ul>"
	want := []string{"CISCO-SMI-MIB", "IF-MIB", "IP-MIB", "TCP-MIB", "UDP-MIB"}

	// Map order is random, so one call could be in order by chance.
	for range 20 {
		got, err := ParseSupportListReader(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}
}

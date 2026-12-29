package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/parser"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
	"github.com/jeremyhahn/go-netmon/internal/snmp"
)

// newCacheWithOIDs builds a TableIndexCache backed by a temporary store holding
// the given metadata.
func newCacheWithOIDs(t *testing.T, oids ...*mib.OIDMetadata) *TableIndexCache {
	t.Helper()

	store, err := storage.New(t.TempDir() + "/mib.db")
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	for _, oid := range oids {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("store %s: %v", oid.Name, err)
		}
	}
	return NewTableIndexCache(store)
}

// parseAddressObject parses a MIB whose one table is indexed by an address of
// the given syntax and then by a port, and returns its objects by name.
func parseAddressObject(t *testing.T, syntax string) map[string]*mib.OIDMetadata {
	t.Helper()

	const module = "TEST-ADDRESS-MIB"
	typeName, _, _ := strings.Cut(syntax, " ")
	source := fmt.Sprintf(`%s DEFINITIONS ::= BEGIN
IMPORTS
    OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI
    %s FROM INET-ADDRESS-MIB;

peerTable OBJECT-TYPE
    SYNTAX SEQUENCE OF PeerEntry
    MAX-ACCESS not-accessible
    STATUS current
    DESCRIPTION "Peers."
    ::= { enterprises 65535 1 }

peerEntry OBJECT-TYPE
    SYNTAX PeerEntry
    MAX-ACCESS not-accessible
    STATUS current
    DESCRIPTION "A peer."
    INDEX { peerAddr, peerPort }
    ::= { peerTable 1 }

PeerEntry ::= SEQUENCE { peerAddr %s, peerPort Integer32, peerValue Integer32 }

peerAddr OBJECT-TYPE
    SYNTAX %s
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "The address."
    ::= { peerEntry 1 }

peerPort OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "The port."
    ::= { peerEntry 2 }

peerValue OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "A reading."
    ::= { peerEntry 3 }

END
`, module, typeName, typeName, syntax)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, module+".mib"), []byte(source), 0o600); err != nil {
		t.Fatalf("write %s: %v", module, err)
	}

	p := parser.New(dir, filepath.Join("..", "..", "mibs", "standard"))
	if err := p.Init(); err != nil {
		t.Fatalf("start the parser: %v", err)
	}
	defer p.Close()

	oids, err := p.ParseModule(module)
	if err != nil {
		t.Fatalf("parse %s: %v", module, err)
	}

	objects := make(map[string]*mib.OIDMetadata, len(oids))
	for _, oid := range oids {
		objects[oid.Name] = oid
	}
	for _, name := range []string{"peerEntry", "peerAddr", "peerPort"} {
		if objects[name] == nil {
			t.Fatalf("%s has no object %s", module, name)
		}
	}
	return objects
}

// TestParsedAddressIndex decodes an index of each address syntax as the MIB
// parser describes it. An address of a fixed SIZE has no length prefix.
func TestParsedAddressIndex(t *testing.T) {
	const (
		ipv6     = "254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1"
		wantIPv6 = "fe80:0:0:0:0:0:0:1"
	)

	tests := []struct {
		syntax   string
		index    string
		wantAddr string
	}{
		{"InetAddress (SIZE(4))", "10.0.0.1", "10.0.0.1"},
		{"InetAddress (SIZE(4))", "4.1.2.3", "4.1.2.3"},
		{"InetAddress (SIZE(4))", "1.4.100.7", "1.4.100.7"},
		{"InetAddress (SIZE(16))", ipv6, wantIPv6},
		{"InetAddress (SIZE(16))", "16.4.0.0.0.0.0.0.0.0.0.0.0.0.0.9", "1004:0:0:0:0:0:0:9"},
		{"InetAddress (SIZE(8))", "169.254.0.1.0.0.1.2", "169.254.0.1%258"},
		{"InetAddress (SIZE(8))", "4.1.2.3.0.0.0.5", "4.1.2.3%5"},
		{"InetAddress (SIZE(20))", ipv6 + ".0.0.0.3", wantIPv6 + "%3"},
		{"InetAddress (SIZE(5))", "4.10.0.0.1", "4.10.0.0.1"},
		{"InetAddress (SIZE(6))", "1.4.10.0.0.1", "1.4.10.0.0.1"},
		{"InetAddress", "4.10.0.0.1", "10.0.0.1"},
		{"InetAddress", "16." + ipv6, wantIPv6},
		{"InetAddress (SIZE(4|16))", "4.10.0.0.1", "10.0.0.1"},
		{"InetAddressIPv4", "10.0.0.1", "10.0.0.1"},
		{"InetAddressIPv6", ipv6, wantIPv6},
		{"InetAddressIPv4z", "169.254.0.1.0.0.1.2", "169.254.0.1%258"},
		{"InetAddressIPv4z", "169.254.0.1.255.255.255.255", "169.254.0.1%4294967295"},
		{"InetAddressIPv6z", ipv6 + ".0.0.0.3", wantIPv6 + "%3"},
		{"InetAddressDNS", "3.110.115.49", "ns1"},
		{"InetAddressDNS", "4.104.111.115.116", "host"},
	}

	for _, tt := range tests {
		t.Run(tt.syntax+"/"+tt.index, func(t *testing.T) {
			entry := parseAddressObject(t, tt.syntax)["peerEntry"]

			// The MIB parser records the index columns; a learned table has
			// only their types and the SIZE of an address.
			tables := map[string]*TableIndexInfo{
				"index columns": {IndexNames: entry.Index, IndexColumns: entry.IndexColumns},
				"index types": {
					IndexNames: entry.Index,
					IndexTypes: []string{entry.IndexColumns[0].Type, entry.IndexColumns[1].Type},
					IndexSizes: indexSizes(entry.Index, entry.IndexColumns),
				},
			}

			for source, table := range tables {
				labels := buildIndexLabels(table, strings.Split(tt.index+".179", "."))
				if got := labels["peeraddr"]; got != tt.wantAddr {
					t.Errorf("%s: peeraddr = %q, want %q (column %+v)", source, got, tt.wantAddr, entry.IndexColumns[0])
				}
				if got := labels["peerport"]; got != "179" {
					t.Errorf("%s: peerport = %q, want %q", source, got, "179")
				}
			}
		})
	}
}

// TestLearnedAddressIndexKeepsItsSize decodes the index of a learned table
// whose address has a fixed SIZE. The learner takes the index from the MIB
// store, or from the index cache when the store did not know the table yet.
func TestLearnedAddressIndexKeepsItsSize(t *testing.T) {
	tests := []struct {
		syntax   string
		index    string
		wantAddr string
	}{
		{"InetAddress (SIZE(4))", "4.10.0.9", "4.10.0.9"},
		{"InetAddress (SIZE(8))", "4.10.0.9.0.0.0.5", "4.10.0.9%5"},
		{"InetAddress (SIZE(6))", "4.10.0.9.7.8", "4.10.0.9.7.8"},
		{"InetAddress", "4.10.0.0.9", "10.0.0.9"},
	}

	for _, tt := range tests {
		objects := parseAddressObject(t, tt.syntax)
		oids := make([]*mib.OIDMetadata, 0, len(objects))
		for _, object := range objects {
			oids = append(oids, object)
		}
		known := newCacheWithOIDs(t, oids...)
		entryOID := objects["peerEntry"].OID
		walk := []string{entryOID + ".2." + tt.index + ".179", entryOID + ".3." + tt.index + ".179"}

		fromStore := NewOIDLearner(known.storage)
		fromStore.LearnFromResponses(walk)

		fromCache := NewOIDLearner(nil)
		fromCache.LearnFromResponses(walk)
		fromCache.MergeWithMIBMetadata(known)

		for source, learner := range map[string]*OIDLearner{"store": fromStore, "cache": fromCache} {
			t.Run(tt.syntax+"/"+source, func(t *testing.T) {
				// A change to a returned table must not reach the learner.
				if table := learner.GetLearnedTable(entryOID); len(table.IndexSizes) > 0 {
					table.IndexSizes[0] = 99
				}

				cache := newCacheWithOIDs(t)
				if added := learner.ExportToIndexCache(cache); added != 1 {
					t.Fatalf("exported %d tables, want 1", added)
				}

				labels := cache.ExtractIndexLabels("router1", walk[1])
				if got := labels["peeraddr"]; got != tt.wantAddr {
					t.Errorf("peeraddr = %q, want %q", got, tt.wantAddr)
				}
				if got := labels["peerport"]; got != "179" {
					t.Errorf("peerport = %q, want %q", got, "179")
				}
			})
		}
	}
}

// TestExtractIndexLabelsImpliedStringIndex checks an IMPLIED string index (snmpTargetAddrName) decodes without a length prefix.
func TestExtractIndexLabelsImpliedStringIndex(t *testing.T) {
	entryOID := "1.3.6.1.6.3.12.1.2.1"

	cache := newCacheWithOIDs(t,
		&mib.OIDMetadata{
			OID:          entryOID,
			Name:         "snmpTargetAddrEntry",
			Module:       "SNMP-TARGET-MIB",
			Parent:       "1.3.6.1.6.3.12.1.2",
			IsTableEntry: true,
			Index:        []string{"snmpTargetAddrName"},
			IndexColumns: []mib.IndexColumn{{
				Name:     "snmpTargetAddrName",
				OID:      entryOID + ".1",
				Type:     "SnmpAdminString",
				BaseType: "OctetString",
				Implied:  true,
			}},
		},
		&mib.OIDMetadata{
			OID:      entryOID + ".4",
			Name:     "snmpTargetAddrTimeout",
			Module:   "SNMP-TARGET-MIB",
			Parent:   entryOID,
			IsColumn: true,
		},
	)

	// snmpTargetAddrTimeout for target "test" (0x74 0x65 0x73 0x74).
	labels := cache.ExtractIndexLabels("router1", entryOID+".4.116.101.115.116")

	if got := labels["snmptargetaddrname"]; got != "test" {
		t.Errorf("snmptargetaddrname = %q, want %q", got, "test")
	}

	// Document what the pre-metadata heuristic produced for the same OID.
	if legacy, _ := parseIndexValue([]string{"116", "101", "115", "116"},
		inferTypeFromName("snmpTargetAddrName")); legacy != "116" {
		t.Errorf("name heuristic produced %q, expected the old wrong value %q", legacy, "116")
	}
}

// TestExtractIndexLabelsCompositeIndex proves the fix for a composite index
// whose second column is a length-prefixed octet string. Getting the string
// wrong also misaligns everything after it, so this covers both the value and
// the consumed width.
func TestExtractIndexLabelsCompositeIndex(t *testing.T) {
	entryOID := "1.3.6.1.2.1.31.1.4.1"

	cache := newCacheWithOIDs(t,
		&mib.OIDMetadata{
			OID:          entryOID,
			Name:         "ifRcvAddressEntry",
			Module:       "IF-MIB",
			Parent:       "1.3.6.1.2.1.31.1.4",
			IsTableEntry: true,
			Index:        []string{"ifIndex", "ifRcvAddressAddress"},
			IndexColumns: []mib.IndexColumn{
				{Name: "ifIndex", OID: "1.3.6.1.2.1.2.2.1.1", Type: "InterfaceIndex", BaseType: "Integer32"},
				{Name: "ifRcvAddressAddress", OID: entryOID + ".1", Type: "PhysAddress", BaseType: "OctetString"},
			},
		},
		&mib.OIDMetadata{
			OID:      entryOID + ".2",
			Name:     "ifRcvAddressStatus",
			Module:   "IF-MIB",
			Parent:   entryOID,
			IsColumn: true,
		},
	)

	// ifRcvAddressStatus for interface 3, MAC 00:1a:2b:3c:4d:5e.
	labels := cache.ExtractIndexLabels("router1", entryOID+".2.3.6.0.26.43.60.77.94")

	want := map[string]string{
		"ifindex":             "3",
		"ifrcvaddressaddress": "00:1a:2b:3c:4d:5e",
	}
	for name, value := range want {
		if labels[name] != value {
			t.Errorf("%s = %q, want %q", name, labels[name], value)
		}
	}
}

// TestExtractIndexLabelsFallsBackWithoutIndexColumns covers metadata stored
// before index column types were recorded: no IndexColumns, and the index
// column itself is not in the store either, so only the name heuristic is left.
func TestExtractIndexLabelsFallsBackWithoutIndexColumns(t *testing.T) {
	entryOID := "1.3.6.1.2.1.2.2.1"

	cache := newCacheWithOIDs(t,
		&mib.OIDMetadata{
			OID:          entryOID,
			Name:         "ifEntry",
			Module:       "IF-MIB",
			Parent:       "1.3.6.1.2.1.2.2",
			IsTableEntry: true,
			Index:        []string{"ifIndex"},
		},
		&mib.OIDMetadata{
			OID:      entryOID + ".10",
			Name:     "ifInOctets",
			Module:   "IF-MIB",
			Parent:   entryOID,
			IsColumn: true,
		},
	)

	labels := cache.ExtractIndexLabels("router1", entryOID+".10.5")

	if got := labels["ifindex"]; got != "5" {
		t.Errorf("ifindex = %q, want %q", got, "5")
	}
}

// TestConvertFixedLengthAddressIndex converts a reading of a table indexed by
// InetAddressIPv4 or InetAddressIPv6. Both have a fixed SIZE, so the index is
// the bare octets, whatever type or length the first one looks like.
func TestConvertFixedLengthAddressIndex(t *testing.T) {
	const entryOID = "1.3.6.1.4.1.99999.1.1"

	families := []struct {
		indexType string
		length    int
		rest      string // the octets after the first one
		wantAfter map[string]string
	}{
		{
			indexType: "InetAddressIPv4",
			length:    4,
			rest:      ".4.100.7",
			wantAfter: map[string]string{"1": "1.4.100.7", "2": "2.4.100.7", "4": "4.4.100.7", "16": "16.4.100.7"},
		},
		{
			indexType: "InetAddressIPv6",
			length:    16,
			rest:      ".16.0.0.0.0.0.0.0.0.0.0.0.0.0.9",
			wantAfter: map[string]string{
				"1": "110:0:0:0:0:0:0:9", "2": "210:0:0:0:0:0:0:9",
				"4": "410:0:0:0:0:0:0:9", "16": "1010:0:0:0:0:0:0:9",
			},
		},
	}

	for _, family := range families {
		address := mib.IndexColumn{Name: "peerAddr", Type: family.indexType, BaseType: "OctetString", FixedLength: family.length}
		port := mib.IndexColumn{Name: "peerPort", Type: "Integer32", BaseType: "Integer32"}

		// The MIB parser records the index columns; a learned table has only
		// their types.
		withColumns := &TableIndexInfo{
			EntryOID:     entryOID,
			IndexNames:   []string{address.Name, port.Name},
			IndexTypes:   []string{address.Type, port.Type},
			IndexColumns: []mib.IndexColumn{address, port},
		}
		typesOnly := &TableIndexInfo{
			EntryOID:   entryOID,
			IndexNames: withColumns.IndexNames,
			IndexTypes: withColumns.IndexTypes,
		}

		for source, table := range map[string]*TableIndexInfo{"index columns": withColumns, "index types": typesOnly} {
			for first, want := range family.wantAfter {
				for _, wantPort := range []string{"", "179"} {
					suffix := first + family.rest
					if wantPort != "" {
						suffix += "." + wantPort
					}
					t.Run(strings.Join([]string{family.indexType, source, suffix}, "/"), func(t *testing.T) {
						info := *table
						cache := newTestCache([]*TableIndexInfo{&info}, nil)

						samples := ConvertSNMPResultsWithTableIndexes("router1", []*snmp.Result{{
							OID:       entryOID + ".3." + suffix,
							Type:      gosnmp.Counter32,
							Value:     uint(7),
							Timestamp: time.Now(),
						}}, nil, cache, nil)
						if len(samples) != 1 {
							t.Fatalf("got %d samples, want 1", len(samples))
						}
						if got := samples[0].Labels["peeraddr"]; got != want {
							t.Errorf("peeraddr = %q, want %q", got, want)
						}
						if got := samples[0].Labels["peerport"]; got != wantPort {
							t.Errorf("peerport = %q, want %q", got, wantPort)
						}
					})
				}
			}
		}
	}
}

// TestParseIndexValueShortFixedLengthAddress pins what an index with fewer
// values than its address type has decodes to.
func TestParseIndexValueShortFixedLengthAddress(t *testing.T) {
	tests := []struct {
		name         string
		indexType    string
		parts        []string
		wantValue    string
		wantConsumed int
	}{
		{name: "one IPv4 value", indexType: "InetAddressIPv4", parts: []string{"10"}, wantValue: "", wantConsumed: 1},
		{name: "IPv4 that looks like a length", indexType: "InetAddressIPv4", parts: []string{"4", "0", "0"}, wantValue: "", wantConsumed: 3},
		{name: "IPv4 without a format", indexType: "InetAddressIPv4", parts: []string{"10", "0", "0"}, wantValue: "10", wantConsumed: 1},
		{name: "IPv6 that looks like a length", indexType: "InetAddressIPv6", parts: []string{"16", "0", "0"}, wantValue: "", wantConsumed: 3},
		{name: "IPv6 without a format", indexType: "InetAddressIPv6", parts: []string{"32", "1", "13"}, wantValue: "32", wantConsumed: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, consumed := parseIndexValue(tt.parts, tt.indexType)
			if value != tt.wantValue || consumed != tt.wantConsumed {
				t.Errorf("parseIndexValue(%v) = %q, %d, want %q, %d", tt.parts, value, consumed, tt.wantValue, tt.wantConsumed)
			}
		})
	}
}

// TestDecodeIndexColumnBadAddress covers an address with too few values and a
// zone index that is not made of octets.
func TestDecodeIndexColumnBadAddress(t *testing.T) {
	tests := []struct {
		name         string
		column       mib.IndexColumn
		index        string
		wantValue    string
		wantConsumed int
	}{
		{"short fixed address", mib.IndexColumn{Type: "InetAddress", FixedLength: 4}, "4.1.2", "", 3},
		{"short fixed address of another size", mib.IndexColumn{Type: "InetAddress", FixedLength: 6}, "4.10.0.0.1", "", 5},
		{"fixed IPv4 without its zone", mib.IndexColumn{Type: "InetAddress", FixedLength: 8}, "4.10.0.0.1", "", 5},
		{"zoned IPv4 without its zone", mib.IndexColumn{Type: "InetAddressIPv4z", FixedLength: 8}, "10.0.0.1", "", 4},
		{"zoned IPv6 without its zone", mib.IndexColumn{Type: "InetAddressIPv6z", FixedLength: 20}, "32.1.13.184", "", 4},
		{"zone above an octet", mib.IndexColumn{Type: "InetAddressIPv4z", FixedLength: 8}, "10.0.0.1.0.0.0.256.7", "10.0.0.1.0.0.0.256", 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.column.BaseType = "OctetString"
			value, consumed := decodeIndexColumn(strings.Split(tt.index, "."), tt.column)
			if value != tt.wantValue || consumed != tt.wantConsumed {
				t.Errorf("decodeIndexColumn(%s) = %q, %d, want %q, %d", tt.index, value, consumed, tt.wantValue, tt.wantConsumed)
			}
		})
	}
}

// TestDecodeIndexColumn covers each base type the decoder understands.
func TestDecodeIndexColumn(t *testing.T) {
	tests := []struct {
		name         string
		parts        []string
		column       mib.IndexColumn
		wantValue    string
		wantConsumed int
	}{
		{
			name:         "integer index",
			parts:        []string{"7", "9"},
			column:       mib.IndexColumn{Name: "ifIndex", Type: "InterfaceIndex", BaseType: "Integer32"},
			wantValue:    "7",
			wantConsumed: 1,
		},
		{
			name:         "unsigned index",
			parts:        []string{"42"},
			column:       mib.IndexColumn{Name: "ipNetToMediaIfIndex", Type: "Unsigned32", BaseType: "Unsigned32"},
			wantValue:    "42",
			wantConsumed: 1,
		},
		{
			name:         "enum index",
			parts:        []string{"2", "8"},
			column:       mib.IndexColumn{Name: "ipAddressAddrType", Type: "InetAddressType", BaseType: "Enum"},
			wantValue:    "2",
			wantConsumed: 1,
		},
		{
			name:         "ipaddress renders dotted quad",
			parts:        []string{"198", "51", "100", "101", "22"},
			column:       mib.IndexColumn{Name: "tcpConnLocalAddress", Type: "IpAddress", BaseType: "OctetString", FixedLength: 4},
			wantValue:    "198.51.100.101",
			wantConsumed: 4,
		},
		{
			name:         "inetaddress keeps type and length prefix handling",
			parts:        []string{"1", "4", "203", "0", "113", "1"},
			column:       mib.IndexColumn{Name: "cbgpPeer2RemoteAddr", Type: "InetAddress", BaseType: "OctetString"},
			wantValue:    "203.0.113.1",
			wantConsumed: 6,
		},
		{
			name:         "length prefixed printable string",
			parts:        []string{"3", "97", "98", "99", "5"},
			column:       mib.IndexColumn{Name: "hrFSMountPoint", Type: "InternationalDisplayString", BaseType: "OctetString"},
			wantValue:    "abc",
			wantConsumed: 4,
		},
		{
			name:         "implied string consumes the remainder",
			parts:        []string{"97", "98", "99", "100"},
			column:       mib.IndexColumn{Name: "snmpTargetAddrName", Type: "SnmpAdminString", BaseType: "OctetString", Implied: true},
			wantValue:    "abcd",
			wantConsumed: 4,
		},
		{
			name:         "fixed length string carries no prefix",
			parts:        []string{"0", "26", "43", "60", "77", "94", "1"},
			column:       mib.IndexColumn{Name: "docsIfCmtsCmStatusMacAddress", Type: "MacAddress", BaseType: "OctetString", FixedLength: 6},
			wantValue:    "00:1a:2b:3c:4d:5e",
			wantConsumed: 6,
		},
		{
			name:         "length prefixed object identifier",
			parts:        []string{"3", "1", "3", "6", "9"},
			column:       mib.IndexColumn{Name: "sysORID", Type: "ObjectIdentifier", BaseType: "ObjectIdentifier"},
			wantValue:    "1.3.6",
			wantConsumed: 4,
		},
		{
			name:         "implied object identifier",
			parts:        []string{"1", "3", "6", "1"},
			column:       mib.IndexColumn{Name: "sysORID", Type: "ObjectIdentifier", BaseType: "ObjectIdentifier", Implied: true},
			wantValue:    "1.3.6.1",
			wantConsumed: 4,
		},
		{
			name:         "empty string index",
			parts:        []string{"0", "5"},
			column:       mib.IndexColumn{Name: "snmpTargetAddrName", Type: "SnmpAdminString", BaseType: "OctetString"},
			wantValue:    "",
			wantConsumed: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, consumed := decodeIndexColumn(tt.parts, tt.column)
			if value != tt.wantValue {
				t.Errorf("value = %q, want %q", value, tt.wantValue)
			}
			if consumed != tt.wantConsumed {
				t.Errorf("consumed = %d, want %d", consumed, tt.wantConsumed)
			}
		})
	}
}

// TestDecodeIndexColumnBadInput covers truncated and unusable input: the
// decoder must consume what is there and report an empty value rather than
// index out of range or claim to have consumed more than it saw.
func TestDecodeIndexColumnBadInput(t *testing.T) {
	tests := []struct {
		name         string
		parts        []string
		column       mib.IndexColumn
		wantValue    string
		wantConsumed int
	}{
		{
			name:         "no parts",
			parts:        nil,
			column:       mib.IndexColumn{Name: "ifIndex", BaseType: "Integer32"},
			wantValue:    "",
			wantConsumed: 0,
		},
		{
			name:         "string truncated after length prefix",
			parts:        []string{"6", "97", "98"},
			column:       mib.IndexColumn{Name: "snmpTargetAddrName", Type: "SnmpAdminString", BaseType: "OctetString"},
			wantValue:    "",
			wantConsumed: 3,
		},
		{
			name:         "fixed length longer than remaining parts",
			parts:        []string{"10", "0"},
			column:       mib.IndexColumn{Name: "tcpConnLocalAddress", Type: "IpAddress", BaseType: "OctetString", FixedLength: 4},
			wantValue:    "",
			wantConsumed: 2,
		},
		{
			name:         "non numeric length prefix",
			parts:        []string{"x", "97"},
			column:       mib.IndexColumn{Name: "snmpTargetAddrName", Type: "SnmpAdminString", BaseType: "OctetString"},
			wantValue:    "",
			wantConsumed: 2,
		},
		{
			name:         "unknown base type falls back to the name heuristic",
			parts:        []string{"12", "13"},
			column:       mib.IndexColumn{Name: "someIndex"},
			wantValue:    "12",
			wantConsumed: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, consumed := decodeIndexColumn(tt.parts, tt.column)
			if value != tt.wantValue {
				t.Errorf("value = %q, want %q", value, tt.wantValue)
			}
			if consumed != tt.wantConsumed {
				t.Errorf("consumed = %d, want %d", consumed, tt.wantConsumed)
			}
		})
	}
}

// TestRenderOctets checks the two renderings of a string index: readable text
// when every octet is printable, hex otherwise.
func TestRenderOctets(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "printable", parts: []string{"101", "116", "104", "48"}, want: "eth0"},
		{name: "binary", parts: []string{"0", "26", "255"}, want: "00:1a:ff"},
		{name: "empty", parts: nil, want: ""},
		// The same text-or-hex rule mib.FormatOctets applies to values, so a
		// padded index name reads as its name and an all-NUL one still reads
		// as something rather than vanishing.
		{name: "NUL padded text", parts: []string{"101", "116", "104", "48", "0", "0"}, want: "eth0"},
		{name: "all NUL", parts: []string{"0", "0"}, want: "00:00"},
		{name: "embedded NUL is binary", parts: []string{"97", "0", "98"}, want: "61:00:62"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := renderOctets(tt.parts); got != tt.want {
				t.Errorf("renderOctets(%v) = %q, want %q", tt.parts, got, tt.want)
			}
		})
	}
}

// TestRenderOctetsBadInput verifies that sub-identifiers which are not octets
// are left as they came off the wire instead of being silently truncated.
func TestRenderOctetsBadInput(t *testing.T) {
	if got := renderOctets([]string{"1", "300"}); got != "1.300" {
		t.Errorf("out of range octet: got %q, want %q", got, "1.300")
	}
	if got := renderOctets([]string{"1", "abc"}); got != "1.abc" {
		t.Errorf("non numeric octet: got %q, want %q", got, "1.abc")
	}
}

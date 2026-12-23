//go:build !fips

package testsupport

// PollableDiscoveryRequests is how many requests a client sends an answering
// agent before its first operation: SNMPv2c has no engine to discover.
const PollableDiscoveryRequests = 0

// PollableAccess is SNMPv2c in the ordinary build.
func PollableAccess() Access {
	return Access{SNMPVersion: "2c", Community: "public"}
}

// NewPollableEngine returns nil: an SNMPv2c agent has no SNMPv3 engine.
func NewPollableEngine() (*USMEngine, error) {
	return nil, nil
}

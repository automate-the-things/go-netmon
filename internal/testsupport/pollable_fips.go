//go:build fips

package testsupport

import "github.com/gosnmp/gosnmp"

// PollableDiscoveryRequests is how many requests a client sends an answering
// agent before its first operation: SNMPv3 asks for the engine once.
const PollableDiscoveryRequests = 1

// PollableAccess is SNMPv3 authNoPriv in the FIPS build; see SNMPv3PrivacyRefused.
func PollableAccess() Access {
	return Access{
		SNMPVersion:  "3",
		Username:     "pollable",
		AuthProtocol: "SHA256",
		AuthPassword: "pollable-passphrase",
	}
}

// NewPollableEngine returns the engine of an agent that knows the PollableAccess user.
func NewPollableEngine() (*USMEngine, error) {
	access := PollableAccess()
	return NewUSMEngine(SNMPv3User{
		Name:           access.Username,
		AuthProtocol:   gosnmp.SHA256,
		AuthPassphrase: access.AuthPassword,
		PrivProtocol:   gosnmp.NoPriv,
	})
}

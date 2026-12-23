//go:build fips

package snmp

import (
	"errors"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
)

// An SNMPv1 or v2c device gets no client, so its community never reaches the wire.
func TestFIPSClientRefusesCommunityVersions(t *testing.T) {
	for _, version := range []string{"1", "2c"} {
		t.Run(version, func(t *testing.T) {
			agent := newTestAgent(t, systemGroup()...)

			client, err := NewClient(agentDeviceVersion(t, agent, version), agentTimeout, 0)
			if client != nil {
				t.Cleanup(func() { _ = client.Close() })
				_ = client.Connect()
				_, _ = client.Get(sysDescrOID)
			}

			var refused *snmppolicy.RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("NewClient = %T (%v), want *snmppolicy.RefusedError", err, err)
			}
			if refused.Field != snmppolicy.FieldVersion || refused.Value != version {
				t.Errorf("refused %s %q, want %s %q", refused.Field, refused.Value, snmppolicy.FieldVersion, version)
			}
			if got := agent.requests.Load(); got != 0 {
				t.Errorf("the agent received %d requests, want none", got)
			}
		})
	}
}

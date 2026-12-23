package testsupport

import "github.com/gosnmp/gosnmp"

// Access is how a device is reached, as the plain strings a device
// configuration takes.
type Access struct {
	SNMPVersion  string
	Community    string
	Username     string
	AuthProtocol string
	AuthPassword string
	PrivProtocol string
	PrivPassword string
}

// NewPollableAgent starts an agent that answers PollableAccess, for a test
// that needs a device this build can poll and does not care how. The caller
// closes it.
func NewPollableAgent(objects ...gosnmp.SnmpPDU) (*SNMPAgent, error) {
	engine, err := NewPollableEngine()
	if err != nil {
		return nil, err
	}
	return startAgent(engine, objects)
}

//go:build !fips

package poller

import (
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

func v2cSealedAgent(t *testing.T, sysName string) *testsupport.SNMPAgent {
	t.Helper()
	agent := pollingAgent(t, sysName)
	agent.RequireCommunity(sealedCommunity)
	return agent
}

func v2cSealedDevice(name string, agent *testsupport.SNMPAgent) config.Device {
	device := agentDevice(name, agent)
	device.Community = sealedCommunity
	device.PollInterval = 3600 // one poll is all these tests need
	return device
}

func TestPollerPollsV2cAndV3WithSealedCredentials(t *testing.T) {
	t.Parallel()

	v2c := v2cSealedAgent(t, "v2c-device")
	v3 := v3SealedAgent(t, "v3-device")
	pollWithSealedCredentials(t,
		map[string]*testsupport.SNMPAgent{"v2c-device": v2c, "v3-device": v3},
		v2cSealedDevice("v2c-device", v2c), v3SealedDevice("v3-device", v3))
}

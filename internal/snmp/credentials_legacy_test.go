//go:build !fips

package snmp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

func TestV2cPollUsesTheSealedCommunity(t *testing.T) {
	agent := newConfiguredAgent(t, func(a *testAgent) { a.community = "s3cret" }, systemGroup()...)
	device := agentDevice(t, agent)
	device.Community = "s3cret"

	client, err := NewClient(device, agentTimeout, 0)
	require.NoError(t, err)
	require.NoError(t, client.Connect())
	t.Cleanup(func() { _ = client.Close() })
	assertScrubbed(t, client)

	res, err := client.Get(sysDescrOID)
	require.NoError(t, err)
	assert.NotNil(t, res.Value)
	assert.Zero(t, agent.rejected.Load())
	assertScrubbed(t, client)
}

func TestV2cWrongSealedCommunityIsRejected(t *testing.T) {
	agent := newConfiguredAgent(t, func(a *testAgent) { a.community = "s3cret" }, systemGroup()...)
	device := agentDevice(t, agent)
	device.Community = "wrong"

	client, err := NewClient(device, agentTimeout, 0)
	require.NoError(t, err)
	require.NoError(t, client.Connect())
	t.Cleanup(func() { _ = client.Close() })

	_, err = client.Get(sysDescrOID)
	assert.Error(t, err)
	assert.NotZero(t, agent.rejected.Load(), "the agent saw the wrong community")
	assertScrubbed(t, client)
}

func TestNewClientWithCredentialsNeedsASealedCommunity(t *testing.T) {
	device := &config.Device{Name: "r1", Address: "127.0.0.1", SNMPVersion: "2c"}
	_, err := NewClientWithCredentials(device, nil, agentTimeout, 0)
	assert.Error(t, err, "a v2c device needs a sealed community")
}

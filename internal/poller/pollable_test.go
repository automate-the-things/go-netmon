package poller

import (
	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// pollableDevice is an enabled device with SNMP settings this build accepts,
// the ones a testsupport.NewPollableAgent answers.
func pollableDevice(name, address string) *config.Device {
	access := testsupport.PollableAccess()
	return &config.Device{
		Name:         name,
		Address:      address,
		SNMPVersion:  access.SNMPVersion,
		Community:    access.Community,
		Username:     access.Username,
		AuthProtocol: access.AuthProtocol,
		AuthPassword: access.AuthPassword,
		PrivProtocol: access.PrivProtocol,
		PrivPassword: access.PrivPassword,
		Enabled:      true,
	}
}

// pollableDeviceConfig is a pollableDevice as the web UI sends it; mutate, when
// set, changes it first.
func pollableDeviceConfig(name, address string, mutate func(*DeviceConfig)) DeviceConfig {
	device := pollableDevice(name, address)
	synced := DeviceConfig{
		Name:         device.Name,
		Address:      device.Address,
		SNMPVersion:  device.SNMPVersion,
		Community:    device.Community,
		Username:     device.Username,
		AuthProtocol: device.AuthProtocol,
		AuthPassword: device.AuthPassword,
		PrivProtocol: device.PrivProtocol,
		PrivPassword: device.PrivPassword,
		PollInterval: 30,
		Enabled:      device.Enabled,
		Profile:      "default",
	}
	if mutate != nil {
		mutate(&synced)
	}
	return synced
}

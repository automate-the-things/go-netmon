package api

import (
	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// pollableDevice is an enabled device with SNMP settings this build accepts.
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
		PollInterval: 60,
		Enabled:      true,
	}
}

// pollableRequest registers a pollableDevice; mutate, when set, changes it first.
func pollableRequest(name, address string, mutate func(*RegisterDeviceRequest)) RegisterDeviceRequest {
	device := pollableDevice(name, address)
	req := RegisterDeviceRequest{
		Name:         device.Name,
		Address:      device.Address,
		SNMPVersion:  device.SNMPVersion,
		Community:    device.Community,
		Username:     device.Username,
		AuthProtocol: device.AuthProtocol,
		AuthPassword: device.AuthPassword,
		PrivProtocol: device.PrivProtocol,
		PrivPassword: device.PrivPassword,
		PollInterval: device.PollInterval,
		Enabled:      device.Enabled,
	}
	if mutate != nil {
		mutate(&req)
	}
	return req
}

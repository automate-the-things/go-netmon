package config

import "testing"

func TestScrubCredentialsLeavesNoSecretInTheConfig(t *testing.T) {
	cfg := &Config{Devices: []Device{
		{Name: "r1", SNMPVersion: "2c", Community: "c0mm"},
		{Name: "r2", SNMPVersion: "3", Username: "u", AuthPassword: "a", PrivPassword: "p", AuthProtocol: "SHA"},
	}}

	cfg.ScrubCredentials()

	for _, d := range cfg.Devices {
		if d.Community != "" || d.AuthPassword != "" || d.PrivPassword != "" {
			t.Errorf("device %s still holds a credential: %+v", d.Name, d)
		}
	}
	if cfg.Devices[1].Username != "u" || cfg.Devices[1].AuthProtocol != "SHA" {
		t.Error("non-secret fields were scrubbed too")
	}
}

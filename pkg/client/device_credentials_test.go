package client

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestDeviceDecodesCredentialSetFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, body            string
		community, auth, priv bool
	}{
		{"v2c", `{"id":1,"community_set":true,"auth_password_set":false,"priv_password_set":false}`, true, false, false},
		{"v3", `{"id":1,"community_set":false,"auth_password_set":true,"priv_password_set":true}`, false, true, true},
		{"absent", `{"id":1}`, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			})
			device, err := c.GetDevice(context.Background(), 1)
			if err != nil {
				t.Fatalf("GetDevice: %v", err)
			}
			if device.CommunitySet != tt.community || device.AuthPasswordSet != tt.auth ||
				device.PrivPasswordSet != tt.priv {
				t.Errorf("flags = %v %v %v, want %v %v %v",
					device.CommunitySet, device.AuthPasswordSet, device.PrivPasswordSet,
					tt.community, tt.auth, tt.priv)
			}
		})
	}
}

// TestUpdateDeviceOmitsUnsetCredentials sends back a device as it was read: an
// omitted credential is what tells the server to keep the stored one.
func TestUpdateDeviceOmitsUnsetCredentials(t *testing.T) {
	t.Parallel()

	var sent map[string]any
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decoding the request: %v", err)
		}
		_, _ = w.Write([]byte(`{"id":1}`))
	})

	device := Device{
		ID: 1, Name: "core-01", Address: "192.0.2.1", SNMPVersion: "v3", Port: 161,
		AuthPasswordSet: true, PrivPasswordSet: true, PrivPassword: "replacement",
	}
	if _, err := c.UpdateDevice(context.Background(), 1, device); err != nil {
		t.Fatalf("UpdateDevice: %v", err)
	}
	for _, field := range []string{"community", "auth_password"} {
		if value, present := sent[field]; present {
			t.Errorf("the request carries %s = %v, want it omitted", field, value)
		}
	}
	if sent["priv_password"] != "replacement" {
		t.Errorf("priv_password = %v, want the one that was set", sent["priv_password"])
	}
}

package main

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

const (
	testOID = "1.3.6.1.2.1.2.2.1.10"

	// minimalConfig is what a configuration needs to be valid.
	minimalConfig = "prometheus:\n  remote_write_url: http://prometheus:9090/api/v1/write\n"
)

// writeConfig writes a configuration file and names it in CONFIG_PATH.
func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv(config.ConfigPathEnvVar, path)
}

// writeStore creates a store that holds testOID under the given name.
func writeStore(t *testing.T, path, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	store, err := storage.New(path)
	require.NoError(t, err)
	require.NoError(t, store.StoreOID(&mib.OIDMetadata{OID: testOID, Name: name, Module: "IF-MIB", Type: "Counter32"}))
	require.NoError(t, store.Close())
}

func TestStoragePath(t *testing.T) {
	t.Run("the configured path", func(t *testing.T) {
		writeConfig(t, filepath.Join(t.TempDir(), "config.yaml"), minimalConfig+"mib:\n  storage_path: /srv/store\n")
		got, err := storagePath("")
		require.NoError(t, err)
		assert.Equal(t, "/srv/store", got)
	})

	t.Run("the flag beats the configured path", func(t *testing.T) {
		writeConfig(t, filepath.Join(t.TempDir(), "config.yaml"), minimalConfig+"mib:\n  storage_path: /srv/store\n")
		got, err := storagePath("/srv/other")
		require.NoError(t, err)
		assert.Equal(t, "/srv/other", got)
	})

	t.Run("the default without a configuration file", func(t *testing.T) {
		t.Setenv(config.ConfigPathEnvVar, filepath.Join(t.TempDir(), "absent.yaml"))
		got, err := storagePath("")
		require.NoError(t, err)
		assert.Equal(t, "./data/mib-storage", got)
	})

	t.Run("an unreadable configuration is an error", func(t *testing.T) {
		writeConfig(t, filepath.Join(t.TempDir(), "config.yaml"), "mib: [")
		_, err := storagePath("")
		require.ErrorContains(t, err, "-storage")
	})

	t.Run("the flag needs no usable configuration", func(t *testing.T) {
		writeConfig(t, filepath.Join(t.TempDir(), "config.yaml"), "mib: [")
		got, err := storagePath("/srv/other")
		require.NoError(t, err)
		assert.Equal(t, "/srv/other", got)
	})
}

// TestRunInTheContainerLayout has the container's layout: the working directory
// is the application's, the configuration is in config/ below it and the
// relative mib.storage_path must not resolve against config/.
func TestRunInTheContainerLayout(t *testing.T) {
	app := t.TempDir()
	t.Chdir(app)
	writeConfig(t, filepath.Join(app, "config", "config.yaml"), minimalConfig+"mib:\n  storage_path: ./data/mib-storage\n")
	writeStore(t, filepath.Join(app, "data", "mib-storage"), "configured")
	other := filepath.Join(t.TempDir(), "store")
	writeStore(t, other, "named")

	var out bytes.Buffer
	require.NoError(t, run(&out, "", testOID))
	assert.Contains(t, out.String(), "Name: configured\n")

	out.Reset()
	require.NoError(t, run(&out, other, testOID))
	assert.Contains(t, out.String(), "Name: named\n")
}

func TestRunDoesNotCreateAMissingStore(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")

	require.ErrorIs(t, run(io.Discard, missing, testOID), fs.ErrNotExist)
	assert.NoDirExists(t, missing)
}

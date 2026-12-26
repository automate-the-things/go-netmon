// Command check-oid prints the stored metadata for a single OID, for
// inspecting what an import actually put in the MIB store.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

func main() {
	storageFlag := flag.String("storage", "", "Path to the MIB store (default: mib.storage_path of the configuration)")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: check-oid [-storage <path>] <oid>")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("Usage: check-oid [-storage <path>] <oid>")
	}
	if err := run(os.Stdout, *storageFlag, flag.Arg(0)); err != nil {
		log.Fatal(err)
	}
}

// storagePath returns the store to open: the flag when it is set, otherwise
// the configured mib.storage_path. Without a configuration file it is the
// default path. As in the poller, a relative path is relative to the working
// directory, which is /app in the container.
func storagePath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}

	cfg, err := config.Load()
	if errors.Is(err, fs.ErrNotExist) {
		cfg = &config.Config{}
		config.ApplyDefaults(cfg)
	} else if err != nil {
		return "", fmt.Errorf("failed to find the MIB store, name it with -storage: %w", err)
	}

	return cfg.MIB.StoragePath, nil
}

// run is separate from main so that the deferred close still runs when the
// lookup fails; log.Fatal in main would skip it.
func run(out io.Writer, storageFlag, oid string) error {
	path, err := storagePath(storageFlag)
	if err != nil {
		return err
	}
	// Opening a path that does not exist would create an empty store there.
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no MIB store: %w", err)
	}

	store, err := storage.New(path)
	if err != nil {
		return fmt.Errorf("failed to open storage %s: %w", path, err)
	}
	// Read-only use: closing has nothing left to flush.
	defer func() { _ = store.Close() }()

	metadata, err := store.GetOID(oid)
	if err != nil {
		return fmt.Errorf("failed to get OID %s: %w", oid, err)
	}

	_, err = fmt.Fprintf(out,
		"OID: %s\nName: %s\nModule: %s\nType: %s\nIsCounter(): %v\nIsGauge(): %v\nIsColumn: %v\nIsScalar: %v\nPollable: %v\n",
		metadata.OID, metadata.Name, metadata.Module, metadata.Type,
		metadata.IsCounter(), metadata.IsGauge(), metadata.IsColumn, metadata.IsScalar, metadata.Pollable)

	return err
}

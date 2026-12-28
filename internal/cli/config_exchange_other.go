//go:build !linux

package cli

import (
	"errors"
	"os"
)

// exchangeFiles reports that this system has no exchange of two files.
func exchangeFiles(*os.Root, string, string) error {
	return errors.ErrUnsupported
}

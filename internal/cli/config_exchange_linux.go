package cli

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// exchangeFiles swaps two files of dir in one step. The error is
// errors.ErrUnsupported if the file system cannot do that.
func exchangeFiles(dir *os.Root, first, second string) error {
	opened, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = opened.Close() }()

	fd := int(opened.Fd()) // #nosec G115 -- a descriptor is a small number
	err = unix.Renameat2(fd, first, fd, second, unix.RENAME_EXCHANGE)
	if errors.Is(err, unix.EINVAL) {
		// The answer of a file system that does not know the flag.
		err = errors.ErrUnsupported
	}
	if err != nil {
		return &os.LinkError{Op: "exchange", Old: first, New: second, Err: err}
	}
	return nil
}

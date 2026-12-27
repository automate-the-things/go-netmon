package storage

import (
	"errors"
	"fmt"
	"strconv"
)

// Errors for a record or an assignment that is not stored. Check them with
// errors.Is.
var (
	ErrDeviceNotFound             = errors.New("device not found")
	ErrMIBNotFound                = errors.New("MIB not found")
	ErrProfileNotFound            = errors.New("profile not found")
	ErrMIBNotAssignedToDevice     = errors.New("MIB not assigned to device")
	ErrMIBNotAssignedToProfile    = errors.New("MIB not assigned to profile")
	ErrProfileNotAssignedToDevice = errors.New("profile not assigned to device")
)

// errDeviceProfileNotFound is ErrProfileNotFound in the words the profile
// endpoints answer with.
var errDeviceProfileNotFound = fmt.Errorf("device %w", ErrProfileNotFound)

// errKeyNotFound reports that getJSON was asked for an absent key.
var errKeyNotFound = errors.New("key not found")

// recordError turns a getJSON failure into notFound when the record is absent,
// and into the read failure, prefixed with op, otherwise.
func recordError(err, notFound error, op string) error {
	if errors.Is(err, errKeyNotFound) {
		return notFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

// AssignmentNotFoundError reports that a MIB is not assigned to the device or
// profile whose assignment was requested.
type AssignmentNotFoundError struct {
	Kind    string // "device" or "profile"
	OwnerID int64
	MIBID   int64
}

func (e *AssignmentNotFoundError) Error() string {
	return "storage: MIB " + strconv.FormatInt(e.MIBID, 10) +
		" is not assigned to " + e.Kind + " " + strconv.FormatInt(e.OwnerID, 10)
}

// AssignmentKeyError reports a join row key that could not be parsed.
type AssignmentKeyError struct {
	Key string
}

func (e *AssignmentKeyError) Error() string {
	return "storage: malformed assignment key " + strconv.Quote(e.Key)
}

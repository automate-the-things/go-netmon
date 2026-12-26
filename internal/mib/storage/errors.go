// Copyright (c) 2026 Jeremy Hahn
// Copyright (c) 2026 Automate The Things, LLC
//
// This file is part of go-netmon.
//
// go-netmon is dual-licensed:
//
// 1. GNU Affero General Public License v3.0 (AGPL-3.0)
//    See LICENSE file or visit https://www.gnu.org/licenses/agpl-3.0.html
//
// 2. Commercial License
//    Contact licensing@automatethethings.com for commercial licensing options.

package storage

import "fmt"

// ModuleRequiredError reports an operation that is scoped to a single module
// but was given no module name.
type ModuleRequiredError struct {
	Op string
}

func (e *ModuleRequiredError) Error() string {
	return fmt.Sprintf("mib/storage: %s requires a module name", e.Op)
}

// WriteError reports a failed write to the underlying key/value store.
type WriteError struct {
	Op    string
	Cause error
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("mib/storage: %s failed: %v", e.Op, e.Cause)
}

func (e *WriteError) Unwrap() error {
	return e.Cause
}

// IndexError reports a failure to read or rebuild the module OID index.
type IndexError struct {
	Module string
	Op     string
	Cause  error
}

func (e *IndexError) Error() string {
	return fmt.Sprintf("mib/storage: module index %s for %s failed: %v", e.Op, e.Module, e.Cause)
}

func (e *IndexError) Unwrap() error {
	return e.Cause
}

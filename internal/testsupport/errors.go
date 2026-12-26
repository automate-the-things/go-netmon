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

package testsupport

// RepoRootError reports a failure to locate the repository root.
type RepoRootError struct {
	Reason string
}

func (e *RepoRootError) Error() string {
	return "testsupport: locate repository root: " + e.Reason
}

// SNMPAgentListenError reports a failure to bind the in-process SNMP agent's
// loopback socket.
type SNMPAgentListenError struct {
	Err error
}

// USMKeyError reports a test SNMPv3 user whose keys could not be derived.
type USMKeyError struct {
	Err error
}

func (e *USMKeyError) Error() string { return "testsupport: derive SNMPv3 user keys: " + e.Err.Error() }

func (e *USMKeyError) Unwrap() error { return e.Err }

// USMRejectedError reports an SNMPv3 request the test agent refused: it did
// not authenticate, or decrypt, under the agent's user.
type USMRejectedError struct {
	Err error
}

func (e *USMRejectedError) Error() string {
	return "testsupport: SNMPv3 request rejected: " + e.Err.Error()
}

func (e *USMRejectedError) Unwrap() error { return e.Err }

func (e *SNMPAgentListenError) Error() string {
	return "testsupport: listen for snmp agent: " + e.Err.Error()
}

func (e *SNMPAgentListenError) Unwrap() error { return e.Err }

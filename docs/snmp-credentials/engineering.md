# SNMP credentials engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The packages that hold SNMP credentials in the poller. The design and its limits
are in [architecture.md](architecture.md).

## `internal/credential`

| Symbol | Purpose |
|---|---|
| `Sealer` (`credential.go:23`) | the interface that netmon code depends on |
| `Default` (:37) | the only constructor of a go-enclave sealer |
| `Secret` (:62) | one sealed value |
| `Seal` (:69), `SealString` (:90) | seal a value |
| `Secret.Use` (:97), `UseAll` (:143) | open one or several values for the length of a callback |
| `Secret.Destroy` (:116) | destroy the value |
| `LockedBudget` (`budget.go:43`), `ProcessBudget` (:105) | bound the locked memory in use |

When go-enclave cannot be initialized, `Default` returns a sealer that refuses
every seal.

| Error | Meaning |
|---|---|
| `SealError`, `OpenError` | the provider refused the operation |
| `LockedMemoryError` | the locked-memory limit cannot hold one open; unwraps to `ErrLockedMemoryTooSmall` |
| `ErrNoSealer` | no sealer was given |

## `internal/snmp`

| Symbol | Purpose |
|---|---|
| `SealCredentials` (`credentials.go:35`) | seals a device's secrets and blanks the clear-text fields |
| `Credentials.Destroy` (:85) | destroys them |
| `NewClientWithCredentials` (`client.go:64`) | a client that borrows sealed credentials |
| `NewClient` (:34) | a client that seals its own copy of a device's secrets |
| `CredentialError` | names the device and the field; wraps the cause |

`poller.WithSealer` (`internal/poller/poller.go:90`) injects a sealer.

## Invariants

- `SealCredentials` changes the device only when every secret is sealed.
- `SealCredentials` refuses a device whose secrets could never be opened within
  the locked-memory limit, so the failure appears when the device is added.
- Between requests, no string or byte slice reachable from the poller holds a
  secret.
- A request with destroyed credentials returns a `*snmp.CredentialError` that
  wraps `enclave.ErrEnclaveDestroyed`.

## Configuration

There is no setting. The locked-memory limit comes from the environment:

| Deployment | Source |
|---|---|
| systemd | `LimitMEMLOCK=16M` in `deploy/go-netmon.service` and `deploy/go-netmon-webui.service` |
| Docker Compose | the `memlock` limit in `docker-compose.yml` and `docker-compose.prod.yml` |

## Tests

| Test | Guards |
|---|---|
| `TestPollerPollsV3WithSealedCredentials` | SNMPv3 polling works, and no secret is reachable from the poller |
| `TestPollerPollsV2cAndV3WithSealedCredentials` | the same with an SNMPv2c device beside it; not in a FIPS build |
| `TestRemovingADeviceDestroysItsSealedCredentials` | removal destroys the credentials |
| `TestAddDeviceFailsWhenItsCredentialsCannotBeSealed` | there is no clear-text fallback |
| `TestSealCredentialsTakesTheSecretsOffTheDevice` | the clear-text fields are blanked |
| `TestDestroyedCredentialsRefuseTheRequest` | nothing is sent after destruction |

The tests are in `internal/poller/credentials_test.go`,
`internal/poller/credentials_legacy_test.go` and
`internal/snmp/credentials_test.go`. The locked-memory rules are tested in
`internal/snmp/credentials_budget_test.go`.

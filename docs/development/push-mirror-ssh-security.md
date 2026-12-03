# Repository-scoped SSH identities for push mirrors

## Status and scope

This document describes the SSH push-mirror implementation on
`scorpion81/gitea`, branch `feature/ssh-push-mirror-dns`. It documents the
feature-specific changes relative to the synchronized upstream base
`go-gitea/gitea` commit `41f571bf3451d97829b722c847881d8fed3d6ee5`.

The feature adds repository-scoped Ed25519 identities for outgoing SSH push
mirrors and hardens the SSH destination validation and Git transport against
DNS rebinding, host-key substitution, identity leakage, and destination changes
through Git configuration.

The branch also changes `.github/workflows/pull-db-tests.yml` to manual
dispatch only. The upstream merge itself is synchronization history, not part
of the feature design.

## 1. User-facing functionality

### 1.1 Repository SSH identity management

A repository administrator can open **Repository settings → Push mirror SSH
identities**.

The page allows an administrator to:

- Generate a new Ed25519 key pair with a repository-specific name.
- Copy the generated public key and its SHA-256 fingerprint.
- Delete an identity that is not assigned to a push mirror.

The private key is never displayed. It is stored encrypted in the database.
The public key must be installed on the destination Git server, normally in the
remote account's `authorized_keys`.

Each identity belongs to exactly one repository. The same identity cannot be
selected by a different repository.

### 1.2 Assigning an identity to a push mirror

When creating or editing an SSH push mirror in the repository settings, the
administrator can select one of that repository's identities.

The selection is stored on the push-mirror record as `SSHKeyID`.

- `SSHKeyID = 0`: use the existing Gitea SSH configuration and its eligible
  identity files under Gitea's configured Git home.
- A non-zero `SSHKeyID`: use only the selected repository-scoped identity.

An SSH identity cannot be selected for HTTP, HTTPS, Git, or local-file mirrors.
The server validates this both in the settings handler and in the model layer.

The edit dialog also permits changing the selected identity when changing the
mirror interval.

### 1.3 API behavior

The existing push-mirror API continues to validate SSH destinations and uses
the hardened transport during synchronization. The current API create option
does not expose selection of a repository-scoped SSH identity; API-created
mirrors therefore retain `SSHKeyID = 0` and use the existing Gitea SSH
configuration. Identity creation, listing, assignment, and deletion are
currently exposed through repository settings, not a new REST API.

## 2. Database model and migration

### 2.1 New model: `PushMirrorSSHKey`

File: `models/repo/pushmirror_ssh_key.go`

The new table stores:

| Field | Purpose |
| --- | --- |
| `ID` | Primary key |
| `RepoID` | Owning repository; indexed |
| `Name` | Repository-local display name; unique together with `RepoID` |
| `EncryptedPrivateKey` | Authenticated-encrypted OpenSSH private-key text |
| `PublicKey` | OpenSSH authorized-key representation |
| `Fingerprint` | SHA-256 SSH public-key fingerprint |
| `CreatedUnix` | Creation timestamp |

The private key must only be stored in `EncryptedPrivateKey`. The model's
lookup methods always include both the repository ID and key ID, preventing
cross-repository selection.

### 2.2 Push-mirror model extension

File: `models/repo/pushmirror.go`

`PushMirror` gains `SSHKeyID`, an indexed integer column. Zero means no
repository-scoped identity is selected.

Creation and identity assignment use transactional model functions:

- `CreatePushMirror`
- `UpdatePushMirrorSettings`

Both verify that a non-zero identity belongs to the same repository and
coordinate with identity deletion using a database lock.

### 2.3 Schema migration

Files:

- `modelmigration/migrations.go`
- `modelmigration/v29/v376.go`

Migration v376 creates the `PushMirrorSSHKey` table and adds the
`ssh_key_id` column to `PushMirror`. Existing push mirrors receive the
zero/default value and continue to use the existing Gitea SSH configuration.
No existing SSH private key is automatically imported into the new table.

## 3. Private-key generation and encryption

File: `modules/secret/ssh.go`

### 3.1 Key generation

New identities use Ed25519. The private key is marshaled in OpenSSH private-key
format. The public key is returned in OpenSSH authorized-key format and its
fingerprint is calculated with the SSH SHA-256 fingerprint function.

### 3.2 At-rest encryption

The implementation uses AES-256-GCM authenticated encryption:

1. SHA-256 derives a 32-byte AES key from the configured Gitea
   `security.SECRET_KEY`.
2. A fresh cryptographically random GCM nonce is generated for each
   encryption.
3. The nonce and authenticated ciphertext are stored using a versioned
   `gitea-ssh-private-key:v1:` prefix and Base64 encoding.
4. Fixed associated data (`gitea:ssh-private-key:v1`) binds the ciphertext to
   this format.

Decryption rejects an empty secret, an unknown format, malformed Base64,
truncated ciphertext, and authentication failures. There is deliberately no
fallback to the legacy secret-decryption format.

### 3.3 SECRET_KEY requirement

A configured `security.SECRET_KEY` is mandatory to create or use a
repository-scoped identity. Gitea's built-in fallback secret is explicitly not
accepted for this purpose.

Operators must keep `SECRET_KEY` stable and backed up. Changing it without a
supported re-encryption/rotation procedure makes already stored SSH identities
undecryptable. Back up the configuration secret with the database.

## 4. SSH destination validation and DNS-rebinding protection

Files:

- `services/migrations/migrate.go`
- `modules/egress/policy/policy.go`

### 4.1 Accepted SSH URL structure

SSH push-mirror URLs are parsed and validated before use. The implementation
requires:

- The SSH URL scheme.
- A non-empty host and SSH username.
- No password component in URL userinfo, including an explicitly empty
  password field.
- A conservative username character set: ASCII letters, digits, underscore,
  and dot/hyphen after the first character.
- If present, a valid non-zero TCP port.

The parser rejects malformed, encoded-host, password-bearing, or unsupported
SSH destinations rather than passing unsafe userinfo into Git's SSH transport.

### 4.2 Resolve once, check every answer

`ResolvePushMirrorSSHHost` applies a five-second resolution timeout and calls
the egress policy's `ResolveAndCheckHostIPs`.

For hostnames:

- DNS is resolved once for the operation.
- Empty or failed DNS answers are rejected.
- Every returned address must be valid and pass the migration egress policy.
- Duplicate addresses are removed while preserving the returned order.
- If any returned address is denied, the destination is rejected.

For IP literals, the address is checked directly. IPv6 zone identifiers are
rejected.

The exact checked addresses are returned to the caller. The caller must use
those addresses for the network connection and must not resolve the hostname
again. This removes the check-then-resolve-again gap exploited by DNS
rebinding.

### 4.3 Revalidation on every mirror run

A destination is checked when a push mirror is configured and checked again
for every synchronization. This means changes to the configured egress
allow/block policy are applied to existing mirrors as well.

The policy is the existing Gitea migration egress policy; the feature does not
introduce a separate SSH-only allow-list.

## 5. Hardened OpenSSH transport

File: `services/mirror/ssh.go`

For each push attempt, Gitea builds a dedicated OpenSSH command.

### 5.1 Pin the network destination, preserve host identity

The command sets:

- `HostName` to the exact IP address already approved by the egress policy.
- `HostKeyAlias` to the original hostname, or the bracketed
  `[hostname]:port` form for a non-default port.
- `StrictHostKeyChecking=yes`.
- `UserKnownHostsFile` to Gitea's configured known-hosts file.
- `CheckHostIP=no`, because the address is pinned separately and host-key
  verification is deliberately performed against the original host alias.
- `VerifyHostKeyDNS=no`.

Consequently, a DNS answer cannot redirect the connection after validation,
while the server key is still checked against the configured identity for the
intended hostname and port.

Unknown or mismatched host keys fail closed. The feature does not automatically
trust a newly encountered host key.

### 5.2 Isolate SSH configuration and credentials

The command uses `-F none` and explicitly disables or constrains ambient SSH
features, including:

- SSH agent use.
- ProxyCommand and ProxyJump.
- ControlMaster, ControlPath, and ControlPersist.
- Agent forwarding and all forwarding.
- Local commands.
- Implicit identity discovery.

For the legacy/default mode, only eligible regular identity files found in
Gitea's configured SSH directory are passed explicitly.

For repository-scoped mode, only the selected temporary identity file is
passed. Other account keys and the SSH agent cannot silently satisfy
authentication.

The Git process receives an explicit `GIT_SSH_COMMAND` and
`GIT_SSH_VARIANT=ssh`; inherited values of those variables are removed before
the feature's command is installed.

### 5.3 Multiple checked addresses

If DNS returned multiple approved addresses, Gitea may retry the push against
the next address after a connection/push error. It only iterates the original
checked list; it never performs another DNS lookup during fallback.

## 6. Safe use of the Git push destination

Files:

- `modules/git/remote.go`
- `modules/git/remote_managed.go`
- `services/mirror/mirror_push.go`

The push path does not trust the stored remote configuration as the final
network destination.

### 6.1 Determine the effective push URL

`ParseRemotePushAddressURL` obtains the effective push URL using Git's
`remote get-url --push --all`.

It rejects:

- Missing or empty push URLs.
- More than one effective push URL.
- Git URL rewrite configuration matching `url.*.(insteadOf|pushInsteadOf)`.

This prevents Git from silently selecting another push destination or
rewriting the URL after it has passed validation.

### 6.2 Temporary validated remote

For each push, Gitea creates a random temporary remote containing only the
validated URL. It configures explicit force-update refspecs for:

- `refs/heads/*`
- `refs/tags/*`

This preserves the intended push-mirror scope and avoids accidentally
publishing internal refs such as pull-request refs. The temporary remote is
removed after the operation, including error paths.

### 6.3 Supported destination schemes

The push path retains the existing HTTP, HTTPS, Git, and local-file handling.
SSH is routed through the new resolve/check/pin/OpenSSH path. Local-file
destinations must be absolute paths and existing directories. An SSH identity
cannot be applied to a non-SSH destination.

## 7. Identity lifecycle and concurrency guarantees

File: `models/repo/pushmirror_ssh_key.go`

An identity assigned to any push mirror in its repository cannot be deleted.
The model returns `ErrPushMirrorSSHKeyInUse`; the settings page explains that
the administrator must first select another identity or clear the assignment.

Assignment and deletion are serialized inside transactions:

- MySQL and PostgreSQL use `SELECT ... FOR UPDATE`.
- SQLite and MSSQL acquire a write lock through a no-op update and re-read the
  row in the same transaction.
- Unsupported database dialects return an explicit error rather than
  silently skipping the lock.

This prevents a concurrent create/update from leaving a push mirror referencing
an identity that was deleted at the same time. It also prevents deletion from
racing past a newly committed assignment.

## 8. Settings routes and templates

Files:

- `routers/web/web.go`
- `routers/web/repo/setting/push_mirror_ssh_key.go`
- `routers/web/repo/setting/setting.go`
- `services/forms/repo_form.go`
- `templates/repo/settings/navbar.tmpl`
- `templates/repo/settings/options.tmpl`
- `templates/repo/settings/push_mirror_ssh_keys.tmpl`
- `templates/repo/settings/push_mirror_sync_modal.tmpl`

The new settings route group provides:

- GET and POST for listing/generating repository SSH identities.
- POST for deleting an identity.

These routes are part of repository settings and are protected by the existing
repository-administrator route middleware.

The push-mirror settings form gains `PushMirrorSSHKeyID`. The handler verifies
that the selected key belongs to the current repository and that the mirror
URL is SSH. The model repeats the ownership check inside the transaction so
the security invariant does not depend solely on UI validation.

## 9. Test coverage

### 9.1 Model and encryption tests

New/extended tests cover:

- Repository scoping and rejection of a foreign repository's identity.
- Creation, assignment, and deletion behavior.
- Refusal to delete an identity that is in use.
- Concurrent identity creation/assignment versus deletion.
- SSH private-key generation, encryption/decryption, and rejection of
  tampered or unsupported ciphertext.

### 9.2 Egress and transport unit tests

Tests cover:

- One-time DNS resolution and deduplicated checked addresses.
- A simulated DNS-rebinding answer: a hypothetical second lookup returns
  loopback, but the resolver is called only once and only the first checked
  answer is used.
- Rejection of invalid/forbidden destinations.
- Pinned `HostName`, original-host `HostKeyAlias`, and non-default port
  aliases.
- Strict SSH command isolation and selected identity handling.
- Fallback only across the already checked address list.

### 9.3 Integration tests

`tests/integration/mirror_push_ssh_test.go` runs a real Git push against
Gitea's embedded SSH listener. It exercises:

- A successful SSH push with the default Gitea SSH identity.
- Rejection when the server host key is unknown.
- Rejection when a known-hosts entry contains a different host key.
- Successful use of a selected repository-scoped identity without relying on
  the default account identity.
- Authentication failure when the selected identity's private key does not
  match the registered public key.
- Failure on tampered encrypted private-key data, without fallback to another
  identity.
- Rejection of multiple configured push URLs.
- Rejection of Git URL rewrite rules.
- Correct handling of the effective push URL rather than an unusable fetch URL.

The test uses Gitea's embedded SSH server; no separate SSH container is
required.

`tests/integration/pushmirror_ssh_key_concurrency_test.go` exercises
concurrent create/update and delete behavior through the integration database.

## 10. CI workflow change

File: `.github/workflows/pull-db-tests.yml`

The database test workflow is now triggered only by `workflow_dispatch`.
Automatic `push`, `pull_request`, and `merge_group` triggers were removed.
The PostgreSQL shards, SQLite, unit, MySQL, and MSSQL jobs remain in the
workflow.

To run the matrix, open the repository's **Actions → db-tests → Run
workflow** page and dispatch it manually from the desired branch. The workflow
continues to use its existing changed-files gating and service containers.

This change is intentional: full database jobs are relatively expensive and
should be started deliberately rather than on every feature-branch push.

## 11. Operational setup and usage

1. Ensure Gitea has a stable, configured `security.SECRET_KEY` in
   `app.ini`. Do not rely on the built-in fallback value.
2. Ensure Gitea's SSH host-key trust file is configured and populated for the
   destination hostname. For a non-default port, the known-hosts entry must
   use OpenSSH's `[hostname]:port` notation.
3. Verify the destination host key fingerprint through a trusted channel
   before adding it to `known_hosts`. Do not blindly trust an unverified
   `ssh-keyscan` result.
4. In the repository's **Settings → Push mirror SSH identities**, generate an
   identity and copy its public key.
5. Add that public key to the destination Git account's authorized keys.
6. Create or edit the repository's SSH push mirror and select the identity.
7. Trigger a synchronization and inspect the push-mirror status/error if it
   fails.

If no repository-scoped identity is selected, Gitea uses the existing
configured SSH identity files. Existing push mirrors therefore retain their
previous credential mode after the schema migration.

## 12. Verification performed for this branch

The following results were observed during development:

- Full `make test-backend` passed before the final upstream synchronization.
- The database concurrency tests passed on SQLite and MariaDB, including
  repeated runs and Race Detector runs.
- The relevant package tests passed after the upstream merge:
  `go test ./services/mirror ./modules/egress/policy ./models/repo -count=1`.
- The SSH integration test passed against the local MariaDB integration
  database after temporarily switching the test template's issue indexer from
  Elasticsearch to the database indexer. The template was restored afterward.
- The post-merge package check passed:
  `go test ./modules/egress/policy ./services/mirror ./services/migrations -count=1`.
- The DNS-rebinding unit test and SSH command builder tests passed.
- GitHub Actions run `47205606850` passed all configured jobs for commit
  `dd5f4eccc456b51965b1680e7eab3d3f964ae57d`, before the subsequent upstream
  merge and later DNS test refinement.

### Verification limitations

- The full database CI matrix has not been re-run after the upstream merge;
  the workflow is manual-only by design.
- The DNS-rebinding coverage is a resolver unit test plus IP-pinned transport,
  not a full end-to-end attack simulation with a controllable DNS server.
- The embedded SSH integration test covers host-key and identity failures, but
  it does not create a separate external SSH service/container.
- The integration test's local MariaDB setup required disabling the
  Elasticsearch issue indexer for that test run because no Elasticsearch
  service was available. This was a local test-environment workaround, not a
  production configuration change.

## 13. Changed-file map

The feature-specific diff relative to the upstream base contains these
implementation and test areas:

| Area | Files |
| --- | --- |
| Database migration | `modelmigration/migrations.go`, `modelmigration/v29/v376.go` |
| Models and concurrency | `models/repo/pushmirror.go`, `models/repo/pushmirror_ssh_key.go`, `models/repo/pushmirror_ssh_key_test.go`, `models/repo/pushmirror_test.go` |
| Secret handling | `modules/secret/ssh.go`, `modules/secret/ssh_test.go`, `modules/setting/security.go` |
| Egress/DNS | `modules/egress/policy/policy.go`, `modules/egress/policy/policy_test.go`, `services/migrations/migrate.go`, `services/migrations/migrate_test.go` |
| Git remote handling | `modules/git/remote.go`, `modules/git/remote_managed.go` |
| SSH mirror transport | `services/mirror/mirror_push.go`, `services/mirror/ssh.go`, `services/mirror/ssh_test.go` |
| Web settings | `routers/web/web.go`, `routers/web/repo/setting/push_mirror_ssh_key.go`, `routers/web/repo/setting/setting.go`, `services/forms/repo_form.go` |
| Templates | `templates/repo/settings/navbar.tmpl`, `templates/repo/settings/options.tmpl`, `templates/repo/settings/push_mirror_ssh_keys.tmpl`, `templates/repo/settings/push_mirror_sync_modal.tmpl` |
| Integration tests | `tests/integration/mirror_push_ssh_test.go`, `tests/integration/pushmirror_ssh_key_concurrency_test.go` |
| CI | `.github/workflows/pull-db-tests.yml` |

The API mirror handler has a small change to route validation through the
shared push-mirror URL validation. It does not add API endpoints for managing
repository-scoped identities.

## 14. Known boundaries and future work

The current implementation intentionally does not:

- Provide REST endpoints for creating, listing, assigning, or deleting
  repository-scoped identities.
- Automatically import legacy SSH keys into repository-scoped identities.
- Automatically trust unknown destination host keys.
- Support multiple push URLs or Git URL rewrite rules for push mirrors.
- Perform a full DNS-rebinding attack simulation using an external DNS server
  in integration tests.
- Provide transparent `SECRET_KEY` rotation for stored identities.

These are explicit current boundaries, not claims that the corresponding
functionality is already implemented.

<!-- docs-pair: readiness; revision: 46 -->

[English](readiness.md) | [Español](../es/readiness.md) | [Index](README.md)

# First prototype design and acceptance record

Ana's computer has stopped working. Can she recover one file on another
computer using only her recovery package, its passphrase and the provider
that holds the encrypted copy? Can that same provider refuse the same package
after it has acknowledged revocation and restarted? These two outcomes define
the first desktop prototype.

**Current evidence.** Local tests cover recovery formats and verified saves.
Loopback TCP tests cover provider identity and separate single-use proofs
for reading the catalog and its encrypted object. Linux tests also check provider
identity on isolated virtual hosts. The restart trials cover a confirmed
revocation and an interrupted revocation that the owner resubmits. Upload trials
check that losing a reservation reply leaves one charge and that retrying an
interrupted catalog transfer preserves the object already staged. A lost
publication reply can be retried after reopening the provider. The trial
checks the original signed receipt, a single charge and the recovered bytes.
The empty file and the file that crosses the first 4 MiB block boundary also
go through upload, confirmation, provider reopen and recovery to a chosen path.
A Linux trial repeats both cases under separate user IDs after the owner exits.
After revocation and a provider restart, the same replacement retains its
recovered file and receives zero bytes on each new catalog and object read.
Recovery on a separate physical computer remains part of the LAN trial.
[Run the recovery and revocation trial on a physical LAN](physical-lan-trial.md)

## Enroll a folder owner on Linux

Build on each Linux computer from the repository root with Go 1.26 or later,
cgo, a C compiler, `pkg-config` and the development files for SQLite 3 and
libsecret. On each computer use its own account and unlock its encrypted,
password-protected GNOME login keyring in that desktop session.

```sh
CGO_ENABLED=1 go build -mod=readonly -o hivescope ./cmd/hivescope
```

On the owner's computer, choose a new profile under a directory you own
and that only you can modify. Use the UTC start and expiry agreed with the
provider. The example runs from January 1 through the start of February 1
in 2027. Replace both timestamps with your agreed term.

```sh
./hivescope init-owner --profile "$HOME/hivescope-owner" \
  --start 2027-01-01T00:00:00Z --expiry 2027-02-01T00:00:00Z
```

Keep `owner.json` in the profile as your original record of the agreement.
Send a copy of `$HOME/hivescope-owner/enrollment.json` to the provider over
a trusted offline channel. Give the provider the full authority and uploader
fingerprints displayed by the command so it can check the keys. The keyring
holds the two private keys and a digest of the original seven public fields.
The owner's enrollment is **pending**. If initialization was interrupted, keep
its staging directory and rerun the command with the same profile and dates.

## Initialize a Linux provider

Obtain the agreed public enrollment file from the folder owner over a
trusted offline channel. Compare the fingerprints of the authority and uploader
keys with their originating devices. Supply a regular JSON file of up to
4,096 bytes with exactly these seven fields. Pass the file directly by name.

| Fields | Values from the agreement |
| --- | --- |
| `version` | JSON number `1`. |
| `authority_key`, `uploader_key` | Two distinct Ed25519 public keys, each encoded as 64 lowercase hexadecimal characters. |
| `folder_id`, `agreement_id` | The original 16-byte IDs, each encoded as 32 lowercase hexadecimal characters. |
| `start`, `expiry` | Agreed UTC timestamps in RFC 3339 format ending in `Z`. Expiry must follow the start. |

Choose a new profile path under a directory that you own and that only you
can modify. In this example the parent is your home directory.

```sh
./hivescope init-provider --profile "$HOME/hivescope-provider" --enrollment enrollment.json
```

On success, the command prints `Provider initialized.` and the SHA-256
fingerprint of its raw public key. Send the owner a copy of the public
`$HOME/hivescope-provider/provider.json` over the trusted offline channel. The
provider's private key stays in the keyring. The new SQLite store is empty and
has no read grants. Backing up a user's file still needs a separate command.
[Enrollment and key custody](identity-custody.md)

HiveScope prepares the store in a private `.hivescope-init-*` directory beside
the chosen path. It publishes the whole profile at that path after confirming
the keyring entry. If the result is uncertain, leave the pending directory in
place and retry with the same profile and enrollment paths. HiveScope can
finish when it verifies the original store and its key. An unverifiable
profile stays offline. Use `serve` to reopen a completed profile.

## Confirm the provider on the owner's computer

Place the owner profile on a local Linux filesystem with unnamed temporary
files (`O_TMPFILE`) and directory synchronization. HiveScope uses these and
`/proc/self/fd` to publish a complete confirmation without replacing one.

Obtain the 64 hexadecimal digits printed after `Provider key SHA-256:`
directly from the provider's terminal or ask the operator to read them over
an independently authenticated call. Taking the expected fingerprint from
the returned file would let a substituted key vouch for itself.
In the owner's terminal, run the first line, enter that trusted fingerprint
and press Enter. Run the second command with the path to the returned file.

```sh
read -r PROVIDER_FINGERPRINT
./hivescope confirm-owner --profile "$HOME/hivescope-owner" \
  --provider provider.json --fingerprint "$PROVIDER_FINGERPRINT"
```

`Agreement confirmed.` means the provider key matched that fingerprint,
all seven original terms matched and the owner's keyring verified them.
The private owner profile now holds `confirmed.json` with the provider
key and store ID. A mismatch leaves the enrollment pending. After an
interruption, retry the same command with the original inputs. Repeating an
identical confirmation preserves the record. A conflicting provider or store
cannot replace it. This offline step establishes the peer for future work.
Issuing a read grant, exporting an authority backup (`HSAB`) and backing up a
user's file are separate operations outside these enrollment commands.

## Issue the first read grant

Start `hivescope serve` on the confirmed provider. On the original owner's
Linux computer, unlock the GNOME login keyring. Use the profile that contains
the matching `owner.json` and `confirmed.json`, and the provider's LAN address.

```sh
./hivescope grant-read --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001
```

The command creates a recovery signing key in the owner's keyring. The folder
authority signs a generation 1 grant for that key to read the agreement's
committed catalog and encrypted objects. Before opening a connection, HiveScope
saves the signed record in `$HOME/hivescope-owner/first-read.grant`. Keep that
file as the owner's evidence of issuance. It contains the public key and the
authority's signature. The recovery seed stays in the keyring.

`Read grant confirmed.` means the verified provider acknowledged the SHA-256
of those exact 198 bytes. If the connection closes before confirmation, keep
the profile and rerun the same command. The provider may already hold the
grant. It can confirm an identical retry. If it reports a conflicting record
or a newer generation, reconcile the two parties' signed records. This command
always uses generation 1.
[Grant format and key custody](identity-custody.md#issue-the-first-read-grant-on-linux)

## Back up one file and export its recovery package

On the provider's Linux computer, start the enrolled store with a physical
budget. The example allows 96 MiB. To change the budget of a running provider,
stop it and restart it with the same profile.

```sh
./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001 --upload-quota-mib 96
```

The quota applies to this dedicated provider store, its agreement and its
enrolled uploader. Filesystem allocation, staging and metadata count toward
the budget. The provider keeps a further 64 MiB of disk space free and accepts
at most 64 retained upload requests. The host operator chooses the quota on
each start. A zero or omitted quota enables reads and signed grant updates only.

After the first read grant is confirmed, unlock the original owner's GNOME
login keyring. Choose one regular file up to 64 MiB, including an empty file.
This prototype prepares one immutable snapshot per owner profile.

```sh
./hivescope backup --profile "$HOME/hivescope-owner" --source lecture.wav --provider 192.168.1.20:4001
```

The owner encrypts the file and signs its encrypted catalog, which identifies
the saved version and its object locator. The private `first-snapshot`
directory in the owner profile holds the sealed bytes and upload manifest
before any network request. `Snapshot stored.` means the owner verified
and saved the provider's receipt for both items.

If delivery or confirmation is interrupted, keep that directory and retry
from the same profile. The saved request and ciphertext remain usable even
if the source was edited or removed.

```sh
./hivescope backup --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001 --resume
```

Once confirmed, choose a new output filename in an existing private directory.
The address supplied here is the provider endpoint the replacement will use.

```sh
mkdir -m 700 "$HOME/hivescope-recovery"
./hivescope export-recovery --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001 \
  --output "$HOME/hivescope-recovery/snapshot.hsrp"
```

Enter the package passphrase twice. Both prompts hide the input. Keep the
255-byte HSRP file and its passphrase separately, accessible after device
loss. On the replacement, `recover` authenticates the catalog, finds the
object for that version and verifies the entire file before saving it to
the chosen destination. [Run the recovery command](#run-the-recovery-command)

## Restore administrative access

After confirmation, choose a new backup filename in a private directory owned
by your Linux account. Unlock the original owner's login keyring and run the
following commands.

```sh
mkdir -m 700 "$HOME/hivescope-backups"
./hivescope export-authority --profile "$HOME/hivescope-owner" \
  --output "$HOME/hivescope-backups/authority.hsab"
```

Enter a separate strong passphrase twice at the hidden prompts. Keep the
encrypted backup offline and its passphrase separately. Save an independent,
trusted copy of `$HOME/hivescope-owner/confirmed.json`. Whenever you sign a
grant change, save its exact bytes before sending it to the provider.

On the new Linux account or computer, unlock its GNOME login keyring. Bring
the encrypted backup and trusted public agreement to this device, then supply
their paths. Choose a new profile under a directory only you can modify.

```sh
./hivescope restore-authority --backup authority.hsab --agreement confirmed.json \
  --profile "$HOME/hivescope-admin"
```

Restore runs offline. It checks the passphrase, scope and authority public key
before creating the profile. The restored key can sign a revocation. Recovering
file contents still requires the separate read package. Keep only one profile
actively issuing administrative changes.

### Export the signed provider record on Linux

Stop `serve` and wait for it to exit. From the provider's account, use the
enrolled profile and a new filename in a private directory outside `store/`.
The command needs exclusive access to the store. It runs locally and can
verify the folder authority's signature without unlocking the login keyring.

```sh
mkdir -m 700 "$HOME/hivescope-grant-export"
./hivescope export-grant --profile "$HOME/hivescope-provider" \
  --output "$HOME/hivescope-grant-export/provider.grant"
```

The file holds the exact 198 bytes of the signed record. An existing output
file is preserved. Choose a new filename for a later export.

- `Provider grant exported.` means the store verified its settled record.
  That record can describe an active grant or a completed revocation. Read
  access remains subject to the agreement's time limits.
- `Pending revocation exported.` means an interruption left a signed
  revocation to finish. The export uses those bytes even if SQLite still
  contains the older active grant. Reads stay blocked and confirmation is
  still pending.

Transfer the exported file to the restored administrator through a trusted
channel. The command releases the store when it exits. Start `serve` with the
same profile so the administrator can submit the revocation.

### Submit or retry the revocation

The owner supplies the most recent signed grant, including one awaiting
acknowledgment. For an owner who has issued only the first read grant, this
file is `first-read.grant`. Place it on the administrator's computer as
`owner.grant`, next to the independently exported `provider.grant`. Use the
enrolled provider's LAN endpoint.

```sh
./hivescope revoke-access --profile "$HOME/hivescope-admin" --provider 192.168.1.20:4001 \
  --owner-grant owner.grant --provider-grant provider.grant
```

`revoke-access` can resend the exact pending revocation using the signed
evidence. `Revocation confirmed.` means the pinned provider acknowledged the
digest of the final signed revocation. If its reply was lost, retry from the
same profile with the same records. The reader keeps any copy it already recovered.
[Administrative recovery design](identity-custody.md#administrative-recovery-in-the-linux-cli)

## Start the prepared provider

Use the same Linux account, unlocked keyring and profile directory on each
start. Select the provider's LAN IPv4 address and TCP port. A replacement
computer will need that same endpoint recorded in its recovery package.

```sh
./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001
```

Wait for `Provider ready.` and leave the command running while the replacement
recovers the file. Press Ctrl+C to stop. The listener can release committed
items to authorized readers and accept grant changes signed by the folder
authority, including revocation. This default configuration refuses upload
operations. To accept the enrolled uploader, choose a positive
`--upload-quota-mib` as shown in the backup procedure. If the keyring
is locked or unavailable, unlock it locally before restarting the command.

### Contents of the prepared profile

The directory passed to `--profile` contains the existing `store/` and a
`provider.json` enrollment file. The provider account owns the private
directories and file. Use mode `0700` for the directories and `0600` for
`provider.json`. The parser accepts a regular file of up to 4,096 bytes,
with one link and exactly the fields below. The values must match the
original enrollment.

| Field | Value |
| --- | --- |
| `version` | JSON number `1`. |
| `store_id` | The original 32-byte store identifier as 64 lowercase hexadecimal characters. |
| `provider_key`, `authority_key`, `uploader_key` | Three distinct 32-byte Ed25519 public keys, each as 64 lowercase hexadecimal characters. |
| `folder_id`, `agreement_id` | Each 16-byte identifier as 32 lowercase hexadecimal characters. |
| `start`, `expiry` | RFC 3339 UTC strings ending in `Z`, preserving the original dates and fractional seconds. |

The provider's private identity lives in the GNOME Secret Service collection
`/org/freedesktop/secrets/collection/login`. Provision this collection with a
nonempty password. The command checks the identity against `provider_key`.
The replacement computer needs only its recovery package and passphrase.
[Identity custody and keyring attributes](identity-custody.md)

## Run the recovery command

On the replacement computer, have the snapshot's `.hsrp` package and its
passphrase ready. The provider must already hold the signed catalog and
encrypted object, have an active read grant for this package, and be reachable
at the IPv4 address and TCP port recorded in the package. The client checks
the provider's public key before requesting either item. The automated trial
provisions the provider and creates a synthetic package.
[Reproduce the virtual LAN trial](#recover-after-the-owner-process-exits)

From the repository root, build the client with Go 1.26 or later. Use the
paths to your own package and a new filename in a private folder. Choose a path
whose directories other users cannot move or replace. On Linux, choose
a local filesystem that supports atomic rename and directory synchronization.
The folder must belong to you and grant access only to your account. To create
a new folder for this example, use `mkdir -m 700 restored`.

```sh
CGO_ENABLED=0 go build -mod=readonly -o hivescope ./cmd/hivescope
./hivescope recover --package "snapshot.hsrp" --destination "restored/lecture.wav"
```

On Windows, use PowerShell and choose an existing private folder in your user
profile on a local NTFS volume. Its permissions may include your account, SYSTEM
and Administrators. This example uses a folder named `HiveScope-Restored`.

```powershell
go build -mod=readonly -o hivescope.exe ./cmd/hivescope
.\hivescope.exe recover --package "snapshot.hsrp" --destination "$env:USERPROFILE\HiveScope-Restored\lecture.wav"
```

Enter the passphrase at the hidden prompt in an interactive terminal. After
unlocking the package, the client creates a fresh device identity in memory
and proves its right to read each item. A successful exit confirms that the
verified file was saved. If the chosen name already exists, select a new name
and retry. A revoked grant stops the download.

If HiveScope reports an uncertain save, keep the package, the destination and
the private `.hivescope-restore-*` directory identified in the message. The
complete file may already be present. Use `hivescope verify-save` to check
that file against the same version. [Check an uncertain save after restart](#check-an-uncertain-save-after-restart)

## Scope and contracts

Use one owner profile, one provider at a known IPv4/TCP address and one clean
replacement profile with its own new device identity. Isolate the profiles so
the replacement cannot access the original database, OS key store, source
file, cached ciphertext or administrative backup. The provider stores one
complete encrypted object and its signed, encrypted catalog. A single provider
can disconnect, lose its disk or return an older snapshot. Ana needs an
independent copy of anything valuable throughout the trial.

| Decision | Where the implementer finds the contract |
| --- | --- |
| Who can write, recover or revoke? | Trusted LAN setup pins the peers and folder authority. The read grant has a generation and a narrow scope. The owner keeps administrative recovery separate from file recovery. [Identity and key custody](identity-custody.md) |
| What does the replacement bring? | One 255-byte password-protected package identifies a snapshot, its provider and the secrets needed for a read. Each catalog or object read needs a fresh proof. [Recovery format and reference signatures](recovery-format.md) |
| Which bytes belong to the file? | The authenticated catalog supplies the object locator, version key and expected length and digest. A private temporary destination holds verified plaintext until publication. [File and catalog format](file-catalog.md) |
| What do the peers exchange? | The versioned direct-LAN protocol specifies bounded messages, deadlines, authentication, grant updates and error handling. [LAN protocol](lan-protocol.md) |
| When may the client say the upload is confirmed? | One reservation covers both sealed items. The client checks the provider's signed receipt against its saved manifest. Repeating the same request returns the recorded outcome. [Upload confirmation](upload-confirmation.md) |
| Which state must survive a restart? | The reference provider orders file and directory flushes, the SQLite commit, acknowledgment and cleanup. Physical admission includes temporary and metadata space. [Provider persistence and interruption cases](provider-persistence.md) |

## Walk through one recovery

1. **Offer space.** The operator selects a local volume, a disk budget and
   availability on the provider. On the controlled LAN, provision the agreement
   and check the public fingerprints separately. Enable the owner's recovery
   grant. Future community discovery can use the same separation of write and
   read authority. [Resource offers](resource-offers.md)
2. **Store a snapshot.** Start with the synthetic file `hive.txt`. The owner
   seals the object and catalog, records the request locally and reserves space
   for both. If the reply disappears, the owner sees **awaiting confirmation**
   and queries the same request. Mark **upload confirmed** only after verifying
   and saving the receipt. The five input bytes produce 21 object bytes and
   250 catalog bytes, plus separate disk overhead.
3. **Prepare for loss.** Explicitly export the snapshot's recovery package.
   Keep the package and passphrase available separately. Turn off the original
   profile. Keep the independent reference bytes with the test observer, outside
   the replacement profile.
4. **Recover.** Select the package and a local destination on the clean device.
   Unlock locally, authenticate the pinned provider, then prove the active
   grant separately for the catalog and object. Verify the catalog, every block,
   length and digest before publishing to the selected destination. Display
   **recovered** only after successful publication. Compare the output with the
   independent reference.
5. **Exercise revocation.** After the byte comparison passes, keep the same reader open,
   sign the revocation with the folder authority, wait for the provider's
   durable acknowledgment, restart it and unlock its profile. Reconnect to the
   pinned provider. For each locator obtain a new challenge and submit a valid
   signature with the old key. Both must return `DENIED` with zero payload bytes. Bytes
   delivered before revocation remain in their recipient's possession.

## Acceptance record for the first implementation

Use synthetic inputs throughout. The identifiers below let a contributor record
each result against a build. At commit `990e836`, M1-01 passed in memory
with the five-byte fixture and Go 1.27.4 on Windows amd64. The M1-04 checks
below cover package rejection and a provider identity mismatch at the same endpoint.
The physical LAN trial still needs a separate replacement computer.

| ID | Trial | Evidence to retain |
| --- | --- | --- |
| M1-01 | Compare the published package, read transcripts, catalog, object and receipt with a local implementation before networking. | Exact lengths, digests and signature checks agree with the reference values. A substituted block fails verification. |
| M1-02 | Use the active generation 7 package after loss of the original profile. Repeat with an empty file and with a file of 4 MiB + 1 byte. | The replacement receives both items and restores the exact expected bytes. The empty file still authenticates its one block. |
| M1-03 | Acknowledge generation 8 revocation, restart and unlock the provider. Try both old locators independently with fresh, correctly signed challenges. Separately replay a consumed challenge. | The authenticated provider explicitly returns `DENIED` on each old-grant read with zero payload bytes. A replay authorizes no read. The existing five-byte destination stays intact. |
| M1-04 | Try a wrong passphrase, a damaged export and an endpoint presenting a different provider key. | A package authentication failure ends locally. An identity mismatch stops before a read challenge. The destination stays intact. |
| M1-05 | Cut the connection mid-item, then in a separate run lose the final reply after commit. Retry with the same request and with a changed manifest. | An incomplete item restarts at byte zero. The committed request returns the identical receipt, two locator mappings and one charge. The changed manifest gets a conflict. |
| M1-06 | Race two distinct requests by the enrolled uploader for the last space, pause new offers, cancel a reservation and let another expire. | At most one reservation wins the final space. Status survives retry. Occupied space is accounted for until cleanup is durable. |
| M1-07 | Interrupt before and after each publication boundary in the persistence contract. Remove or corrupt a committed file in a disposable copy. | Each restart returns the specified visibility, accounting and receipt. A damaged committed copy reports unavailable. Record process interruptions and storage power-loss trials separately. |
| M1-08 | Use a wrong-scope read, an over-limit frame, a truncated object and a full destination volume. | The peer enforces its limits. No failed verification publishes partial plaintext. Record the preserved destination digest. |
| M1-09 | Lock the OS key store, restart the provider and restore the separate authority backup in an isolated owner profile. | Locked keys prevent the operations that need them. After unlock, identity and highest accepted generation persist. The restored authority can sign an update. The file recovery package alone cannot. |
| M1-10 | Advance the provider clock to agreement expiry and to the end of read grace. Separately disconnect the only provider. | New writes stop at expiry. An authorized reader recovers the committed file during grace. At closure the provider returns zero catalog and object payload bytes. A connection failure leaves the recovery outcome unconfirmed. |

For each run record the case ID, build commit, OS, filesystem, fixture name,
initial state, interruption point, expected and observed outcome, and pass,
fail or unrun. Count payload bytes and committed reservations when those are
the claim. Use synthetic identifiers in reports. Keep passphrases, keys, export
contents, private paths and identifying logs out of the evidence. One successful
read exercises one snapshot. Repeat on each platform before claiming support.

### Agreement expiry and read grace (M1-10)

On Linux, run `bash scripts/test-recovery-processes.sh`. The `expiry` case
starts with one copy committed before agreement expiry. It uses the same
agreement and active read grant throughout. The provider's test binary
controls the agreement clock. Network operations use real time.

1. Stop the only provider and try to recover to a new destination. The
   client must report a connection problem and leave the destination absent.
2. At the exact UTC expiry instant, request a new write reservation with
   enough free space. The provider must refuse it. At that same instant,
   recover the committed file with `hivescope recover` and compare it with
   the original byte for byte.
3. One second before the seven-day read grace ends, repeat the recovery with
   the same package. The recovered bytes must still match the original.
4. While still in that last second of grace, advance only the provider's test
   wall clock to one hour past closure. Keep monotonic elapsed time at the last valid
   reading. Request the catalog and the previously located object on separate
   authenticated connections. Each must return `UNAVAILABLE` and zero content
   bytes. The agreement must stay open and the storage charge must stay the same.
5. Correct the clock to the last second of grace. Recover into a new file
   using the same package, grant and device identity. Compare the result
   byte for byte with the independent reference.
6. Exactly 168 hours after expiry, request the catalog and the already located
   object separately. The authenticated provider must refuse both reads with
   zero payload bytes. The recovered file must remain intact.
7. Let the provider exit. Start a new process on the same address with the
   same identity and store. Set its test clock to the last second of grace
   before it opens the store. Keep the reader running with its original
   package and verified object locator. It must receive an authenticated
   `DENIED` and zero payload bytes for each fresh catalog and object request.
   Compare the local file with the original again after both requests.

Only a reply from the authenticated provider demonstrates refusal at closure.
The connection failure in the first step leaves the remote copy's state unknown.
[Provider clock and expiry](provider-persistence.md#which-clock-decides-expiry)

### Race two reservations for the last space (M1-06, D3)

Run `bash scripts/test-recovery-processes.sh` on Linux. The enrolled uploader
sends two concurrent `RESERVE` requests over separate authenticated connections.
The manifests request equal space and use distinct request IDs and locators.
The host's byte quota can cover either request individually and is too small
for both together. The request-count limit allows both.

Exactly one request must receive a pending `STATE` with an empty staged mask.
The other must receive `CAPACITY`. The winner starts a `PUT` and waits for
`READY` from the authenticated provider before sending the 32 MiB object.
The uploader holds back `END` while the trial checks that all 32 MiB are in
the provider's private, unnamed file on its 96 MiB ext4 volume. A separate
file then consumes the remaining space until allocation returns `ENOSPC`.
Only then does the uploader send `END`. The provider must reply `CAPACITY`
without a receipt.

Restart the provider with the same store and query both IDs using `STATUS`.
The winner must retain its original deadline and empty staged mask. The
rejected ID must return state `00` (unknown). A `FINALIZE` on the winning
reservation must still return a pending state without a receipt. The provider
must report one reservation with the same reserved byte count before the
failed `PUT` and after restart, and zero bytes charged as stored.

Closing the file that filled the volume frees the space for the retry.
Using the winning reservation and its original manifest, resend the same
encrypted object from byte zero, then upload its catalog. The staged mask
must advance to `02` after the object and `03` after the catalog. The full
charge stays reserved until `FINALIZE`. Verify the signed receipt against
the provider key and the original manifest, then repeat `FINALIZE`. Both
replies must contain the same receipt byte for byte. After each reply, the
provider must count the original charge once as stored, with zero bytes
reserved.

Once the provider acknowledges the owner's signed read grant, stop the owner
and restart the provider a second time on the same ext4 volume. Give a fresh
replacement profile only the winning copy's encrypted recovery package.
Supply its passphrase to `hivescope recover`, which must read the catalog and
object over the virtual LAN. The observer compares the recovered file byte
for byte with its private reference of 33,554,304 random bytes. After the
reads, the provider must still report one stored charge and zero bytes reserved.

### Lower the provider's quota with a reservation pending (D6)

Run `bash scripts/test-recovery-processes.sh` on Linux. In this virtual LAN
trial the uploader stages an encrypted copy of a 4 MiB + 1 byte file and
its catalog under one reservation. The provider reopens the same store with
its physical quota lowered from 64 MiB to 1 MiB, below the space reserved.

1. Send `FINALIZE`. The provider must return `CAPACITY` without a receipt.
   `STATUS` must still show both items staged (mask `03`) under the original
   deadline. The full charge must remain reserved.
2. Restore the original quota before the reservation expires. Retry `FINALIZE`
   for the same reservation without uploading either item again. The uploader
   must verify the signed receipt and receive the same bytes on a further
   retry. The provider must count the stored pair once and release the
   reservation charge. [Provider persistence, case D6](provider-persistence.md)

## Reproduce the local results

With Linux, cgo and system SQLite, run
`go test -mod=readonly -count=1 -run '^TestLostReservationReplyKeepsOneCharge$' ./internal/conformance`.
The original device requests space for a 21-byte sealed object and its
250-byte signed catalog. The test drops the connection after the provider
records the reservation. After reopening the store, the enrolled uploader
queries its status and submits the same manifest again. The provider returns
the pending state with the original deadline and one physical charge. The
client must retain the original manifest, request ID and sealed source while
confirmation is pending. [Reservation trial](../../internal/conformance/reserve_linux_test.go)

Run `go test -mod=readonly -count=1 -run '^TestInterruptedCatalogPutKeepsStagedObject$' ./internal/conformance`
on the same Linux configuration. The uploader stages the 21-byte sealed object,
then sends 125 of the 250 catalog payload bytes and closes the stream.
After reopening the store, `STATUS` reports only the object staged (mask
`02`). Retrying that object consumes zero source bytes. Sending the complete
catalog changes the mask to `03` under the original reservation and deadline.
Both locators remain private at this point. [Interrupted PUT trial](../../internal/conformance/put_linux_test.go)

On Linux with cgo, run
`go test -mod=readonly -count=1 -run '^TestClientCloseAfterPendingFinalize$' ./internal/conformance`.
The client sends `FINALIZE` after uploading only the encrypted object. It
receives the complete pending response and closes its connection. On a new
connection, `STATUS` for the same reservation must report mask `02` and
the original deadline. The provider must retain the exact object bytes and
the original reservation charge. The catalog must remain absent, and the
provider must not have signed a storage receipt.

Run `go test -mod=readonly -count=1 -run '^TestLostFinalizeReplyReturnsOriginalReceipt$' ./internal/conformance`
on Linux with cgo. The test drops the `FINALIZE` reply after the charge has
moved to stored usage. The owner still has no saved receipt. After the provider
reopens, two retries return the same signed 132 bytes and the owner saves them.
A replacement identity with a valid grant reads both items and recovers the
original five bytes. This exercises a lost network reply and a store reopen on
one host. A physical power cut and recovery on separate hardware still require a
LAN trial. [Lost publication reply trial](../../internal/conformance/finalize_linux_test.go)

On Linux with cgo, run
`go test -mod=readonly -count=1 -run '^TestCancelAndFinalizeKeepOneOutcome$' ./internal/conformance`.
The uploader stages both items and tries the two orders of `CANCEL` and `FINALIZE`.
When cancellation wins, the provider retains the request ID, releases the space
and denies reads of either item. When publication wins, the uploader gets the
original receipt and the replacement can recover the five-byte file. Reopening
the store and retrying must preserve the winning outcome. [Cancellation trial](../../internal/conformance/cancel_linux_test.go)

From the repository root with Go 1.26 or later, run `go mod download` once,
then `go test -mod=readonly -count=1 ./...`. The tests use synthetic data.
The test run also passes with the module proxy disabled after setup.
It reproduces the 255-byte recovery package, all four signed read examples,
the 21-byte object, the 250-byte signed catalog and the 132-byte receipt.
The restored bytes are `48 69 76 65 0a`. A wrong passphrase, a substituted
block, a changed catalog signature and a receipt checked against an altered
manifest all fail their respective checks. [Object and catalog](../../internal/conformance/snapshot_test.go) · [Recovery and reads](../../internal/conformance/recovery_test.go) · [Receipt](../../internal/conformance/receipt_test.go)

The Linux restart test exercises the grant portion of M1-03. Build with cgo
enabled, a C compiler, and matching system SQLite headers and library with
support for `SQLITE_OPEN_NOFOLLOW` (introduced in SQLite 3.31.0).
[SQLite release notes](https://www.sqlite.org/releaselog/3_31_0.html)

To run this case alone, use
`go test -mod=readonly -count=1 -run '^TestAcknowledgedRevocationSurvivesRestart$' ./internal/conformance`.
With generation 7 active, the client can recover the five-byte file. The
provider accepts the owner's signed generation 8 revocation. After the client
checks the acknowledgment digest, the test kills the provider process and
starts a new one with the same identity and store. The replacement signs a
fresh challenge with the old credential for each item. Both requests return
`DENIED` and zero item bytes. Retrying the same revocation returns the original
digest. Replaying the older signed grant returns `CONFLICT`. The test
preloads the encrypted items. Hardware and native profile unlock remain part
of the full LAN procedure. [Process restart test](../../internal/conformance/grant_restart_linux_test.go)

To exercise an interrupted revocation, run
`go test -mod=readonly -count=1 -run '^TestInterruptedRevocationCanBeRetried$' ./internal/conformance`.
This loopback test interrupts the checkpoint write after SQLite records the
revocation and kills the provider before the owner receives confirmation.
The restarted provider first receives fresh read proofs from the old
credential. It returns `DENIED` and zero bytes for both the catalog and the
object. The owner then resends the exact signed revocation and verifies the
matching acknowledgment. The test repeats both denied reads after the retry
and after one more restart. [Interrupted grant storage](provider-persistence.md)

The Go entry point `WithRecoveryPackage` authenticates the package locally
and checks its fields before handing control to the owner's recovery code.
With the correct passphrase, the offline test reads the signed catalog and
ciphertext from an in-memory provider and saves the five bytes of `hive.txt`.
A wrong passphrase and a damaged tag return the same authentication error.
In both cases the test counts zero provider reads and zero calls to save the
destination. Its original five bytes, `keep\n`, survive and the restore state
directory stays empty. [Package reader](../../internal/storageformat/recovery.go) · [Recovery entry point tests](../../internal/conformance/recovery_reader_test.go)

In the M1-04 identity test, two providers with different Ed25519 keys take
turns at the same IPv4 loopback address and TCP port. The client unlocks the
same recovery package for both attempts. The provider whose key is pinned
in the package receives one catalog `READ_BEGIN` and returns a challenge on
the same stream. The other provider receives a TLS handshake attempt and
zero catalog requests. With a separate package that pins its own key, this
second provider receives one request at that same address.
[Provider identity test](../../internal/conformance/provider_identity_test.go)

The Linux trial repeats these cases with separate network stacks for the
requester and the two virtual providers. Each provider listens at the fixture's
`192.0.2.10:4001`. Changing the route in the requester directs the original
package's next connection to the other host. At commit `5f41330`, both
providers recorded a TLS attempt. A received one 81-byte catalog request.
B received zero application bytes with A's package and one 81-byte request
with its own package. The counts include the frame header. [Observed run](https://github.com/RubioKo/hivescope/actions/runs/44822400007/job/136586322550)

On Linux with the Go modules cached, iproute2 and permission to create network
namespaces with sudo, run `bash scripts/test-provider-netns.sh` from the repository
root. [Isolated network test](../../internal/conformance/provider_netns_linux_test.go) · [Test runner](../../scripts/test-provider-netns.sh)

The catalog authorization test uses the same provider and replacement identities
across two loopback TCP connections. The provider holds the current grant and
the sealed catalog in memory. On the first connection the replacement signs
the provider's challenge. The grant permits the read, and the replacement
receives the exact 250-byte catalog for `hive.txt`. On the second connection
the provider issues a new challenge for the same catalog. Submitting the
first 64-byte signature again yields `DENIED` and **zero catalog bytes**.
The error frame is counted separately from catalog data. The client verifies
the signed catalog locally to learn which encrypted object to request next.
[Catalog authorization test](../../internal/conformance/catalog_proof_test.go)

To recover `hive.txt`, the client uses the object locator from the verified
catalog and connects to the pinned provider again. Replaying the catalog
signature on this object read yields `DENIED` and **zero object bytes**.
Signing a fresh object challenge under the current grant returns the 21-byte
encrypted object. The verified local reader yields exactly the five original
bytes, `48 69 76 65 0a`. The loopback test also recovers `empty.bin` and
`edge.bin` (4 MiB + 1 byte). The provider starts with these test items
already provisioned. [Object recovery test](../../internal/conformance/object_read_test.go)

The Go reader verifies the signed catalog, authenticates each encrypted block
and checks the object's total length and SHA-256 digest. It stages plaintext
in a temporary file in the caller's private directory. Only a complete,
verified object becomes readable. Closing the reader removes its temporary
file. [Catalog reader](../../internal/storageformat/catalog.go) · [Object reader](../../internal/storageformat/object.go)

The three [published fixtures](file-catalog.md) recover byte for byte offline.
`empty.bin` authenticates one empty block. `hive.txt` yields five bytes.
`edge.bin` yields 4 MiB plus one byte from the second block. If that block is
altered or truncated, the caller receives an error before it can read any
plaintext. M1-02 still requires recovery over the LAN on a clean replacement.

### Upload and recover the two boundary files

On Linux with cgo and SQLite, run
`go test -mod=readonly -count=1 -v -run '^TestUploadAndRecoverBoundaryFiles$' ./internal/conformance`.
Each case starts with an empty provider. The owner reserves space, uploads the
object and catalog, verifies and saves the 132-byte receipt, then removes the
source file. After reopening the store, the provider returns the same receipt.
The replacement unlocks the password-protected export and uses its own device
identity to read both items over TCP. `RecoverFileTo` publishes the verified
file at the chosen path and records the restore intent in a separate private
directory. A companion test damages the last block before an authorized
replacement. The existing destination keeps its original bytes and a later
verified attempt replaces it. [Remote save tests](../../internal/conformance/object_read_test.go)

| File | Sealed object | Result checked on disk |
| --- | ---: | --- |
| `empty.bin` | 16 bytes | The destination exists and contains zero bytes. |
| `edge.bin` | 4,194,337 bytes | All 4,194,305 bytes match, including the final byte in the second block. |

The test builds the synthetic ciphertext and recovery export with fixture
encoders. The provider, requester and replacement run on one host.
[Upload and recovery trial](../../internal/conformance/upload_recovery_linux_test.go)

### Recover after the owner process exits

Run `bash scripts/test-recovery-processes.sh` on Linux with the Go dependencies
cached, cgo, SQLite and libsecret development files, `pkg-config`, `ip`,
`setpriv`, Python 3, `dbus-run-session`, `gnome-keyring-daemon`, `secret-tool`
and `gdbus`. Run it as
an ordinary user with access to noninteractive sudo. The observer starts the
owner, provider and replacement under three different unprivileged user IDs.
The client and provider use different IPv4 addresses in separate network
namespaces connected by a virtual Ethernet link. Each case starts with fresh
keys and an empty provider.
Once the owner has uploaded both items and saved the signed receipt, the owner
and the first provider process exit. A new provider process opens the same store.

In the empty and multiblock cases, the test binary runs the file reader. The
replacement starts with one file, the encrypted recovery package. It
receives the passphrase on standard input and generates its own device identity.
The trial requires permission errors when the replacement tries to open the
owner's source or keys, the provider's enrollment file or database, or the
observer's reference file or passphrase.
It then reads the catalog and object over TCP. Only the observer compares the
saved output with the original, byte for byte, for an empty file and for
4 MiB + 1 byte of fresh random data.

After this first comparison, the owner signs a generation 8 revocation. The
empty file case uses the original authority. The multiblock case uses the restored profile.
The observer waits for the owner to verify the provider's acknowledgment of
that exact record, then restarts the provider with the same store. The
replacement keeps its device identity, the unlocked generation 7 package and
the verified catalog in memory. It signs a fresh challenge for the catalog
and another for the known object. Each response must contain exactly the
`DENIED` error frame followed by EOF, with zero bytes of item data.

The replacement also retries recovery to the existing destination with
replacement enabled. It checks that the request is denied and the path still
refers to the same file. The observer compares the file with the original
again, including the final byte of the second block. All processes share one
Linux kernel.
[Trial script](../../scripts/test-recovery-processes.sh) · [Replacement process](../../internal/conformance/isolated_recovery_linux_test.go)

In a separate case the script runs the compiled `hivescope serve` and
`hivescope recover` on opposite sides of the virtual Ethernet link. The
provider reopens the prepared store with its own GNOME keyring. The client
runs in a pseudoterminal. It exercises a wrong passphrase, Ctrl+C and an
existing destination, and checks that the passphrase stays hidden and echo
returns. With the correct passphrase and a new destination, all 4,194,305
bytes must match. After revocation and a provider restart, a new recovery
attempt must fail and the saved copy must remain intact. The script then
locks the keyring and checks that the provider stops and cannot start again
while locked. Two physical machines are still needed to test the hardware LAN.

The first-time setup case runs `init-provider` with a locked keyring, then
unlocks it and retries at the same path. It checks the public fingerprint and
requires a second initialization of a completed profile to fail. A remote
peer pins the new provider key and submits a signed generation 8 revocation.
The trial stops both `serve` and GNOME Keyring and starts them again using the
same account. The profile bytes and the filesystem device and inode for both
the store directory and SQLite index must match. The peer must authenticate
the same provider and receive a rejection for generation 7.

The [owner enrollment trial](../../scripts/test-owner-enrollment.py) runs
the owner and provider commands with separate profiles and keyrings. It changes
one fingerprint digit, substitutes a second provider, and changes the expiry.
Each case must leave the owner pending. The correct response must confirm the
agreement, an identical retry must preserve the record, and a different
provider must be unable to replace it.

The first-grant trial runs the owner and provider in separate Linux accounts
with independent keyrings. It checks that `first-read.grant` is already on disk
before the provider handshake. After the provider commits generation 1, a test
proxy cuts the connection before the owner receives confirmation. The trial
restarts the provider and runs `grant-read` again. Success requires confirmation
of the original 198 bytes, the same local grant file and a single generation 1
record at the provider.
[First-grant trial](../../scripts/test-first-grant.py)

The snapshot CLI trial selects a synthetic file of 4 MiB + 1 byte. It prepares
the copy while the provider is offline, changes the source, then resumes the
original request with uploads enabled. The owner and provider must retain the
same manifest and signed receipt. After the provider restarts in recovery mode,
a separate Linux account receives the encrypted package and passphrase. Its
recovered file must match the observer's original reference byte for byte.
[Snapshot CLI trial](../../scripts/test-snapshot-process.py)

For administrative recovery, the multiblock case gives a fresh Linux account
the encrypted authority backup, its passphrase, the separately confirmed
agreement and both signed grant records. A wrong passphrase or different
folder must leave its profile and keyring untouched. The restored account
must revoke the existing grant, receive confirmation and leave the old reader
with zero catalog and object bytes after the provider restarts. The previously
recovered 4,194,305 bytes must still match the reference.

The virtual LAN CLI case interrupts a revocation before acknowledgment while
SQLite still holds the older active grant. With the provider stopped,
`export-grant` must return the pending 198 bytes, equal to the revocation the
administrator saved before sending. The administrator uses that export to
retry. After confirmation and restart, independent catalog and object requests
must each return `DENIED` and zero content bytes.
[Authority trial](../../scripts/test-authority-process.py) · [Process orchestration](../../scripts/test-recovery-processes.sh)

### Save at a chosen destination

The local Go API `SaveObject` targets private directories on Linux filesystems
that support the required rename and flush operations and on local NTFS on Windows.
The caller chooses the destination independently of the catalog's display name.
Create-only mode leaves an existing file intact, including one created during
verification. Replacement requires an explicit choice. The reader verifies
the object in a temporary file in the destination directory, flushes the file,
then publishes it with a single rename. [Local save tests](../../internal/conformance/publication_test.go)

The interruption test stops a child process after it has flushed the verified
temporary file and immediately before the rename. Reopening the destination
returns the exact original bytes. A process killed at this point can leave
the private temporary plaintext file behind. The test exercises process
termination. Physical power loss still requires separate filesystem trials.
[Process interruption and directory flush tests](../../internal/storageformat/publish_test.go)

Successful publication requires a final directory flush. The local Windows
NTFS trial completed that flush. [Linux directory synchronization](https://man7.org/linux/man-pages/man2/fsync.2.html) · [Windows filesystem flush semantics](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-fsa/0de7dc40-9627-437e-a4df-c4696cdc3d02)

### Check an uncertain save after restart

After restarting HiveScope, use the original recovery package and the same
destination path used by `recover`. For `--state`, give the exact directory
for that attempt, beside the destination. Replace `EXAMPLE` below with the
suffix from the recovery message. If the process stopped before displaying
that name, look for `.hivescope-restore-*` beside the destination. Only a
record for that path and signed version can confirm the save. Keep the
provider reachable and enter the package passphrase at the hidden prompt.

```sh
./hivescope verify-save --package "snapshot.hsrp" --destination "restored/lecture.wav" \
  --state "restored/.hivescope-restore-EXAMPLE"
```

For the Windows example above, use the original paths in PowerShell.

```powershell
.\hivescope.exe verify-save --package "snapshot.hsrp" --destination "$env:USERPROFILE\HiveScope-Restored\lecture.wav" --state "$env:USERPROFILE\HiveScope-Restored\.hivescope-restore-EXAMPLE"
```

The client authenticates the provider, reads the signed catalog and requests
its object under the reader's grant. The local `restore-v1` record binds the
signed version to the original destination. HiveScope verifies the object in
a private temporary file and compares its bytes and length with the existing
destination. [Restore record](file-catalog.md)

- **Confirmed.** `Save confirmed.` means the bytes match, the file and its
  parent directory were flushed, and the path still identifies that file.
  The attempt directory remains available if you need to repeat the check.
  You can remove that directory after confirmation.
- **Different.** A mismatch preserves the existing file and the attempt
  record. To recover a separate copy, run `recover` with a new destination.
- **Inconclusive.** A missing or mismatched record, a revoked grant, a
  transfer error or a file that changes during comparison prevents
  confirmation. If the provider disconnects, the CLI reports
  `save remains unconfirmed`. Keep the destination and attempt directory.
  When the provider is reachable again, repeat the same `verify-save` command.

The virtual LAN rehearsal retains a real restore record across processes for
a 4,194,305-byte file. One fresh CLI process must preserve a file whose final
byte was changed. Another must confirm the original bytes. The rehearsal also
disconnects the provider during the encrypted object transfer. The command
must leave the save unconfirmed and preserve both the destination file and
its `restore-v1` record. If the read grant is still active when the provider
reconnects, the same command must confirm all 4,194,305 bytes.

For the revocation case, reconnect the provider after the cut, revoke the
read grant and wait for `Revocation confirmed.` before retrying. Repeat
`verify-save` with the same package, destination and attempt directory.
The retry must report a denied read, receive zero bytes of catalog content
and leave the save unconfirmed. The destination and `restore-v1` must
retain their contents, file identities and modification times.

For the full-disk case (M1-08), keep the provider reachable and the grant
active. On the replacement device, place the destination and attempt
directory on a disposable volume. Allocate a filler file there so the
volume runs out of space while `verify-save` writes its private comparison
file. The command must leave the save unconfirmed, remove the partial
temporary file and preserve the contents, identities and modification times
of both the destination and `restore-v1`. Remove the filler file to free
space, then repeat the same command with the original paths. It must confirm
all 4,194,305 bytes. The provider's storage quota applies to uploads.
Physical power loss requires a separate trial.
[Virtual LAN rehearsal](../../scripts/test-recovery-processes.sh)

In the five-byte test the process that saved the file has exited. Reopening
confirms `Hive\n`. After a local edit changes only the last byte to `!`, the
same check reports a difference and preserves all five bytes of `Hive!`.
[Restart after a failed flush](../../internal/storageformat/publish_test.go) · [Reopening tests](../../internal/conformance/reconciliation_test.go)

Automatic discovery and matching belong to milestone 2. Three-provider
redundancy and repair, desktop GUI and mobile access, private compute and
persistent services each have their own scope and evidence. [Roadmap](roadmap.md)

<!-- docs-pair: physical-lan-trial; revision: 2 -->

[English](physical-lan-trial.md) | [Español](../es/physical-lan-trial.md) | [Index](README.md)

# Test recovery and revocation on a physical LAN

Can a replacement recover the right bytes while the owner's computer is off?
Can an old reader that already knows where the file is stored still fetch it
after revocation? Run this trial once, from upload through both denied reads,
using the same snapshot, reader and provider store.

## Before turning off the owner

Use three distinct computers on the same LAN for the original owner, the Linux
provider and the replacement. The commands below use Linux. Build the same
revision on all three. Choose private working directories, fresh profiles and a
grant that will remain valid for the duration of the trial. Record the revision
with `git rev-parse HEAD`. Keep the provider reachable at the LAN IPv4 address
and TCP port recorded in the package.

1. On the original and provider, follow the [Linux enrollment and confirmation procedure](readiness.md#enroll-a-folder-owner-on-linux).
   Start `serve` with a positive upload quota, confirm the provider's fingerprint,
   and run `grant-read`.
2. In a fresh private directory on the original, create a synthetic file with
   `head -c 4194305 /dev/urandom > source.bin`. Give the observer an exact copy
   as `reference.bin` on separate offline media. Keep that reference outside
   the replacement account throughout the trial.
3. [Back up the file and export its encrypted recovery package](readiness.md#back-up-one-file-and-export-its-recovery-package).
   Use `source.bin` as the source. Wait for `Snapshot stored.` and transfer
   `snapshot.hsrp` to the replacement. Supply its passphrase separately.
4. [Export and restore the authority](readiness.md#restore-administrative-access)
   in a separate Linux account that will remain available when the original
   is off. Give this administrator the trusted `confirmed.json` and the
   owner's latest `first-read.grant` as `owner.grant`. Keep the authority,
   source and provider files out of the replacement account.
5. Stop `serve` and wait for it to exit. On the provider's computer,
   [export the signed record](readiness.md#export-the-signed-provider-record-on-linux)
   into a new private directory outside the store and give the file to the
   administrator. For this fresh grant, expect `Provider grant exported.`.

   ```sh
   mkdir -m 700 "$HOME/trial-evidence"
   ./hivescope export-grant --profile "$HOME/hivescope-provider" \
     --output "$HOME/trial-evidence/provider.grant"
   ```

   If the command prints `Pending revocation exported.`, the previous
   revocation still needs confirmation. Restart the provider and use the
   exported record to [retry that revocation](readiness.md#submit-or-retry-the-revocation).
   Use a fresh agreement with an active grant for the recovery trial.

6. Start `serve` again with the same profile. Turn the original computer off
   and keep it off. Verify that the replacement has only the reader package
   and its passphrase for this agreement.

## Recover, revoke and measure

On the replacement, choose a new destination in an empty private directory on
a local filesystem. Run the command at an interactive terminal.

```sh
mkdir -m 700 restored
./hivescope trial-recovery --package snapshot.hsrp --destination restored/result.bin
```

1. Enter the package passphrase at the hidden prompt. Once the tool reports
   that it saved the file, leave it running. It retains the verified locator
   for a direct read of the object later.
2. Transfer a copy of `restored/result.bin` to the observer as `before.bin`.
   Run the comparison on the observer from the same build. Continue only on
   exit status 0, which means every byte and the length match.

   ```sh
   ./hivescope trial-compare --reference reference.bin --recovered before.bin
   ```

3. On the restored administrator's account, issue the following revocation
   with its two independently obtained grant records. Replace the example
   address with the enrolled provider's endpoint.

   ```sh
   ./hivescope revoke-access --profile "$HOME/hivescope-admin" --provider 192.168.1.20:4001 \
     --owner-grant owner.grant --provider-grant provider.grant
   ```

4. Wait for `Revocation confirmed.`. Stop the provider process, then start a
   new process from the same Linux account with the same store, identity and
   unlocked login keyring. Use the same endpoint and wait for `Provider ready.`.

   ```sh
   ./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001
   ```

5. On the waiting replacement, type `revoked` and press Enter. The old reader
   must receive `DENIED` for each fresh signed request, one for the catalog
   and one for the previously located object. Require a successful exit and
   both result lines.

   ```text
   Catalog: DENIED, 0 content bytes
   Object: DENIED, 0 content bytes
   ```

   Zero counts the item payload. Each connection carries a protocol error
   frame and must end immediately after it. A timeout, an unreachable provider
   or a denial of the catalog alone leaves the result unverified.
6. Transfer the current `restored/result.bin` again, this time as
   `after.bin`. Run the comparison again on the observer and require exit
   status 0 to confirm the recovered copy survived the denial.

   ```sh
   ./hivescope trial-compare --reference reference.bin --recovered after.bin
   ```

Record the revision, operating systems, physical or virtual LAN, file length,
both comparison results, observed shutdown, provider acknowledgment and
restart, and the two content byte counts. Keep package files, passphrases,
keys, network addresses and personal logs out of the report.

## Rehearse on a virtual LAN

The [Linux rehearsal](readiness.md#recover-after-the-owner-process-exits) runs
with isolated accounts and network namespaces on one kernel. From the repository
root, with the listed prerequisites, run `bash scripts/test-recovery-processes.sh`.
Physical acceptance requires running the procedure above on separate computers.

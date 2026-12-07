#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run on Linux with noninteractive sudo, iproute2, util-linux, e2fsprogs, Python 3 and GNOME Secret Service.
set -euo pipefail
umask 077

if (( EUID == 0 )); then
  echo "Run this trial as a non-root user with sudo access." >&2
  exit 1
fi
work=$(mktemp -d /tmp/hivescope-recovery.XXXXXXXX)
readonly work
client_namespace="hs-recovery-$$"
provider_namespace="hs-storage-$$"
peer_namespace="$client_namespace"
namespaces=()
provider_pid=
replacement_pid=
cleanup() {
  local result=$?
  trap - EXIT
  set +e
  exec 3>&- 4>&-  # Release the observer's control pipes even if a peer failed.
  if [[ -n "$provider_pid" ]]; then
    # The provider also has a test timeout if its peer exits early.
    wait "$provider_pid"
  fi
  if [[ -n "$replacement_pid" ]]; then
    wait "$replacement_pid"
  fi
  for namespace in "${namespaces[@]}"; do
    sudo -n ip netns delete "$namespace" || result=1
  done
  # Only the observer owns the parent; roles can write inside their own
  # profiles. Elevated cleanup is needed for their private SQLite files.
  if [[ "$work" =~ ^/tmp/hivescope-recovery\.[[:alnum:]]{8}$ &&
        -O "$work" && ! -L "$work" && "$(realpath -e -- "$work")" == "$work" ]]; then
    sudo -n rm -rf --one-file-system -- "$work" || result=1
  else
    echo "Refusing to clean an unexpected trial directory." >&2
    result=1
  fi
  exit "$result"
}
trap cleanup EXIT

# Use fresh credentials even between cases, without adding host accounts.
first_uid=$((200000000 + $$ * 15))
for ((uid = first_uid; uid < first_uid + 15; ++uid)); do
  if (( uid == EUID )) || getent passwd "$uid" >/dev/null || getent group "$uid" >/dev/null; then
    echo "A trial credential is already assigned on this host." >&2
    exit 1
  fi
done

GOPROXY=off go test -mod=readonly -c -o "$work/conformance.test" ./internal/conformance
GOPROXY=off go test -mod=readonly -c -o "$work/lan.test" ./internal/lan
CGO_ENABLED=0 GOPROXY=off go build -mod=readonly -o "$work/hivescope" ./cmd/hivescope
CGO_ENABLED=1 GOPROXY=off go build -mod=readonly -o "$work/hivescope-provider" ./cmd/hivescope
install -m 0444 scripts/test-recovery-terminal.py "$work/test-recovery-terminal.py"
install -m 0444 scripts/test-serving-process.py "$work/test-serving-process.py"
install -m 0444 scripts/test-owner-enrollment.py "$work/test-owner-enrollment.py"
install -m 0444 scripts/test-authority-process.py "$work/test-authority-process.py"
install -m 0444 scripts/test-first-grant.py "$work/test-first-grant.py"
install -m 0444 scripts/test-snapshot-process.py "$work/test-snapshot-process.py"
test_name=TestIsolatedRecoveryRole
"$work/conformance.test" -test.list "^$test_name$" | grep -Fxq "$test_name"
"$work/lan.test" -test.list '^TestIsolatedExpiryProvider$' | grep -Fxq TestIsolatedExpiryProvider
chmod 0711 "$work"
chmod 0555 "$work/conformance.test" "$work/lan.test" "$work/hivescope" "$work/hivescope-provider"
for namespace in "$client_namespace" "$provider_namespace"; do
  sudo -n ip netns add "$namespace"
  namespaces+=("$namespace")
  sudo -n ip -n "$namespace" link set lo up
done
sudo -n ip -n "$client_namespace" link add client0 type veth peer name provider0 netns "$provider_namespace"
sudo -n ip -n "$client_namespace" addr add 192.0.2.1/30 dev client0
sudo -n ip -n "$provider_namespace" addr add 192.0.2.2/30 dev provider0
sudo -n ip -n "$client_namespace" link set client0 up
sudo -n ip -n "$provider_namespace" link set provider0 up

# Clean environment, closed supplementary groups and no privilege gain. Only
# the private working directory holds trial inputs. Providers listen on their
# own network stack; the owner and replacement reach it through the veth pair.
as_identity() {
  local uid=$1 gid=$2 profile=$3
  shift 3
  sudo -n ip netns exec "$peer_namespace" setpriv --reuid="$uid" --regid="$gid" \
    --clear-groups --no-new-privs env -i PATH=/usr/bin:/bin HOME="$profile" TMPDIR="$profile" \
    /bin/sh -c 'cd "$HOME" && umask 077 && exec "$@"' sh "$@"
}

role() {
  local name=$1 uid=$2 gid=$3 profile=$4
  as_identity "$uid" "$gid" "$profile" env HIVESCOPE_RECOVERY_ROLE="$name" \
    "$work/conformance.test" -test.run "^$test_name$" -test.v -test.timeout 40s
}

wait_for_line() {
  local pid=$1 marker=$2 log=$3
  until grep -Fxq -- "$marker" "$log"; do
    if ! kill -0 "$pid" 2>/dev/null; then
      cat "$log" >&2
      return 1
    fi
    sleep 0.05
  done
}

start_provider() {
  local name=$1 uid=$2 profile=$3 log=$4
  : >"$log"
  peer_namespace="$provider_namespace" role "$name" "$uid" "$uid" "$profile" </dev/null >"$log" 2>&1 &
  provider_pid=$!
  # No TCP probe: each accepted connection is a protocol exchange.
  wait_for_line "$provider_pid" 'HiveScope recovery provider ready' "$log"
}

finish_provider() {
  local log=$1
  if ! wait "$provider_pid"; then
    cat "$log" >&2
    provider_pid=
    return 1
  fi
  provider_pid=
}

compare_restored() {
  local uid=$1 profile=$2 reference=$3 filename=${4:-restored.bin}
  as_identity "$uid" "$uid" "$profile" cat -- "$filename" | cmp -- "$reference" -
}

handoff_recovery_package() {
  local root=$1 owner_uid=$2 replacement_uid=$3
  sudo -n install -d -m 0700 -o "$replacement_uid" -g "$replacement_uid" "$root/replacement"
  as_identity "$owner_uid" "$owner_uid" "$root/owner" cat snapshot.hsrp |
    as_identity "$replacement_uid" "$replacement_uid" "$root/replacement" sh -c 'cat >snapshot.hsrp'
}

verify_on_full_disk() {
  local root=$1 uid=$2
  local image="$root/observer/replacement.ext4" volume="$root/disk-volume"
  mkdir -m 0700 "$volume"
  fallocate -l 32M -- "$image"
  mkfs.ext4 -q -F -b 4096 -m 0 "$image"

  # The mount and its loop device disappear when this private namespace exits.
  # Disable delayed allocation so a failed write is observable during comparison.
  sudo -n ip netns exec "$client_namespace" unshare --mount --propagation private \
    bash -euo pipefail -c '
      image=$1 volume=$2 root=$3 uid=$4 work=$5
      mount -t ext4 -o loop,nodev,nosuid,noexec,nodelalloc "$image" "$volume"
      install -d -m 0700 -o "$uid" -g "$uid" "$volume/reader"
      cd "$volume/reader"
      umask 077
      reader=(setpriv --reuid="$uid" --regid="$uid" --clear-groups --no-new-privs
              env -i PATH=/usr/bin:/bin HOME="$PWD" TMPDIR="$PWD")
      "${reader[@]}" cp -- "$root/replacement/snapshot.hsrp" snapshot.hsrp
      stopped=0
      "${reader[@]}" env HIVESCOPE_RECOVERY_ROLE=unconfirmed-save "$work/conformance.test" \
        -test.run "^TestIsolatedRecoveryRole$" -test.timeout 40s <"$root/observer/passphrase" >&2 || stopped=$?
      if [[ "$stopped" != 75 ]]; then
        echo "The disk trial did not reach the unconfirmed publication checkpoint." >&2
        exit 1
      fi
      "${reader[@]}" python3 -I "$work/test-recovery-terminal.py" "$work/hivescope" verify-disk-full \
        <"$root/observer/passphrase" >&2
      "${reader[@]}" cat -- unconfirmed.bin
    ' disk-trial "$image" "$volume" "$root" "$uid" "$work" | cmp -- "$root/observer/reference.bin" -
}

interrupt_save_verification() {
  local root=$1 provider_uid=$2 replacement_uid=$3 replacement=$4
  local provider="$root/provider" observer="$root/observer"
  local provider_log="$observer/${replacement##*/}-disconnect-provider.log"
  local reader_log="$observer/${replacement##*/}-disconnect-reader.log"
  as_identity "$provider_uid" "$provider_uid" "$provider" mkfifo -m 0600 disconnect.control
  start_provider disconnecting-provider "$provider_uid" "$provider" "$provider_log"

  # Save on the replacement, but stop before reporting success or clearing its intent.
  local stopped=0
  role unconfirmed-save "$replacement_uid" "$replacement_uid" "$replacement" <"$observer/passphrase" || stopped=$?
  if [[ "$stopped" != 75 ]]; then
    echo "The replacement did not stop at the publication checkpoint." >&2
    return 1
  fi
  compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" unconfirmed.bin
  as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
    "$work/test-recovery-terminal.py" "$work/hivescope" verify-disconnected \
    <"$observer/passphrase" >"$reader_log" 2>&1 &
  replacement_pid=$!

  # The provider holds the unfinished object. Wait for the real reader to
  # accept its size and open private staging before allowing the socket to close.
  wait_for_line "$provider_pid" 'Verify-save object transfer held.' "$provider_log"
  if ! as_identity "$replacement_uid" "$replacement_uid" "$replacement" timeout 8 sh -c '
    until test -f .hivescope-restore-*/compare-*; do sleep 0.05; done'; then
    echo "The reader did not open its comparison file during the held object transfer." >&2
    cat "$reader_log" >&2
    return 1
  fi
  echo 'Verify-save reader opened its comparison file during the partial object transfer.'
  as_identity "$provider_uid" "$provider_uid" "$provider" timeout 5 sh -c 'echo disconnect >disconnect.control'
  if ! wait "$replacement_pid"; then
    cat "$reader_log" >&2
    return 1
  fi
  replacement_pid=
  finish_provider "$provider_log"
  as_identity "$provider_uid" "$provider_uid" "$provider" unlink disconnect.control
  compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" unconfirmed.bin
}

compare_trial_recovery() {
  local uid=$1 replacement=$2 observer=$3 bytes=$4
  # The observer receives a fresh copy of the actual destination each time;
  # the replacement has no access to this directory or its reference.
  as_identity "$uid" "$uid" "$replacement" cat -- trial.bin |
    tee "$observer/observed.bin" | cmp -- "$observer/reference.bin" -
  "$work/hivescope" trial-compare --reference "$observer/reference.bin" --recovered "$observer/observed.bin" |
    grep -Fx "Identical: $bytes bytes"
}

keyring_command() {
  local uid=$1 gid=$2 profile=$3
  shift 3
  as_identity "$uid" "$gid" "$profile" env XDG_RUNTIME_DIR="$profile/runtime" \
    XDG_DATA_HOME="$profile/data" XDG_CONFIG_HOME="$profile/config" \
    timeout -k 3s 60s dbus-run-session -- python3 -I "$work/test-serving-process.py" --keyring-exec "$@"
}

export_provider_grant() {
  local provider_uid=$1 admin_uid=$2 root=$3 filename=$4 expected=$5
  as_identity "$provider_uid" "$provider_uid" "$root/provider" "$work/hivescope-provider" \
    export-grant --profile . --output "$filename" | grep -Fx "$expected"
  as_identity "$provider_uid" "$provider_uid" "$root/provider" cat -- "$filename" |
    as_identity "$admin_uid" "$admin_uid" "$root/admin" sh -c 'cat >"$1"' sh "$filename"
}

prepare_restored_authority() {
  local owner_uid=$1 provider_uid=$2 admin_uid=$3 root=$4
  local owner="$root/owner" provider="$root/provider" admin="$root/admin" observer="$root/observer"
  local trial="$work/test-authority-process.py" name
  sudo -n install -d -m 0700 -o "$admin_uid" -g "$admin_uid" "$admin" "$admin/runtime"
  as_identity "$owner_uid" "$owner_uid" "$owner" mkdir -m 0700 runtime
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; } >"$observer/admin-vault-password"
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; } >"$observer/backup-passphrase"
  as_identity "$provider_uid" "$provider_uid" "$provider" sh -c 'python3 -I "$1" public-profile >provider.json' sh "$trial"
  as_identity "$provider_uid" "$provider_uid" "$provider" cat provider.json |
    as_identity "$owner_uid" "$owner_uid" "$owner" sh -c 'cat >provider.json'
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; cat "$observer/backup-passphrase"; } |
    keyring_command "$owner_uid" "$owner_uid" "$owner" python3 -I "$trial" export "$work/hivescope-provider"

  # Carry only the encrypted authority, trusted public records, and independent
  # backup passphrase to the new administrator. The file reader has its own UID.
  for name in authority.hsab original/confirmed.json owner.grant; do
    as_identity "$owner_uid" "$owner_uid" "$owner" cat -- "$name" |
      as_identity "$admin_uid" "$admin_uid" "$admin" sh -c 'cat >"$1"' sh "${name##*/}"
  done
  export_provider_grant "$provider_uid" "$admin_uid" "$root" provider.grant 'Provider grant exported.'
  as_identity "$admin_uid" "$admin_uid" "$admin" cmp owner.grant provider.grant
  cat "$observer/admin-vault-password" "$observer/backup-passphrase" |
    keyring_command "$admin_uid" "$admin_uid" "$admin" python3 -I "$trial" restore "$work/hivescope-provider"
}

revoke_restored_authority() {
  local uid=$1 root=$2 provider_record=$3
  keyring_command "$uid" "$uid" "$root/admin" "$work/hivescope-provider" revoke-access \
    --profile restored --provider 192.0.2.2:4001 --owner-grant owner.grant --provider-grant "$provider_record" \
    <"$root/observer/admin-vault-password"
}

start_expiry_provider() {
  local phase=$1 uid=$2 profile=$3 log=$4
  peer_namespace="$provider_namespace" as_identity "$uid" "$uid" "$profile" \
    env HIVESCOPE_EXPIRY_PROVIDER="$phase" "$work/lan.test" -test.run '^TestIsolatedExpiryProvider$' \
    -test.v -test.timeout 40s </dev/null >"$log" 2>&1 &
  provider_pid=$!
  wait_for_line "$provider_pid" 'HiveScope recovery provider ready' "$log"
}

start_reservation_provider() {
  local name=$1 root=$2 uid=$3 log=$4
  : >"$log"
  # Each process mounts the same bounded image in its own private namespace.
  # The binary and observer logs stay outside the filesystem we fill.
  sudo -n ip netns exec "$provider_namespace" unshare --mount --propagation private \
    bash -euo pipefail -c '
      root=$1 uid=$2 role=$3 binary=$4
      volume="$root/provider-volume"
      mount -t ext4 -o loop,nodev,nosuid,noexec,nodelalloc "$root/observer/provider.ext4" "$volume"
      profile="$volume/profile"
      if [[ "$role" == last-space-provider ]]; then
        install -d -m 0700 -o "$uid" -g "$uid" "$profile"
        install -m 0600 -o "$uid" -g "$uid" "$root/observer/provider/enrollment.json" "$profile/enrollment.json"
      fi
      cd "$profile"
      umask 077
      exec setpriv --reuid="$uid" --regid="$uid" --clear-groups --no-new-privs \
        env -i PATH=/usr/bin:/bin HOME="$profile" TMPDIR="$profile" HIVESCOPE_RECOVERY_ROLE="$role" \
        "$binary" -test.run "^TestIsolatedRecoveryRole$" -test.v -test.timeout 40s
    ' reservation-provider "$root" "$uid" "$name" "$work/conformance.test" </dev/null >"$log" 2>&1 &
  provider_pid=$!
  wait_for_line "$provider_pid" 'HiveScope recovery provider ready' "$log"
}

test_concurrent_reservations() {
  local root=$1 owner_uid=$2 provider_uid=$3 replacement_uid=$4
  local observer="$root/observer" owner_log="$root/observer/reserve-owner.log"
  local first_log="$observer/provider.log" reopened_log="$observer/reopened.log" charge
  local recovery_log="$observer/recovery.log"

  mkdir -m 0700 "$root/provider-volume"
  fallocate -l 96M -- "$observer/provider.ext4"
  mkfs.ext4 -q -F -b 4096 -m 0 "$observer/provider.ext4"
  mkfifo -m 0600 "$observer/restart.input"
  start_reservation_provider last-space-provider "$root" "$provider_uid" "$first_log"
  role reservation-race-owner "$owner_uid" "$owner_uid" "$root/owner" \
    <"$observer/restart.input" >"$owner_log" 2>&1 &
  replacement_pid=$!
  {
    cat "$observer/passphrase" >&3
    wait_for_line "$replacement_pid" 'Concurrent RESERVE: one PENDING and one CAPACITY.' "$owner_log"
    wait_for_line "$replacement_pid" 'Winning PUT: all DATA sent; END held.' "$owner_log"
    wait_for_line "$provider_pid" 'Winning PUT: provider volume full before END.' "$first_log"
    printf 'volume-full\n' >&3
    wait_for_line "$replacement_pid" 'Winning PUT: CAPACITY without a receipt.' "$owner_log"
    finish_provider "$first_log"
    start_reservation_provider last-space-reopened-provider "$root" "$provider_uid" "$reopened_log" 3>&-
    printf 'restarted\n' >&3
  } 3>"$observer/restart.input"
  if ! wait "$replacement_pid"; then
    cat "$owner_log" >&2
    return 1
  fi
  replacement_pid=
  finish_provider "$reopened_log"
  grep -Fx 'Concurrent RESERVE: one PENDING and one CAPACITY.' "$owner_log"
  grep -Fx 'Winning PUT: provider wrote all DATA to its private slot.' "$first_log"
  grep -Fx 'Winning PUT: provider volume full before END.' "$first_log"
  grep -Fx 'Winning PUT: CAPACITY without a receipt.' "$owner_log"
  grep -Fx 'After restart: winner still PENDING and losing request UNKNOWN.' "$owner_log"
  grep -Fx 'After restart: FINALIZE kept the winner pending without a receipt.' "$owner_log"
  grep -Fx 'After restart: released disk space covers the original reservation.' "$reopened_log"
  grep -Fx 'Winning PUT retry: object and catalog uploaded in full under the original reservation.' "$owner_log"
  grep -Fx 'Winning FINALIZE retry: original signed receipt returned byte for byte.' "$owner_log"
  charge=$(grep -Ex 'Last-space reserved charge: [1-9][0-9]* bytes' "$first_log")
  grep -Fx "$charge" "$reopened_log"
  grep -Fx "After disk-full retry: one stored charge of ${charge#Last-space reserved charge: }; zero reserved." "$reopened_log"

  # The owner has exited. Only the observer can open the original reference.
  handoff_recovery_package "$root" "$owner_uid" "$replacement_uid"
  start_reservation_provider last-space-recovery-provider "$root" "$provider_uid" "$recovery_log"
  as_identity "$replacement_uid" "$replacement_uid" "$root/replacement" python3 -I \
    "$work/test-recovery-terminal.py" "$work/hivescope" recover-after-retry <"$observer/passphrase"
  finish_provider "$recovery_log"
  grep -Fx "After second restart and recovery: one stored charge of ${charge#Last-space reserved charge: }; zero reserved." "$recovery_log"
  compare_restored "$replacement_uid" "$root/replacement" "$observer/reference.bin" recovered.bin
  printf 'After second restart: replacement recovered the retried upload; all %d plaintext bytes match the original.\n' \
    "$(stat -c %s -- "$observer/reference.bin")"
}

test_reduced_upload_quota() {
  local root=$1 owner_uid=$2 provider_uid=$3
  local observer="$root/observer" log phase charge
  local owner_log="$observer/quota-owner.log"
  mkfifo -m 0600 "$observer/quota.input"
  start_provider quota-staging-provider "$provider_uid" "$root/provider" "$observer/quota-staging.log"
  role quota-owner "$owner_uid" "$owner_uid" "$root/owner" \
    <"$observer/quota.input" >"$owner_log" 2>&1 &
  replacement_pid=$!
  {
    cat "$observer/passphrase" >&3
    wait_for_line "$replacement_pid" 'Quota trial: both items staged.' "$owner_log"
    finish_provider "$observer/quota-staging.log"

    for phase in reduced restored; do
      log="$observer/quota-$phase.log"
      start_provider "quota-$phase-provider" "$provider_uid" "$root/provider" "$log" 3>&-
      printf '%s\n' "$phase" >&3
      finish_provider "$log"
    done
  } 3>"$observer/quota.input"
  if ! wait "$replacement_pid"; then
    cat "$owner_log" >&2
    return 1
  fi
  replacement_pid=
  grep -Fx 'Quota trial: FINALIZE refused for capacity; reservation still pending.' "$owner_log"
  grep -Fx 'Quota trial: original reservation committed; replay returned the same signed receipt.' "$owner_log"
  charge=$(grep -Ex 'Quota trial charge: [1-9][0-9]* bytes' "$observer/quota-staging.log")
  for phase in reduced restored; do
    grep -Fxq "$charge" "$observer/quota-$phase.log"
  done
  echo "$charge"
}

test_agreement_expiry() {
  local root=$1 owner_uid=$2 provider_uid=$3 replacement_uid=$4
  local observer="$root/observer" replacement="$root/replacement" log="$root/observer/expiry-provider.log"
  local terminal="$work/test-recovery-terminal.py" reader_log="$root/observer/expiry-reader.log"
  local cli_profile="$root/expiry-cli"

  # Use the same CLI, package and destination before and after reconnecting.
  sudo -n install -d -m 0700 -o "$replacement_uid" -g "$replacement_uid" "$cli_profile"
  as_identity "$replacement_uid" "$replacement_uid" "$replacement" cp -- snapshot.hsrp "$cli_profile/"
  as_identity "$replacement_uid" "$replacement_uid" "$cli_profile" python3 -I "$terminal" \
    "$work/hivescope" provider-offline <"$observer/passphrase"

  start_expiry_provider 1 "$provider_uid" "$root/provider" "$log"
  role expiry-writer "$owner_uid" "$owner_uid" "$root/owner" </dev/null
  as_identity "$replacement_uid" "$replacement_uid" "$cli_profile" python3 -I "$terminal" \
    "$work/hivescope" recover-at-expiry <"$observer/passphrase"
  compare_restored "$replacement_uid" "$cli_profile" "$observer/reference.bin" at-expiry.bin

  # The same reader keeps its verified catalog across the grace boundary,
  # so it can request the object independently even after catalog reads stop.
  mkfifo -m 0600 "$observer/expiry.input"
  role expiry-reader "$replacement_uid" "$replacement_uid" "$replacement" \
    <"$observer/expiry.input" >"$reader_log" 2>&1 &
  replacement_pid=$!
  {
    cat "$observer/passphrase" >&3
    wait_for_line "$replacement_pid" 'HiveScope replacement recovered' "$reader_log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 3>&-
    printf 'clock-jump\n' >&3
    wait_for_line "$replacement_pid" 'Clock jump: catalog and object UNAVAILABLE with zero content bytes.' "$reader_log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 3>&-
    printf 'clock-corrected\n' >&3
    wait_for_line "$replacement_pid" 'HiveScope replacement recovered after clock correction' "$reader_log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" after-clock-correction.bin 3>&-
    printf 'closed\n' >&3
    wait_for_line "$replacement_pid" 'Agreement closed: catalog and object denied with zero content bytes.' "$reader_log"
    finish_provider "$log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 3>&-

    # Wait for the old process to exit before rebinding the same address.
    # The reader retains its package, device identity and verified object locator.
    log="$observer/expiry-restarted-provider.log"
    start_expiry_provider restart-grace "$provider_uid" "$root/provider" "$log" 3>&-
    printf 'restarted\n' >&3
  } 3>"$observer/expiry.input"
  if ! wait "$replacement_pid"; then
    cat "$reader_log" >&2
    return 1
  fi
  replacement_pid=
  finish_provider "$log"
  local charge
  charge=$(grep -Ex 'Published storage charge: [1-9][0-9]* bytes' "$observer/expiry-provider.log")
  grep -Fxq "$charge" "$log"
  grep -Fx 'Agreement closed: catalog and object denied with zero content bytes.' "$reader_log"
  grep -Fx 'Restarted provider: catalog and object denied with zero content bytes after clock rollback.' "$reader_log"
  compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin"
  echo 'Clock jump trial passed: catalog and object returned UNAVAILABLE with zero content bytes; the same package recovered an identical file after clock correction.'
  echo 'Agreement expiry passed: offline retry recovered at expiry, new reservation denied, copy recovered at the last second of grace and preserved at closure.'
}

run_case() {
  local name=$1 bytes=$2 root="$work/$1"
  local owner_uid=$3 provider_uid=$(($3 + 1)) replacement_uid=$(($3 + 2))
  local admin_uid
  local observer="$root/observer" owner="$root/owner" provider="$root/provider" replacement="$root/replacement"
  # The desktop keyring needs a named account. Give it a distinct,
  # unprivileged UID with a fresh HOME, XDG directories and session bus.
  if [[ "$name" == multiblock || "$name" == cli ]]; then
    owner_uid=$(id -u games)
    admin_uid=$(id -u nobody)
    if [[ "$name" == cli ]]; then
      provider_uid=$(id -u nobody)
      admin_uid=$(id -u daemon)
      (( provider_uid != 0 && provider_uid != EUID && provider_uid != owner_uid && provider_uid != admin_uid ))
    fi
    (( owner_uid != 0 && admin_uid != 0 && owner_uid != admin_uid && owner_uid != EUID && admin_uid != EUID ))
  fi
  mkdir -m 0711 "$root"
  mkdir -m 0700 "$observer" "$observer/owner" "$observer/provider"
  sudo -n install -d -m 0700 -o "$owner_uid" -g "$owner_uid" "$owner"
  sudo -n install -d -m 0700 -o "$provider_uid" -g "$provider_uid" "$provider"
  role setup "$(id -u)" "$(id -g)" "$observer" </dev/null
  as_identity "$owner_uid" "$owner_uid" "$owner" sh -c 'cat >enrollment.json' <"$observer/owner/enrollment.json"
  as_identity "$provider_uid" "$provider_uid" "$provider" sh -c 'cat >enrollment.json' <"$observer/provider/enrollment.json"
  head -c "$bytes" /dev/urandom >"$observer/reference.bin"
  [[ "$(stat -c %s -- "$observer/reference.bin")" == "$bytes" ]]
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; } >"$observer/passphrase"
  as_identity "$owner_uid" "$owner_uid" "$owner" sh -c 'cat >source.bin' <"$observer/reference.bin"

  if [[ "$name" == reservations ]]; then
    test_concurrent_reservations "$root" "$owner_uid" "$provider_uid" "$replacement_uid"
    return
  fi

  if [[ "$name" == multiblock ]]; then
    test_reduced_upload_quota "$root" "$owner_uid" "$provider_uid"
  else
    start_provider provider "$provider_uid" "$provider" "$observer/upload.log"
    role owner "$owner_uid" "$owner_uid" "$owner" <"$observer/passphrase"
    finish_provider "$observer/upload.log"
  fi

  # Both original processes have exited. Hand off only the encrypted export
  # to a fresh profile, reading and writing as the owning roles throughout.
  as_identity "$owner_uid" "$owner_uid" "$owner" test -f source.bin
  as_identity "$owner_uid" "$owner_uid" "$owner" test -s enrollment.json
  as_identity "$provider_uid" "$provider_uid" "$provider" test -s enrollment.json
  as_identity "$provider_uid" "$provider_uid" "$provider" test -s store/grants.sqlite
  test -f "$observer/reference.bin"
  test -s "$observer/passphrase"
  handoff_recovery_package "$root" "$owner_uid" "$replacement_uid"
  if [[ "$name" == expiry ]]; then
    test_agreement_expiry "$root" "$owner_uid" "$provider_uid" "$replacement_uid"
    return
  fi
  if [[ "$name" == multiblock || "$name" == cli ]]; then
    prepare_restored_authority "$owner_uid" "$provider_uid" "$admin_uid" "$root"
  fi
  if [[ "$name" == cli ]]; then
    local log="$observer/serve.log" session="$root/keyring-session"
    interrupt_save_verification "$root" "$provider_uid" "$replacement_uid" "$replacement"

    # Keep a separate interrupted attempt untouched until revocation is confirmed.
    local revoked_reader="$root/revoked-reader" revoked_record
    sudo -n install -d -m 0700 -o "$replacement_uid" -g "$replacement_uid" "$revoked_reader"
    as_identity "$replacement_uid" "$replacement_uid" "$replacement" cp -- snapshot.hsrp "$revoked_reader/"
    interrupt_save_verification "$root" "$provider_uid" "$replacement_uid" "$revoked_reader"
    revoked_record=$(as_identity "$replacement_uid" "$replacement_uid" "$revoked_reader" sh -ec '
      set -- .hivescope-restore-*/restore-v1
      test "$#" -eq 1
      test -f "$1"
      printf "%s\n" "$1"')
    as_identity "$replacement_uid" "$replacement_uid" "$revoked_reader" cat -- "$revoked_record" >"$observer/restore-before-revocation"
    sudo -n install -d -m 0700 -o "$provider_uid" -g "$provider_uid" "$session"
    as_identity "$provider_uid" "$provider_uid" "$session" mkdir -m 0700 runtime
    mkfifo -m 0600 "$observer/serve.input"
    : >"$log"
    peer_namespace="$provider_namespace" as_identity "$provider_uid" "$provider_uid" "$session" \
      env XDG_RUNTIME_DIR="$session/runtime" XDG_DATA_HOME="$session/data" XDG_CONFIG_HOME="$session/config" \
      timeout -k 3s 90s dbus-run-session -- python3 -I "$work/test-serving-process.py" "$work/hivescope-provider" "$provider" \
      <"$observer/serve.input" >"$log" 2>&1 &
    provider_pid=$!
    {
      wait_for_line "$provider_pid" 'Serve CLI ready.' "$log"
      # Same store, identity and LAN address. Retry the original command
      # before any other recovery or local edit on the replacement.
      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" verify-reconnected <"$observer/passphrase" 3>&-
      compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" unconfirmed.bin 3>&-
      printf 'Verify-save disconnect trial passed: partial object read left the save unconfirmed, destination and intent intact; the same command confirmed %d bytes after reconnection.\n' "$bytes"

      verify_on_full_disk "$root" "$replacement_uid" 3>&-

      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" <"$observer/passphrase" 3>&-
      compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 'selected file.bin' 3>&-

      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" verify-save <"$observer/passphrase" 3>&-
      compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" unconfirmed.bin 3>&-
      printf 'Verify-save CLI passed on the virtual LAN: last-byte difference preserved; %d matching bytes confirmed after restart.\n' "$bytes"

      # Keep the physical-trial command alive with its verified object locator.
      # Only the observer can compare the reference and advance both processes.
      local trial_log="$observer/trial-recovery.log"
      mkfifo -m 0600 "$observer/trial.input"
      : >"$trial_log"
      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" trial \
        <"$observer/trial.input" >"$trial_log" 2>&1 3>&- &
      replacement_pid=$!
      {
        cat "$observer/passphrase" >&4
        wait_for_line "$replacement_pid" 'Trial CLI awaiting revocation.' "$trial_log"
        compare_trial_recovery "$replacement_uid" "$replacement" "$observer" "$bytes" 3>&- 4>&-
        printf 'hold-grant\n' >&3
        wait_for_line "$provider_pid" 'Active grant row held.' "$log"
        if revoke_restored_authority "$admin_uid" "$root" provider.grant >"$observer/unconfirmed.log" 2>&1 3>&- 4>&-; then
          echo 'Revocation unexpectedly confirmed while the grant update was blocked.' >&2
          return 1
        fi
        grep -Fq 'revocation saved locally, provider confirmation pending:' "$observer/unconfirmed.log"
        printf 'stop-pending\n' >&3
        wait_for_line "$provider_pid" 'Provider stopped with old active row and pending intent.' "$log"
        export_provider_grant "$provider_uid" "$admin_uid" "$root" pending.grant 'Pending revocation exported.' 3>&- 4>&-
        as_identity "$admin_uid" "$admin_uid" "$root/admin" cmp restored/revocation.bin pending.grant
        printf 'reopen-pending\n' >&3
        wait_for_line "$provider_pid" 'Pending provider reopened.' "$log"
        revoke_restored_authority "$admin_uid" "$root" pending.grant 3>&- 4>&- | grep -Fx 'Revocation confirmed.'
        printf 'restart\n' >&3
        wait_for_line "$provider_pid" 'Serve CLI restarted.' "$log"
        as_identity "$replacement_uid" "$replacement_uid" "$revoked_reader" python3 -I \
          "$work/test-recovery-terminal.py" "$work/hivescope" verify-revoked <"$observer/passphrase" 3>&- 4>&-
        as_identity "$replacement_uid" "$replacement_uid" "$revoked_reader" cat -- "$revoked_record" 3>&- 4>&- |
          cmp -- "$observer/restore-before-revocation" -
        compare_restored "$replacement_uid" "$revoked_reader" "$observer/reference.bin" unconfirmed.bin 3>&- 4>&-
        printf 'Verify-save revoked retry passed: catalog DENIED with 0 content bytes, save unconfirmed, %d destination bytes and original restore-v1 preserved.\n' "$bytes"
        printf 'revoked\n' >&4
      } 4>"$observer/trial.input"
      if ! wait "$replacement_pid"; then
        cat "$trial_log" >&2
        return 1
      fi
      replacement_pid=
      compare_trial_recovery "$replacement_uid" "$replacement" "$observer" "$bytes" 3>&-
      echo 'Grant export CLI passed: old active SQLite row preserved, exact pending revocation exported and confirmed on retry.'
      printf 'Trial CLI passed on the virtual LAN: %d recovered bytes identical before and after restart; catalog and object each DENIED with 0 content bytes.\n' "$bytes"

      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" revoked <"$observer/passphrase" 3>&-
      printf 'lock\n' >&3
      wait_for_line "$provider_pid" 'Initialized provider ready.' "$log"
      # Pin the new public identity once, before the owner's first request.
      as_identity "$provider_uid" "$provider_uid" "$session" cat initialized/provider.json \
        >"$observer/initialized.json" 3>&-
      role initialized-owner "$owner_uid" "$owner_uid" "$owner" <"$observer/initialized.json" 3>&-
      printf 'vault-restart\n' >&3
      wait_for_line "$provider_pid" 'Initialized provider restarted.' "$log"
      role stale-grant-owner "$owner_uid" "$owner_uid" "$owner" <"$observer/initialized.json" 3>&-
      printf 'finish\n' >&3
    } 3>"$observer/serve.input"
    finish_provider "$log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 'selected file.bin'
    printf 'Serve and recover CLI passed: two virtual LAN hosts, %d bytes verified; revoked read denied after restart; locked vault closed the provider.\n' "$bytes"
    printf 'Init-provider CLI passed: same pinned identity, store inode and signed grant state after provider and keyring process restarts.\n'
    return
  fi
  start_provider reopened-provider "$provider_uid" "$provider" "$observer/recovery.log"
  # Keep the same replacement process, device identity and verified catalog
  # across the restart. Only the observer can open the control pipe by name.
  mkfifo -m 0600 "$observer/replacement.input"
  : >"$observer/replacement.log"
  role replacement "$replacement_uid" "$replacement_uid" "$replacement" \
    <"$observer/replacement.input" >"$observer/replacement.log" 2>&1 &
  replacement_pid=$!
  {
    cat "$observer/passphrase" >&3
    wait_for_line "$replacement_pid" 'HiveScope replacement recovered' "$observer/replacement.log"
    compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 3>&-

    if [[ "$name" == multiblock ]]; then
      revoke_restored_authority "$admin_uid" "$root" provider.grant 3>&- | grep -Fx 'Revocation confirmed.'
    else
      role revoking-owner "$owner_uid" "$owner_uid" "$owner" </dev/null 3>&-
    fi
    finish_provider "$observer/recovery.log"
    start_provider revoked-provider "$provider_uid" "$provider" "$observer/revoked.log" 3>&-
    printf 'revoked\n' >&3
  } 3>"$observer/replacement.input"
  if ! wait "$replacement_pid"; then
    cat "$observer/replacement.log" >&2
    return 1
  fi
  replacement_pid=
  finish_provider "$observer/revoked.log"
  compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin"
  printf 'Isolated revocation passed: %s, catalog DENIED (0 bytes), object DENIED (0 bytes), %d restored bytes preserved.\n' "$name" "$bytes"
  if [[ "$name" == multiblock ]]; then
    echo 'Authority backup CLI passed: a new administrator revoked the live grant after restoring the original confirmed authority.'
  fi
}

# Eight 16-byte authentication tags bring this encrypted object to 32 MiB.
run_case reservations "$((32 * 1024 * 1024 - 8 * 16))" "$((first_uid + 13))"
run_case empty 0 "$first_uid"
run_case multiblock 4194305 "$((first_uid + 3))"
run_case cli 4194305 "$((first_uid + 6))"
run_case expiry 5 "$((first_uid + 10))"

# Run each phase in a fresh desktop session. The owner and provider only
# exchange public files; neither process can read the other role's keyring.
enrollment_phase() {
  local uid=$1 gid=$2 profile=$3 phase=$4
  keyring_command "$uid" "$gid" "$profile" python3 -I "$work/test-owner-enrollment.py" "$phase" "$work/hivescope-provider"
}

test_first_snapshot() {
  local owner_uid=$1 owner_gid=$2 owner=$3 provider_uid=$4 provider_gid=$5 provider=$6
  local password=$7 provider_password=$8 reader_uid=$((first_uid + 9)) reader="$work/snapshot-reader"
  local trial="$work/test-snapshot-process.py" binary="$work/hivescope-provider" log="$work/snapshot-provider.log"
  local reference="$work/snapshot-reference.bin" phrase
  phrase=$(od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n')
  head -c 4194305 /dev/urandom >"$reference"
  sudo -n install -d -m 0700 -o "$reader_uid" -g "$reader_uid" "$reader"
  as_identity "$owner_uid" "$owner_gid" "$owner" sh -c 'cat >"synthetic recording.bin"' <"$reference"
  as_identity "$provider_uid" "$provider_gid" "$provider" mkfifo -m 0600 snapshot.control
  peer_namespace="$provider_namespace" keyring_command "$provider_uid" "$provider_gid" "$provider" \
    python3 -I "$trial" provider "$binary" <<<"$provider_password" >"$log" 2>&1 &
  provider_pid=$!
  wait_for_line "$provider_pid" 'Snapshot grant provider ready.' "$log"
  keyring_command "$owner_uid" "$owner_gid" "$owner" "$binary" grant-read --profile other-owner \
    --provider 192.0.2.2:4001 <<<"$password" | grep -Fx 'Read grant confirmed.'
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo offline >snapshot.control'
  wait_for_line "$provider_pid" 'Snapshot provider offline.' "$log"
  keyring_command "$owner_uid" "$owner_gid" "$owner" python3 -I "$trial" prepare "$binary" <<<"$password"
  as_identity "$owner_uid" "$owner_gid" "$owner" cat other-owner/first-snapshot/manifest >"$work/snapshot.manifest"
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo accept >snapshot.control'
  wait_for_line "$provider_pid" 'Snapshot upload provider ready.' "$log"
  printf '%s\n%s\n' "$password" "$phrase" |
    keyring_command "$owner_uid" "$owner_gid" "$owner" python3 -I "$trial" finish "$binary"
  as_identity "$owner_uid" "$owner_gid" "$owner" cat selected.hsrp |
    as_identity "$reader_uid" "$reader_uid" "$reader" sh -c 'cat >selected.hsrp'
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo restart >snapshot.control'
  wait_for_line "$provider_pid" 'Snapshot read provider restarted.' "$log"
  as_identity "$provider_uid" "$provider_gid" "$provider" cat committed.manifest | cmp -- "$work/snapshot.manifest" -
  local fingerprint
  read -r fingerprint _ < <(sha256sum "$work/snapshot.manifest")
  as_identity "$owner_uid" "$owner_gid" "$owner" cat "other-owner/first-snapshot/$fingerprint.receipt" >"$work/snapshot.receipt"
  as_identity "$provider_uid" "$provider_gid" "$provider" cat committed.receipt | cmp -- "$work/snapshot.receipt" -
  as_identity "$reader_uid" "$reader_uid" "$reader" python3 -I "$trial" recover "$work/hivescope" <<<"$phrase"
  compare_restored "$reader_uid" "$reader" "$reference" 'recovered version.bin'
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo finish >snapshot.control'
  finish_provider "$log"
  echo 'First snapshot CLI passed: the independent reader located the saved version through its catalog and recovered all 4194305 original bytes after the source changed and the provider restarted.'
}

test_owner_enrollment() {
  local owner="$work/enrolling-owner" provider="$work/enrolling-provider"
  local owner_uid owner_gid provider_uid provider_gid password provider_password name
  owner_uid=$(id -u games)
  owner_gid=$(id -g games)
  provider_uid=$(id -u nobody)
  provider_gid=$(id -g nobody)
  (( owner_uid != 0 && provider_uid != 0 && owner_uid != provider_uid && owner_uid != EUID && provider_uid != EUID ))
  sudo -n install -d -m 0700 -o "$owner_uid" -g "$owner_gid" "$owner" "$owner/runtime"
  sudo -n install -d -m 0700 -o "$provider_uid" -g "$provider_gid" "$provider" "$provider/runtime"
  password=$(od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n')
  enrollment_phase "$owner_uid" "$owner_gid" "$owner" request <<<"$password"
  for name in owner other-owner; do
    as_identity "$owner_uid" "$owner_gid" "$owner" cat "$name/enrollment.json" |
      as_identity "$provider_uid" "$provider_gid" "$provider" sh -c 'cat >"$1"' sh "$name.json"
  done
  provider_password=$(od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n')
  peer_namespace="$provider_namespace" enrollment_phase "$provider_uid" "$provider_gid" "$provider" offer <<<"$provider_password" |
    as_identity "$owner_uid" "$owner_gid" "$owner" sh -c 'cat >fingerprints'
  for name in first second third; do
    as_identity "$provider_uid" "$provider_gid" "$provider" cat "$name/provider.json" |
      as_identity "$owner_uid" "$owner_gid" "$owner" sh -c 'cat >"$1"' sh "$name.json"
  done
  enrollment_phase "$owner_uid" "$owner_gid" "$owner" confirm <<<"$password"
  printf 'Owner enrollment CLI passed: wrong fingerprint and changed terms kept the agreement pending; the verified provider was pinned and a second provider was rejected.\n'

  local trial="$work/test-first-grant.py" binary="$work/hivescope-provider"
  local log="$work/first-grant-provider.log" owner_log="$work/first-grant-owner.log"
  as_identity "$provider_uid" "$provider_gid" "$provider" mkfifo -m 0600 grant.control
  peer_namespace="$provider_namespace" keyring_command "$provider_uid" "$provider_gid" "$provider" \
    python3 -I "$trial" provider "$binary" <<<"$provider_password" >"$log" 2>&1 &
  provider_pid=$!
  wait_for_line "$provider_pid" 'First grant relay ready.' "$log"
  keyring_command "$owner_uid" "$owner_gid" "$owner" python3 -I "$trial" issue "$binary" \
    <<<"$password" >"$owner_log" 2>&1 &
  replacement_pid=$!
  wait_for_line "$provider_pid" 'First grant connection held.' "$log"
  # Read the owner's saved bytes before allowing even the pinned handshake.
  as_identity "$owner_uid" "$owner_gid" "$owner" cat owner/first-read.grant >"$work/before-send.grant"
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo release >grant.control'
  if ! wait "$replacement_pid"; then
    cat "$owner_log" >&2
    return 1
  fi
  replacement_pid=
  wait_for_line "$provider_pid" 'First grant provider restarted.' "$log"
  as_identity "$provider_uid" "$provider_gid" "$provider" cat accepted.grant | cmp -- "$work/before-send.grant" -
  keyring_command "$owner_uid" "$owner_gid" "$owner" python3 -I "$trial" retry "$binary" <<<"$password"
  as_identity "$owner_uid" "$owner_gid" "$owner" cat owner/first-read.grant | cmp -- "$work/before-send.grant" -
  as_identity "$provider_uid" "$provider_gid" "$provider" timeout 5 sh -c 'echo finish >grant.control'
  finish_provider "$log"
  echo 'First read grant CLI passed: the 198 bytes saved before delivery were confirmed unchanged at generation 1 after the lost reply and provider restart.'
  test_first_snapshot "$owner_uid" "$owner_gid" "$owner" "$provider_uid" "$provider_gid" "$provider" "$password" "$provider_password"
}

test_owner_enrollment

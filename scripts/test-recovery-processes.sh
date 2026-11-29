#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run on Linux as an unprivileged observer with noninteractive sudo, iproute2 and setpriv.
set -euo pipefail
umask 077

if (( EUID == 0 )); then
  echo "Run this trial as a non-root user with sudo access." >&2
  exit 1
fi
work=$(mktemp -d /tmp/hivescope-recovery.XXXXXXXX)
readonly work
namespace="hs-recovery-$$"
namespace_created=false
provider_pid=
replacement_pid=
cleanup() {
  local result=$?
  trap - EXIT
  set +e
  if [[ -n "$provider_pid" ]]; then
    # The provider also has a test timeout if its peer exits early.
    wait "$provider_pid"
  fi
  if [[ -n "$replacement_pid" ]]; then
    wait "$replacement_pid"
  fi
  if [[ "$namespace_created" == true ]]; then
    sudo -n ip netns delete "$namespace" || result=1
  fi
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
first_uid=$((200000000 + $$ * 8))
for ((uid = first_uid; uid < first_uid + 6; ++uid)); do
  if (( uid == EUID )) || getent passwd "$uid" >/dev/null || getent group "$uid" >/dev/null; then
    echo "A trial credential is already assigned on this host." >&2
    exit 1
  fi
done

GOPROXY=off go test -mod=readonly -c -o "$work/conformance.test" ./internal/conformance
test_name=TestIsolatedRecoveryRole
"$work/conformance.test" -test.list "^$test_name$" | grep -Fxq "$test_name"
chmod 0711 "$work"
chmod 0555 "$work/conformance.test"
sudo -n ip netns add "$namespace"
namespace_created=true
sudo -n ip -n "$namespace" link set lo up

# Clean environment, closed supplementary groups and no privilege gain. Only
# the private working directory holds trial inputs. All three peers use TCP
# inside the same loopback-only namespace with no route to another host.
as_identity() {
  local uid=$1 gid=$2 profile=$3
  shift 3
  sudo -n ip netns exec "$namespace" setpriv --reuid="$uid" --regid="$gid" \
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
  role "$name" "$uid" "$uid" "$profile" </dev/null >"$log" 2>&1 &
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
  local uid=$1 profile=$2 reference=$3
  as_identity "$uid" "$uid" "$profile" cat restored.bin | cmp -- "$reference" -
}

run_case() {
  local name=$1 bytes=$2 root="$work/$1"
  local owner_uid=$3 provider_uid=$(($3 + 1)) replacement_uid=$(($3 + 2))
  local observer="$root/observer" owner="$root/owner" provider="$root/provider" replacement="$root/replacement"
  mkdir -m 0711 "$root"
  mkdir -m 0700 "$observer" "$observer/owner" "$observer/provider"
  sudo -n install -d -m 0700 -o "$owner_uid" -g "$owner_uid" "$owner"
  sudo -n install -d -m 0700 -o "$provider_uid" -g "$provider_uid" "$provider"
  head -c "$bytes" /dev/urandom >"$observer/reference.bin"
  [[ "$(stat -c %s -- "$observer/reference.bin")" == "$bytes" ]]
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; } >"$observer/passphrase"

  role setup "$(id -u)" "$(id -g)" "$observer" </dev/null
  as_identity "$owner_uid" "$owner_uid" "$owner" sh -c 'cat >enrollment.json' <"$observer/owner/enrollment.json"
  as_identity "$provider_uid" "$provider_uid" "$provider" sh -c 'cat >enrollment.json' <"$observer/provider/enrollment.json"
  as_identity "$owner_uid" "$owner_uid" "$owner" sh -c 'cat >source.bin' <"$observer/reference.bin"

  start_provider provider "$provider_uid" "$provider" "$observer/upload.log"
  role owner "$owner_uid" "$owner_uid" "$owner" <"$observer/passphrase"
  finish_provider "$observer/upload.log"

  # Both original processes have exited. Hand off only the encrypted export
  # to a fresh profile, reading and writing as the owning roles throughout.
  as_identity "$owner_uid" "$owner_uid" "$owner" test -f source.bin
  as_identity "$owner_uid" "$owner_uid" "$owner" test -s enrollment.json
  as_identity "$provider_uid" "$provider_uid" "$provider" test -s enrollment.json
  as_identity "$provider_uid" "$provider_uid" "$provider" test -s store/grants.sqlite
  test -f "$observer/reference.bin"
  test -s "$observer/passphrase"
  sudo -n install -d -m 0700 -o "$replacement_uid" -g "$replacement_uid" "$replacement"
  as_identity "$owner_uid" "$owner_uid" "$owner" cat snapshot.hsrp |
    as_identity "$replacement_uid" "$replacement_uid" "$replacement" sh -c 'cat >snapshot.hsrp'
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

    role revoking-owner "$owner_uid" "$owner_uid" "$owner" </dev/null 3>&-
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
}

run_case empty 0 "$first_uid"
run_case multiblock 4194305 "$((first_uid + 3))"

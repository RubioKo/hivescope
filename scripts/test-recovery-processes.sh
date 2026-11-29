#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run on Linux with noninteractive sudo, iproute2, setpriv, Python 3 and GNOME Secret Service.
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
  exec 3>&-  # Release the observer's control pipe even if a peer failed.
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
first_uid=$((200000000 + $$ * 12))
for ((uid = first_uid; uid < first_uid + 9; ++uid)); do
  if (( uid == EUID )) || getent passwd "$uid" >/dev/null || getent group "$uid" >/dev/null; then
    echo "A trial credential is already assigned on this host." >&2
    exit 1
  fi
done

GOPROXY=off go test -mod=readonly -c -o "$work/conformance.test" ./internal/conformance
CGO_ENABLED=0 GOPROXY=off go build -mod=readonly -o "$work/hivescope" ./cmd/hivescope
CGO_ENABLED=1 GOPROXY=off go build -mod=readonly -o "$work/hivescope-provider" ./cmd/hivescope
install -m 0444 scripts/test-recovery-terminal.py "$work/test-recovery-terminal.py"
install -m 0444 scripts/test-serving-process.py "$work/test-serving-process.py"
install -m 0444 scripts/test-owner-enrollment.py "$work/test-owner-enrollment.py"
test_name=TestIsolatedRecoveryRole
"$work/conformance.test" -test.list "^$test_name$" | grep -Fxq "$test_name"
chmod 0711 "$work"
chmod 0555 "$work/conformance.test" "$work/hivescope" "$work/hivescope-provider"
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

run_case() {
  local name=$1 bytes=$2 root="$work/$1"
  local owner_uid=$3 provider_uid=$(($3 + 1)) replacement_uid=$(($3 + 2))
  local observer="$root/observer" owner="$root/owner" provider="$root/provider" replacement="$root/replacement"
  # The desktop keyring needs a named account. Give it a distinct,
  # unprivileged UID with a fresh HOME, XDG directories and session bus.
  if [[ "$name" == cli ]]; then
    provider_uid=$(id -u nobody)
    (( provider_uid != 0 && provider_uid != EUID ))
  fi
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
  if [[ "$name" == cli ]]; then
    local log="$observer/serve.log" session="$root/keyring-session"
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
      as_identity "$replacement_uid" "$replacement_uid" "$replacement" python3 -I \
        "$work/test-recovery-terminal.py" "$work/hivescope" <"$observer/passphrase" 3>&-
      compare_restored "$replacement_uid" "$replacement" "$observer/reference.bin" 'selected file.bin' 3>&-
      role revoking-owner "$owner_uid" "$owner_uid" "$owner" </dev/null 3>&-
      printf 'restart\n' >&3
      wait_for_line "$provider_pid" 'Serve CLI restarted.' "$log"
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
run_case cli 4194305 "$((first_uid + 6))"

# Run each phase in a fresh desktop session. The owner and provider only
# exchange public files; neither process can read the other role's keyring.
enrollment_phase() {
  local uid=$1 gid=$2 profile=$3 phase=$4
  as_identity "$uid" "$gid" "$profile" env XDG_RUNTIME_DIR="$profile/runtime" \
    XDG_DATA_HOME="$profile/data" XDG_CONFIG_HOME="$profile/config" \
    timeout -k 3s 60s dbus-run-session -- python3 -I "$work/test-serving-process.py" --keyring-exec \
    python3 -I "$work/test-owner-enrollment.py" "$phase" "$work/hivescope-provider"
}

test_owner_enrollment() {
  local owner="$work/enrolling-owner" provider="$work/enrolling-provider"
  local owner_uid owner_gid provider_uid provider_gid password name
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
  { od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n'; echo; } |
    peer_namespace="$provider_namespace" enrollment_phase "$provider_uid" "$provider_gid" "$provider" offer |
    as_identity "$owner_uid" "$owner_gid" "$owner" sh -c 'cat >fingerprints'
  for name in first second third; do
    as_identity "$provider_uid" "$provider_gid" "$provider" cat "$name/provider.json" |
      as_identity "$owner_uid" "$owner_gid" "$owner" sh -c 'cat >"$1"' sh "$name.json"
  done
  enrollment_phase "$owner_uid" "$owner_gid" "$owner" confirm <<<"$password"
  printf 'Owner enrollment CLI passed: wrong fingerprint and changed terms kept the agreement pending; the verified provider was pinned and a second provider was rejected.\n'
}

test_owner_enrollment

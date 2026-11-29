# SPDX-License-Identifier: AGPL-3.0-only
"""Exercise administrative recovery with disposable, mutually private Linux profiles."""

from contextlib import contextmanager
import ctypes
import hashlib
import json
from pathlib import Path
import runpy
import sqlite3
import subprocess
import sys


def sibling(name):
    return runpy.run_path(str(Path(__file__).with_name(name)))


serving = sibling("test-serving-process.py")
terminal_exchange = sibling("test-recovery-terminal.py")["terminal_exchange"]
prompt = b"Authority backup passphrase: "


@contextmanager
def competing_restore():
    # Keep a private connection to the same disposable session bus alive
    # across the CLI call. A one-shot gdbus call would release its name on exit.
    dbus = ctypes.CDLL("libdbus-1.so.3")
    pointer = ctypes.c_void_p
    dbus.dbus_bus_get_private.argtypes = [ctypes.c_int, pointer]
    dbus.dbus_bus_get_private.restype = pointer
    dbus.dbus_bus_request_name.argtypes = [pointer, ctypes.c_char_p, ctypes.c_uint, pointer]
    dbus.dbus_bus_release_name.argtypes = [pointer, ctypes.c_char_p, pointer]
    dbus.dbus_connection_close.argtypes = dbus.dbus_connection_unref.argtypes = [pointer]
    dbus.dbus_connection_close.restype = dbus.dbus_connection_unref.restype = None
    connection = dbus.dbus_bus_get_private(0, None)  # DBUS_BUS_SESSION
    if not connection:
        raise RuntimeError("could not connect to the trial session bus")
    name = b"org.hivescope.RestoreAuthority"
    try:
        if dbus.dbus_bus_request_name(connection, name, 4, None) != 1:  # DO_NOT_QUEUE; primary owner
            raise RuntimeError("could not reserve the administrative restoration name")
        yield
        if dbus.dbus_bus_release_name(connection, name, None) != 1:
            raise RuntimeError("could not release the administrative restoration name")
    finally:
        dbus.dbus_connection_close(connection)
        dbus.dbus_connection_unref(connection)


def export(binary):
    # Only the original owner's private fixture contains these test seeds.
    # The provider reply and separately provisioned pin are public.
    fixture = json.loads(Path("enrollment.json").read_bytes())
    public = json.loads(Path("provider.json").read_bytes())
    terms = {k: v for k, v in public.items() if k not in {"store_id", "provider_key"}}
    encoded = (json.dumps(terms, sort_keys=True, separators=(",", ":")) + "\n").encode()
    profile = Path("original")
    profile.mkdir(mode=0o700)
    for name in ("owner.json", "enrollment.json"):
        (profile / name).write_bytes(encoded)
    if serving["identity_count"]() != 0:
        raise RuntimeError("the original owner requires an empty disposable login keyring")
    value = hashlib.sha256(encoded).digest() + bytes(fixture["AuthoritySeed"]) + bytes(fixture["UploaderSeed"])
    subprocess.run(
        ["secret-tool", "store", "--collection=" + serving["LOGIN"], "--label=HiveScope test owner",
         "application", "hivescope", "owner-agreement", terms["agreement_id"]],
        input=value.hex().encode("ascii"), stdout=subprocess.DEVNULL, check=True, timeout=10,
    )
    backup = Path("authority.hsab")
    command = [binary, "export-authority", "--profile", str(profile), "--output", str(backup)]
    password = sys.stdin.buffer.readline().rstrip(b"\n")
    prompts = [prompt, b"Confirm passphrase: "]
    status, output = terminal_exchange(command, [], password)
    if status == 0 or prompt in output or backup.exists():
        raise RuntimeError("an unconfirmed agreement reached authority export")
    pin = hashlib.sha256(bytes(fixture["Agreement"]["ProviderKey"])).hexdigest()
    result = subprocess.run(
        [binary, "confirm-owner", "--profile", str(profile), "--provider", "provider.json", "--fingerprint", pin],
        stdin=subprocess.DEVNULL, capture_output=True, check=True, timeout=10,
    )
    if result.stdout.splitlines() != [b"Agreement confirmed."]:
        raise RuntimeError("the original owner did not confirm its agreement")
    status, output = terminal_exchange(command, prompts, password)
    sealed = backup.read_bytes()
    if (status != 0 or b"Authority backup exported." not in output.splitlines()
            or len(sealed) != 145 or not sealed.startswith(b"HSAB\x01") or backup.stat().st_mode & 0o077):
        raise RuntimeError("the confirmed owner did not publish a private v1 authority backup")
    original = backup.stat()
    status, _ = terminal_exchange(command, prompts, password)
    if status == 0 or original.st_ino != backup.stat().st_ino or backup.read_bytes() != sealed:
        raise RuntimeError("repeating export replaced the original backup")
    for wrong_type, wrong_prompt, message, unexpected_path in (
        ([binary, "restore-authority", "--backup", "snapshot.hsrp", "--agreement", "original/confirmed.json",
          "--profile", "wrong-profile"], prompt, b"invalid HSAB export length", "wrong-profile"),
        ([binary, "recover", "--package", str(backup), "--destination", "wrong-file"],
         b"Recovery passphrase: ", b"could not unlock the recovery package", "wrong-file"),
    ):
        status, output = terminal_exchange(wrong_type, [wrong_prompt], password)
        if (status == 0 or message not in output or Path(unexpected_path).exists()
                or serving["identity_count"]() != 1 or any(Path(".").glob(".hivescope-init-*"))):
            raise RuntimeError("using the wrong export type did not stop locally before changing state")


def restore(binary):
    password = sys.stdin.buffer.readline().rstrip(b"\n")
    agreement = json.loads(Path("confirmed.json").read_bytes())
    folder = bytes.fromhex(agreement["folder_id"])
    changed = dict(agreement, folder_id=(bytes([folder[0] ^ 1]) + folder[1:]).hex())
    Path("different.json").write_text(json.dumps(changed), encoding="utf-8")
    destination = Path("restored")
    command = [binary, "restore-authority", "--profile", str(destination), "--backup", "authority.hsab", "--agreement"]
    if destination.exists() or serving["identity_count"]() != 0:
        raise RuntimeError("administrative restoration requires a fresh profile and empty login keyring")
    for phrase, record in ((b"wrong-" + password, "confirmed.json"), (password, "different.json")):
        status, _ = terminal_exchange([*command, record], [prompt], phrase)
        if (status == 0 or destination.exists() or any(Path(".").glob(".hivescope-init-*"))
                or serving["identity_count"]() != 0):
            raise RuntimeError("failed authority authentication changed the destination or keyring")
    with competing_restore():
        status, _ = terminal_exchange([*command, "confirmed.json"], [prompt], password)
        if (status == 0 or destination.exists() or any(Path(".").glob(".hivescope-init-*"))
                or serving["identity_count"]() != 0):
            raise RuntimeError("another restoration held the bus name but the profile or keyring changed")
    status, output = terminal_exchange([*command, "confirmed.json"], [prompt], password)
    if status != 0 or b"Authority restored." not in output.splitlines():
        raise RuntimeError("the new administrator could not restore the encrypted authority")
    restored_selector = {"application": "hivescope", "restored-authority": agreement["agreement_id"]}
    if (set(p.name for p in destination.iterdir()) != {"confirmed.json"}
            or json.loads((destination / "confirmed.json").read_bytes()) != agreement
            or serving["identity_count"]() != 1
            or serving["identity_count"](str(restored_selector)) != 1):
        raise RuntimeError("expected one administrative identity and the original confirmed terms")


def provider_grant():
    # The trusted operator extracts the actual committed record while the
    # provider is stopped. No owner file or provider private key is involved.
    with sqlite3.connect("file:store/grants.sqlite?mode=ro", uri=True) as store:
        record, = store.execute("SELECT record FROM enrollment WHERE id=1").fetchone()
    if len(record) != 198 or record[100] != 1:
        raise RuntimeError("expected a persisted active v1 grant")
    sys.stdout.buffer.write(record)


if __name__ == "__main__":
    phase = sys.argv[1]
    if phase == "public-profile":
        json.dump(serving["public_profile"](json.loads(Path("enrollment.json").read_bytes())), sys.stdout)
    elif phase == "provider-grant":
        provider_grant()
    else:
        {"export": export, "restore": restore}[phase](sys.argv[2])

# SPDX-License-Identifier: AGPL-3.0-only
"""Create one snapshot with the owner CLI and recover using only its encrypted export."""

from contextlib import closing
import hashlib
from pathlib import Path
import runpy
import sqlite3
import subprocess
import sys


serving = runpy.run_path(str(Path(__file__).with_name("test-serving-process.py")))
terminal = runpy.run_path(str(Path(__file__).with_name("test-recovery-terminal.py")))
address = "192.0.2.2:4001"
profile = "other-owner"
snapshot = Path(profile, "first-snapshot")
source = Path("synthetic recording.bin")
export = Path("selected.hsrp")


def control(expected):
    with Path("snapshot.control").open(encoding="ascii") as pipe:
        if pipe.readline() != expected + "\n":
            raise RuntimeError("unexpected snapshot trial phase")


def provider(binary):
    command = [binary, "serve", "--profile", "third", "--listen", address]
    streams = {"stdin": subprocess.DEVNULL, "stdout": subprocess.PIPE}
    with serving["managed"](command, **streams) as child:
        serving["wait_for_ready"](child, "Snapshot grant provider ready.")
        control("offline")
    print("Snapshot provider offline.", flush=True)
    control("accept")
    with serving["managed"]([*command, "--upload-quota-mib", "96"], **streams) as child:
        serving["wait_for_ready"](child, "Snapshot upload provider ready.")
        control("restart")
    with closing(sqlite3.connect("file:third/store/grants.sqlite?mode=ro", uri=True)) as db:
        rows = db.execute("SELECT manifest,receipt FROM upload_v1").fetchall()
        if len(rows) != 1 or len(rows[0][0]) != 276 or len(rows[0][1]) != 132:
            raise RuntimeError("expected exactly one committed upload and receipt after shutdown")
        # The observer will independently compare the owner's sealed manifest
        # and verified receipt with this provider-side copy.
        Path("committed.manifest").write_bytes(rows[0][0])
        Path("committed.receipt").write_bytes(rows[0][1])
    with serving["managed"](command, **streams) as child:
        serving["wait_for_ready"](child, "Snapshot read provider restarted.")
        control("finish")


def prepare(binary):
    command = [binary, "backup", "--profile", profile, "--provider", address, "--source", str(source)]
    failed = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=20)
    if failed.returncode == 0 or b"Snapshot stored." in failed.stdout or list(snapshot.glob("*.receipt")):
        raise RuntimeError("backup reported a stored copy while the provider was offline")
    export_command = [binary, "export-recovery", "--profile", profile, "--provider", address, "--output", str(export)]
    status, output = terminal["terminal_exchange"](export_command, [], b"unused trial password")
    if status == 0 or b"passphrase:" in output.lower() or export.exists():
        raise RuntimeError("the unconfirmed snapshot reached recovery package export")
    manifest = (snapshot / "manifest").read_bytes()
    clear = source.read_bytes()
    obj = (snapshot / "object").read_bytes()
    catalog = (snapshot / "catalog").read_bytes()
    if (len(clear) != 4 * 1024 * 1024 + 1 or len(obj) != len(clear) + 32 or clear[:64] in obj
            or source.name.encode() in catalog or catalog[:4] != b"HSC1"
            or len(manifest) != 276 or manifest[172:204] != hashlib.sha256(obj).digest()
            or manifest[244:276] != hashlib.sha256(catalog).digest()):
        raise RuntimeError("the retained manifest does not bind the encrypted object and catalog")
    # A resume or recovery which rereads this mutable source must fail the comparison.
    source.write_bytes(b"newer contents after preparing the snapshot\n")


def finish(binary):
    phrase = sys.stdin.buffer.readline().rstrip(b"\n")
    if not phrase:
        raise RuntimeError("missing disposable recovery package passphrase")
    command = [binary, "backup", "--profile", profile, "--provider", address, "--resume"]
    result = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=20)
    if result.returncode != 0 or result.stdout.splitlines() != [b"Snapshot stored."]:
        raise RuntimeError("resuming the initial snapshot did not confirm its receipt")
    command = [binary, "export-recovery", "--profile", profile, "--provider", address, "--output", str(export)]
    prompts = [b"Recovery package passphrase: ", b"Confirm passphrase: "]
    status, output = terminal["terminal_exchange"](command, prompts, phrase)
    sealed = export.read_bytes()
    if (status != 0 or b"Recovery package exported." not in output.splitlines() or len(sealed) != 255
            or sealed[:5] != b"HSRP\x01" or export.stat().st_mode & 0o077):
        raise RuntimeError("the owner did not export the expected private recovery package")
    inode = export.stat().st_ino
    status, _ = terminal["terminal_exchange"](command, prompts, phrase)
    if status == 0 or export.stat().st_ino != inode or export.read_bytes() != sealed:
        raise RuntimeError("repeating the export replaced an existing package")


def recover(binary):
    phrase = sys.stdin.buffer.readline().rstrip(b"\n")
    if not phrase or {f.name for f in Path(".").iterdir()} != {export.name}:
        raise RuntimeError("the replacement requires only the encrypted package and separate passphrase")
    destination = "recovered version.bin"
    status, reported = terminal["run_at_terminal"](binary, destination, phrase, package=str(export))
    if status != 0 or not reported or {f.name for f in Path(".").iterdir()} != {export.name, destination}:
        raise RuntimeError("the replacement could not recover the snapshot using its catalog")


if __name__ == "__main__":
    {"provider": provider, "prepare": prepare, "finish": finish, "recover": recover}[sys.argv[1]](sys.argv[2])

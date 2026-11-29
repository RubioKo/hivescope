# SPDX-License-Identifier: AGPL-3.0-only
"""Exercise the native offline enrollment commands in separate private homes."""

from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import subprocess
import sys


def run(binary, *args, accepted=True):
    result = subprocess.run([binary, *args], capture_output=True, timeout=15)
    if (result.returncode == 0) != accepted:
        raise RuntimeError(f"{args[0]} returned {result.returncode}, expected success={accepted}")
    return result.stdout.decode("ascii")


def fingerprint(key):
    return hashlib.sha256(bytes.fromhex(key)).hexdigest()


def request(binary):
    now = datetime.now(timezone.utc).replace(microsecond=0)
    output = run(binary, "init-owner", "--profile", "owner", "--start", now.strftime("%Y-%m-%dT%H:%M:%SZ"),
                 "--expiry", (now + timedelta(days=7)).strftime("%Y-%m-%dT%H:%M:%SZ"))
    terms = json.loads(Path("owner/enrollment.json").read_bytes())
    if set(terms) != {"version", "folder_id", "agreement_id", "authority_key", "uploader_key", "start", "expiry"}:
        raise RuntimeError("the enrollment export must contain exactly the public agreement fields")
    if (terms["authority_key"] == terms["uploader_key"] or output.splitlines() != [
        "Owner initialized.", "Authority key SHA-256: " + fingerprint(terms["authority_key"]),
        "Uploader key SHA-256: " + fingerprint(terms["uploader_key"]),
    ] or Path("owner/confirmed.json").exists()):
        raise RuntimeError("new owner profile or public key fingerprints differ from the pending enrollment")


def offer(binary):
    for name in ("first", "second"):
        output = run(binary, "init-provider", "--profile", name, "--enrollment", "enrollment.json")
        provider_key = json.loads(Path(name, "provider.json").read_bytes())["provider_key"]
        expected = "Provider key SHA-256: " + fingerprint(provider_key)
        if output.splitlines() != ["Provider initialized.", expected]:
            raise RuntimeError("provider did not display its enrolled key fingerprint")
        # The observer carries the original terminal output independently of
        # the returned JSON, as the operator would via the trusted channel.
        print(output.splitlines()[1].removeprefix("Provider key SHA-256: "))


def confirm(binary):
    first, second = Path("fingerprints").read_text(encoding="ascii").splitlines()
    if first == second:
        raise RuntimeError("expected two independent provider identities")
    cmd = ("confirm-owner", "--profile", "owner")
    saved = Path("owner/confirmed.json")
    enrollment = Path("owner/enrollment.json")
    original = enrollment.read_bytes()
    returned = json.loads(Path("first.json").read_bytes())
    changed = dict(returned, expiry=returned["expiry"].replace("Z", ".1Z"))
    Path("changed.json").write_text(json.dumps(changed), encoding="utf-8")

    # The expected digest differs in only the last hexadecimal digit.
    wrong = first[:-1] + ("1" if first[-1] == "0" else "0")
    for filename, pin in (("first.json", wrong), ("second.json", first), ("changed.json", first)):
        run(binary, *cmd, "--provider", filename, "--fingerprint", pin, accepted=False)
        if saved.exists() or enrollment.read_bytes() != original:
            raise RuntimeError("a mismatched provider or agreement changed the pending owner profile")

    # Even two matching JSON copies cannot rewrite the original keyring terms.
    try:
        amended = dict(json.loads(original), expiry=changed["expiry"])
        enrollment.write_text(json.dumps(amended), encoding="utf-8")
        run(binary, *cmd, "--provider", "changed.json", "--fingerprint", first, accepted=False)
        if saved.exists():
            raise RuntimeError("changing both public records confirmed an unapproved agreement")
    finally:
        enrollment.write_bytes(original)

    output = run(binary, *cmd, "--provider", "first.json", "--fingerprint", first)
    if output.splitlines() != ["Agreement confirmed."] or json.loads(saved.read_bytes()) != returned:
        raise RuntimeError("the command did not persist the verified provider and original terms")
    before, inode = saved.read_bytes(), saved.stat().st_ino
    run(binary, *cmd, "--provider", "first.json", "--fingerprint", first)
    run(binary, *cmd, "--provider", "second.json", "--fingerprint", second, accepted=False)
    if saved.read_bytes() != before or saved.stat().st_ino != inode:
        raise RuntimeError("a retry or conflicting provider replaced the original confirmation")


if __name__ == "__main__":
    {"request": request, "offer": offer, "confirm": confirm}[sys.argv[1]](sys.argv[2])

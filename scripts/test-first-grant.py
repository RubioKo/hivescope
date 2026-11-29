# SPDX-License-Identifier: AGPL-3.0-only
"""Cut the first grant reply after a real, freshly enrolled provider commits it."""

from contextlib import closing
import json
from pathlib import Path
import runpy
import select
import socket
import sqlite3
import subprocess
import sys


serving = runpy.run_path(str(Path(__file__).with_name("test-serving-process.py")))
address = "192.0.2.2:4001"
upstream = ("127.0.0.1", 4002)


def stored_record(db):
    entries = db.execute("SELECT record FROM enrollment").fetchall()
    if len(entries) != 1:
        raise RuntimeError("expected exactly one enrolled agreement")
    return entries[0][0]


def control(expected):
    with Path("grant.control").open(encoding="ascii") as stream:
        if stream.readline() != expected + "\n":
            raise RuntimeError("unexpected grant trial phase")


def drop_after_commit(client, server, db):
    # The relay cannot decrypt the transport. Check independent, committed
    # state before forwarding EACH provider write. An acknowledgement is
    # produced after commit, so none of its bytes can cross this boundary.
    peers = {client: server, server: client}
    while peers:
        ready, _, _ = select.select(list(peers), [], [], 10)
        if not ready:
            raise RuntimeError("timed out waiting for the signed grant")
        for source in ready:
            data = source.recv(65536)
            if source is server:
                record = stored_record(db)
                if record:
                    return record
            if data:
                peers[source].sendall(data)
            else:
                peers.pop(source).shutdown(socket.SHUT_WR)
    raise RuntimeError("the grant connection closed before commit")


def provider(binary):
    command = [binary, "serve", "--profile", "first", "--listen"]
    streams = {"stdin": subprocess.DEVNULL, "stdout": subprocess.PIPE}
    with closing(sqlite3.connect("file:first/store/grants.sqlite?mode=ro", uri=True)) as db:
        if stored_record(db) != b"":
            raise RuntimeError("expected an empty provider")
        with serving["managed"]([*command, "127.0.0.1:4002"], **streams) as child:
            serving["wait_for_ready"](child, "First grant backend ready.")
            with socket.create_server(("192.0.2.2", 4001)) as listener:
                listener.settimeout(15)
                print("First grant relay ready.", flush=True)
                client, _ = listener.accept()
                with client:
                    print("First grant connection held.", flush=True)
                    control("release")
                    with socket.create_connection(upstream, timeout=10) as server:
                        accepted = drop_after_commit(client, server, db)
        if len(accepted) != 198 or accepted[92:102] != (1).to_bytes(8, "big") + b"\x01\x01":
            raise RuntimeError("the dropped response did not follow a committed generation-one read grant")
        Path("accepted.grant").write_bytes(accepted)

        # This time the owner connects directly to the restarted executable.
        with serving["managed"]([*command, address], **streams) as child:
            serving["wait_for_ready"](child, "First grant provider restarted.")
            control("finish")
        if stored_record(db) != accepted:
            raise RuntimeError("the retry changed the provider's signed grant")


def issue(binary, retry):
    grant = Path("owner/first-read.grant")
    binding = json.loads(Path("owner/confirmed.json").read_bytes())
    selector = {"application": "hivescope", "first-reader": binding["agreement_id"]}
    if retry:
        original, inode = grant.read_bytes(), grant.stat().st_ino
    elif grant.exists() or serving["identity_count"](str(selector)):
        raise RuntimeError("the owner already has a first read credential")
    command = [binary, "grant-read", "--profile", "owner", "--provider", address]
    result = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=20)
    if retry:
        if (result.returncode != 0 or result.stdout.splitlines() != [b"Read grant confirmed."]
                or grant.read_bytes() != original or grant.stat().st_ino != inode):
            raise RuntimeError("the second CLI invocation did not confirm the original saved grant")
    elif result.returncode == 0 or result.stdout or b"pending" not in result.stderr.lower():
        raise RuntimeError("losing the acknowledgement must leave the saved grant pending")
    if serving["identity_count"](str(selector)) != 1 or grant.stat().st_mode & 0o077:
        raise RuntimeError("expected one reader key and a private saved grant")
    if retry:
        # Remove only this trial agreement's disposable reader, leaving its
        # authority and uploader available. Observe item paths, never seeds.
        before = serving["identity_count"]()
        subprocess.run(["secret-tool", "clear", "application", "hivescope", "first-reader", binding["agreement_id"]],
                       stdin=subprocess.DEVNULL, capture_output=True, check=True, timeout=5)
        failed = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
        if (failed.returncode != 1 or failed.stdout or b"requires the original reader key" not in failed.stderr
                or serving["identity_count"](str(selector)) != 0 or serving["identity_count"]() != before - 1
                or grant.read_bytes() != original or grant.stat().st_ino != inode):
            raise RuntimeError("a missing reader key must preserve the signed record and require the original key")


if __name__ == "__main__":
    if sys.argv[1] == "provider":
        provider(sys.argv[2])
    else:
        issue(sys.argv[2], retry=sys.argv[1] == "retry")

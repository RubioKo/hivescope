# SPDX-License-Identifier: AGPL-3.0-only
"""Exercise the built recovery command on a Linux terminal with synthetic inputs."""

import ctypes
import fcntl
import os
from pathlib import Path
import select
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time


def trial_failure(reason, status, output, passphrase):
    # Diagnostics from the disposable trial only. Suppress the transcript if
    # echo regressed; escape terminal control characters and bound CI output.
    if passphrase in output:
        return RuntimeError("the trial command exposed the passphrase")
    tail = bytes(output[-2048:])
    return RuntimeError(f"{reason}; exit status {status}; terminal output {tail!r}")


def terminal_exchange(command, prompts, passphrase, *, interrupt=None, restart_marker=None):
    master, terminal = os.openpty()
    before = termios.tcgetattr(terminal)
    output = bytearray()
    deadline = time.monotonic() + 15

    def collect(wait):
        if time.monotonic() >= deadline or len(output) > 65536:
            raise RuntimeError("the command exceeded the terminal trial limit")
        if select.select([master], [], [], wait)[0]:
            output.extend(os.read(master, 4096))
            return True
        return False

    def wait_for(child, marker, offset):
        while output.find(marker, offset) == -1:
            collect(0.05)
            if child.poll() is not None and output.find(marker, offset) == -1:
                if restart_marker is not None:
                    raise trial_failure("trial exited before expected message", child.returncode, output, passphrase)
                raise RuntimeError("the command exited before the expected terminal message")
        return output.index(marker, offset) + len(marker)

    try:
        with subprocess.Popen(
            command, stdin=terminal, stdout=terminal, stderr=terminal,
            start_new_session=True, preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0),
        ) as child:
            try:
                offset = 0
                for prompt in prompts:
                    offset = wait_for(child, prompt, offset)
                    if not before[3] & termios.ECHO or termios.tcgetattr(terminal)[3] & termios.ECHO:
                        raise RuntimeError("the hidden prompt did not disable terminal echo")
                    if interrupt == "signal":
                        child.send_signal(signal.SIGINT)
                    else:
                        os.write(master, b"\x03" if interrupt == "key" else passphrase + b"\n")
                if restart_marker is not None:
                    wait_for(child, restart_marker, offset)
                    print("Trial CLI awaiting revocation.", flush=True)
                    if (not select.select([sys.stdin], [], [], 30)[0]
                            or sys.stdin.buffer.readline(9) != b"revoked\n"):
                        raise RuntimeError("the observer did not confirm the provider restart")
                    os.write(master, b"revoked\n")
                    deadline = time.monotonic() + 15
                while child.poll() is None:
                    collect(0.05)
                while collect(0):
                    pass
            finally:
                if child.poll() is None:
                    child.kill()
            if termios.tcgetattr(terminal) != before:
                raise RuntimeError("the command did not restore the terminal")
            if passphrase in output:
                raise RuntimeError("the command exposed the passphrase")
            return child.returncode, bytes(output)
    finally:
        os.close(master)
        os.close(terminal)


def run_at_terminal(binary, destination, passphrase, *, package="snapshot.hsrp", interrupt=None, revoked=False):
    command = [binary, "recover", "--package", package, "--destination", str(destination)]
    status, output = terminal_exchange(command, [b"Recovery passphrase: "], passphrase, interrupt=interrupt)
    if revoked and b"the provider denied the read" not in output:
        raise RuntimeError("recovery did not report an authenticated read denial")
    return status, b"File recovered." in output


def check_partial_comparison(state, verify):
    # Queue filesystem events across the entire CLI run. A short-lived partial
    # file can be created and removed before a polling observer sees it.
    modify, create, delete = 0x02, 0x100, 0x200  # Linux inotify masks
    libc = ctypes.CDLL(None, use_errno=True)
    fd = libc.inotify_init1(os.O_CLOEXEC | os.O_NONBLOCK)
    if fd < 0:
        raise OSError(ctypes.get_errno(), "could not open inotify")
    try:
        if libc.inotify_add_watch(fd, os.fsencode(state), create | modify | delete) < 0:
            raise OSError(ctypes.get_errno(), "could not watch the restore directory")
        verify("unconfirmed")
        if not select.select([fd], [], [], 0)[0]:
            raise RuntimeError("the failed verification produced no comparison-file events")
        data = os.read(fd, 65536)
    finally:
        os.close(fd)

    header = struct.Struct("=iIII")  # struct inotify_event, followed by a padded name
    names, masks = set(), []
    offset = 0
    while offset < len(data):
        _, mask, _, length = header.unpack_from(data, offset)
        offset += header.size
        names.add(data[offset:offset + length].rstrip(b"\0"))
        masks.append(mask)
        offset += length
    if (len(names) != 1 or not next(iter(names)).startswith(b"compare-") or masks[0] != create
            or set(masks[1:-1]) != {modify} or masks[-1] != delete):
        raise RuntimeError(f"expected create/modify/delete for one comparison file; "
                           f"observed {len(names)} names and masks {masks}")


def verify_full_disk(binary, destination, state, verify):
    mib = 1024 * 1024
    size = destination.stat().st_size
    device = destination.stat().st_dev
    space = shutil.disk_usage(state)
    if (device in (os.stat("/").st_dev, os.stat(binary).st_dev) or state.stat().st_dev != device
            or size != 4 * mib + 1 or space.total > 32 * mib or space.free < 8 * mib):
        raise RuntimeError("the disk-full trial requires its own small volume and the multi-block fixture")
    with tempfile.TemporaryFile(dir=state.parent) as ballast:
        # Make room for the complete first block. The last byte of the second
        # block needs another filesystem block. A failed write need not have
        # written any bytes itself for a real partial file to need cleanup.
        if os.fstat(ballast.fileno()).st_dev != device:
            raise RuntimeError("the ballast must share the destination's disposable volume")
        first_block = size - 1
        os.posix_fallocate(ballast.fileno(), 0, space.free - first_block)
        available = shutil.disk_usage(state).free
        if available != first_block:
            raise RuntimeError(f"expected {first_block} bytes available for staging, got {available}")
        check_partial_comparison(state, verify)
    verify("confirmed")
    print("Verify-save disk-full trial passed: ENOSPC during comparison, partial temporary file removed, "
          f"destination and restore-v1 intact; same command confirmed {size} bytes after freeing space.", flush=True)


def verify_retained_save(binary, passphrase, mode):
    destination = Path("unconfirmed.bin")
    state, = Path(".").glob(".hivescope-restore-*")
    intent = state / "restore-v1"
    if intent.stat().st_size != 32 or list(state.iterdir()) != [intent]:
        raise RuntimeError("expected an intact restore intent from the previous process")
    command = [binary, "verify-save", "--package", "snapshot.hsrp", "--destination", str(destination),
               "--state", str(state)]

    def file_snapshot(path):
        metadata = path.stat()
        return metadata.st_dev, metadata.st_ino, metadata.st_mtime_ns, path.read_bytes()

    original_intent = file_snapshot(intent)

    def verify(expected):
        # Keep the independent reference outside this account. Here the reader
        # checks that verification did not rewrite even the differing version.
        before = file_snapshot(destination)
        status, output = terminal_exchange(command, [b"Recovery passphrase: "], passphrase)
        reported = []
        if b"Save confirmed." in output.splitlines():
            reported.append("confirmed")
        if b"destination differs from the verified version" in output:
            reported.append("different")
        if b"save remains unconfirmed" in output:
            reported.append("unconfirmed")
        if status != (0 if expected == "confirmed" else 1) or reported != [expected]:
            raise trial_failure(f"expected only the {expected} save outcome", status, output, passphrase)
        expect_denial = mode == "verify-revoked"
        denied = b"the provider denied the read" in output
        empty_catalog = b"the provider denied the read and sent 0 catalog content bytes" in output
        if denied != expect_denial or empty_catalog != expect_denial:
            raise trial_failure("unexpected catalog denial evidence", status, output, passphrase)
        space_error = b"could not write the comparison file: no space left on device" in output
        if space_error != (mode == "verify-disk-full" and expected == "unconfirmed"):
            raise trial_failure("unexpected comparison-file disk-space result", status, output, passphrase)
        if file_snapshot(destination) != before:
            raise RuntimeError(f"{expected} verification changed the destination")
        if list(state.iterdir()) != [intent] or file_snapshot(intent) != original_intent:
            raise RuntimeError(f"{expected} verification changed the restore record or left temporary files")

    if mode in ("verify-disconnected", "verify-revoked"):
        verify("unconfirmed")
        return
    if mode == "verify-reconnected":
        verify("confirmed")
        return
    if mode == "verify-disk-full":
        verify_full_disk(binary, destination, state, verify)
        return

    # The file has one byte in the second authenticated block. A length-only
    # or first-block comparison would incorrectly confirm this edit.
    with destination.open("r+b") as edited:
        edited.seek(-1, os.SEEK_END)
        last = edited.read(1)
        edited.seek(-1, os.SEEK_END)
        edited.write(bytes([last[0] ^ 1]))
    verify("different")
    with destination.open("r+b") as edited:
        edited.seek(-1, os.SEEK_END)
        edited.write(last)
    verify("confirmed")


def main():
    binary = sys.argv[1]
    passphrase = sys.stdin.buffer.readline().removesuffix(b"\n")
    if not passphrase:
        raise RuntimeError("missing synthetic passphrase")
    if sys.argv[2:] in (["provider-offline"], ["recover-at-expiry"], ["recover-after-retry"]):
        after_retry = sys.argv[2] == "recover-after-retry"
        destination = Path("recovered.bin" if after_retry else "at-expiry.bin")
        before = set(Path(".").iterdir())
        if after_retry and (before != {Path("snapshot.hsrp")}
                            or os.access("../owner/source.bin", os.R_OK)
                            or os.access("../observer/reference.bin", os.R_OK)):
            raise RuntimeError("the replacement must start with only its package and no access to the original")
        if destination in before:
            raise RuntimeError("expected a fresh recovery destination")
        command = [binary, "recover", "--package", "snapshot.hsrp", "--destination", str(destination)]
        status, output = terminal_exchange(command, [b"Recovery passphrase: "], passphrase)
        if sys.argv[2] == "provider-offline":
            expected = b"could not complete the transfer; check the provider and LAN connection"
            if (status != 1 or expected not in output or b"File recovered." in output
                    or b"denied the read" in output or before != set(Path(".").iterdir())):
                raise trial_failure("expected an unreachable provider and no local save", status, output, passphrase)
        elif status != 0 or b"File recovered." not in output.splitlines() or not destination.is_file():
            raise trial_failure("authorized recovery failed", status, output, passphrase)
        return
    if len(sys.argv) == 3 and sys.argv[2] in (
        "verify-save", "verify-disconnected", "verify-reconnected", "verify-revoked", "verify-disk-full",
    ):
        verify_retained_save(binary, passphrase, sys.argv[2])
        return
    if sys.argv[2:] == ["trial"]:
        command = [binary, "trial-recovery", "--package", "snapshot.hsrp", "--destination", "trial.bin"]
        marker = (b"Recovery saved. Compare the destination with the independent reference, "
                  b"confirm revocation, restart the provider, then type revoked.")
        status, output = terminal_exchange(command, [b"Recovery passphrase: "], passphrase, restart_marker=marker)
        lines = output.splitlines()
        if (status != 0 or lines.count(b"Catalog: DENIED, 0 content bytes") != 1
                or lines.count(b"Object: DENIED, 0 content bytes") != 1):
            raise trial_failure("trial did not confirm both empty denials", status, output, passphrase)
        return
    if sys.argv[2:] == ["revoked"]:
        before = set(Path(".").iterdir())
        destination = Path("after revocation.bin")
        if destination in before:
            raise RuntimeError("the negative control needs a fresh destination")
        status, reported = run_at_terminal(binary, destination, passphrase, revoked=True)
        if status == 0 or reported or set(Path(".").iterdir()) != before:
            raise RuntimeError("a revoked recovery succeeded or left files behind")
        return
    destination = Path("selected file.bin")
    fifo = Path("package.fifo")
    os.mkfifo(fifo, 0o600)
    invalid = subprocess.run(
        [binary, "recover", "--package", str(fifo), "--destination", str(destination)],
        stdin=subprocess.DEVNULL, capture_output=True, timeout=3,
    )
    if invalid.returncode == 0 or b"Recovery passphrase: " in invalid.stderr or destination.exists():
        raise RuntimeError("a FIFO was accepted as a recovery package")
    fifo.unlink()
    initial_files = set(Path(".").iterdir())

    redirected = subprocess.run(
        [binary, "recover", "--package", "snapshot.hsrp", "--destination", str(destination)],
        input=passphrase + b"\n", capture_output=True, timeout=3,
    )
    if (redirected.returncode == 0 or passphrase in redirected.stdout + redirected.stderr
            or set(Path(".").iterdir()) != initial_files):
        raise RuntimeError("a redirected passphrase was accepted or disclosed")

    for phrase, interrupt in [(b"wrong-" + passphrase, None), (passphrase, "key"), (passphrase, "signal")]:
        status, reported = run_at_terminal(binary, destination, phrase, interrupt=interrupt)
        if status == 0 or reported or set(Path(".").iterdir()) != initial_files:
            raise RuntimeError("failed or interrupted unlock changed the replacement profile")

    existing = Path("existing file.bin")
    existing.write_bytes(b"keep the previous file")
    status, reported = run_at_terminal(binary, existing, passphrase)
    if status == 0 or reported or existing.read_bytes() != b"keep the previous file":
        raise RuntimeError("the command failed to preserve an existing destination")

    package_link = Path("selected package.hsrp")
    package_link.symlink_to("snapshot.hsrp")
    status, reported = run_at_terminal(binary, destination, passphrase, package=package_link)
    if status != 0 or not reported or not destination.is_file():
        raise RuntimeError("the command did not recover the selected destination")
    if set(Path(".").iterdir()) != initial_files | {existing, package_link, destination}:
        raise RuntimeError("the command left unexpected state in the replacement profile")


if __name__ == "__main__":
    main()

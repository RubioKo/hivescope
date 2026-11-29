# SPDX-License-Identifier: AGPL-3.0-only
"""Run the provider executable inside the synthetic provider's private D-Bus session."""

from contextlib import contextmanager
import json
from pathlib import Path
import secrets
import select
import subprocess
import sys


LOGIN = "/org/freedesktop/secrets/collection/login"


@contextmanager
def managed(command, **options):
    with subprocess.Popen(command, **options) as child:
        try:
            yield child
        finally:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()


def require_identity_refusal(command, condition):
    result = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
    if (result.returncode == 0 or b"Provider ready." in result.stdout
            or b"provider identity unavailable" not in result.stderr):
        raise RuntimeError(f"the provider did not reject startup with a {condition} identity")


def prepare_profile(directory, command):
    enrollment = directory / "enrollment.json"
    fixture = json.loads(enrollment.read_bytes())
    agreement = fixture["Agreement"]
    public = {
        "version": 1,
        "store_id": bytes(fixture["StoreID"]).hex(),
        "provider_key": bytes(agreement["ProviderKey"]).hex(),
        "authority_key": bytes(agreement["AuthorityKey"]).hex(),
        "uploader_key": bytes(fixture["UploaderKey"]).hex(),
        "folder_id": bytes(agreement["FolderID"]).hex(),
        "agreement_id": bytes(agreement["AgreementID"]).hex(),
        "start": agreement["Start"],
        "expiry": agreement["Expiry"],
    }
    with (directory / "provider.json").open("x", encoding="utf-8") as profile:
        json.dump(public, profile)
    require_identity_refusal(command, "missing")
    try:
        subprocess.run(
            ["secret-tool", "store", "--collection=" + LOGIN, "--label=HiveScope",
             "application", "hivescope", "provider", public["provider_key"]],
            input=bytes(fixture["ProviderSeed"]).hex().encode("ascii"), check=True, timeout=10,
        )
    except subprocess.SubprocessError:
        raise RuntimeError("could not install the disposable provider identity in the login keyring") from None
    enrollment.unlink()


def wait_for_observer(command):
    if sys.stdin.readline() != command + "\n":
        raise RuntimeError("the observer did not authorize the next phase of the trial")


def wait_for_ready(child, marker):
    if not select.select([child.stdout], [], [], 10)[0] or child.stdout.readline() != b"Provider ready.\n":
        raise RuntimeError("the provider executable did not announce readiness")
    print(marker, flush=True)


def exercise(command):
    streams = {"stdin": subprocess.DEVNULL, "stdout": subprocess.PIPE}
    with managed(command, **streams) as child:
        wait_for_ready(child, "Serve CLI ready.")
        wait_for_observer("restart")
        child.terminate()
        if child.wait(timeout=10) != 0:
            raise RuntimeError("the provider did not shut down cleanly")

    with managed(command, **streams) as child:
        wait_for_ready(child, "Serve CLI restarted.")
        wait_for_observer("lock")
        if child.poll() is not None:
            raise RuntimeError("the provider exited before its keyring was locked")
        subprocess.run(
            ["gdbus", "call", "--session", "--dest", "org.freedesktop.secrets",
             "--object-path", "/org/freedesktop/secrets", "--method",
             "org.freedesktop.Secret.Service.Lock", "['" + LOGIN + "']"],
            stdout=subprocess.DEVNULL, check=True, timeout=5,
        )
        child.wait(timeout=10)
    require_identity_refusal(command, "locked")


def main():
    with managed(
        ["gnome-keyring-daemon", "--foreground", "--unlock", "--components=secrets"],
        stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
    ) as keyring:
        keyring.stdin.write(secrets.token_hex(32).encode("ascii"))
        keyring.stdin.close()
        subprocess.run(
            ["gdbus", "wait", "--session", "--timeout", "10", "org.freedesktop.secrets"],
            stdin=subprocess.DEVNULL, check=True, timeout=12,
        )
        directory = Path(sys.argv[2])
        command = [sys.argv[1], "serve", "--profile", str(directory), "--listen", "192.0.2.2:4001"]
        prepare_profile(directory, command)
        exercise(command)


if __name__ == "__main__":
    main()

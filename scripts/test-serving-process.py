# SPDX-License-Identifier: AGPL-3.0-only
"""Run the provider executable inside the synthetic provider's private D-Bus session."""

from contextlib import closing, contextmanager
import hashlib
import json
from pathlib import Path
import secrets
import select
import sqlite3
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


def public_profile(fixture):
    agreement = fixture["Agreement"]
    return {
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


def prepare_profile(directory, command):
    enrollment = directory / "enrollment.json"
    fixture = json.loads(enrollment.read_bytes())
    public = public_profile(fixture)
    if json.loads((directory / "provider.json").read_bytes()) != public:
        raise RuntimeError("the served profile differs from the grant export profile")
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


def exercise(command, directory):
    streams = {"stdin": subprocess.DEVNULL, "stdout": subprocess.PIPE}
    db_uri = (directory / "store" / "grants.sqlite").resolve().as_uri() + "?mode=ro"
    active = (directory / "provider.grant").read_bytes()
    if len(active) != 198 or active[100] != 1:
        raise RuntimeError("expected the exported signed active grant")
    select_record = "SELECT record FROM enrollment WHERE id=1"

    def check_pending_state():
        # Inspect with a fresh connection after releasing the original read
        # transaction. The database is evidence only, never the export source.
        with closing(sqlite3.connect(db_uri, uri=True)) as reopened:
            if (reopened.execute(select_record).fetchall() != [(active,)]
                    or not (directory / "store" / "grant.pending").is_file()):
                raise RuntimeError("expected the old SQLite row and a durable pending transition")

    with managed(command, **streams) as child:
        wait_for_ready(child, "Serve CLI ready.")
        wait_for_observer("hold-grant")
        # A SQLite reader in DELETE journal mode allows preflight checks and
        # publishing the real revocation intent, but prevents its row commit.
        with closing(sqlite3.connect(db_uri, uri=True)) as held:
            held.execute("BEGIN")
            if held.execute(select_record).fetchall() != [(active,)]:
                raise RuntimeError("the provider did not start with the exported active grant")
            print("Active grant row held.", flush=True)
            wait_for_observer("stop-pending")
        child.terminate()
        if child.wait(timeout=10) != 0:
            raise RuntimeError("the interrupted provider did not close")

    check_pending_state()
    print("Provider stopped with old active row and pending intent.", flush=True)
    wait_for_observer("reopen-pending")
    check_pending_state()  # Export itself must leave the transition outstanding.
    with managed(command, **streams) as child:
        wait_for_ready(child, "Pending provider reopened.")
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


@contextmanager
def unlocked_keyring(password):
    with managed(
        ["gnome-keyring-daemon", "--foreground", "--unlock", "--components=secrets"],
        stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
    ) as keyring:
        keyring.stdin.write(password)
        keyring.stdin.close()
        subprocess.run(
            ["gdbus", "wait", "--session", "--timeout", "10", "org.freedesktop.secrets"],
            stdin=subprocess.DEVNULL, check=True, timeout=12,
        )
        yield


def store_identity(profile):
    files = (profile / "store", profile / "store" / "grants.sqlite")
    return [(s.st_dev, s.st_ino) for s in (path.stat() for path in files)]


def identity_count(attributes="{'application': 'hivescope'}"):
    # SearchItems returns only object paths. The observer never reads a seed.
    entries = subprocess.run(
        ["gdbus", "call", "--session", "--dest", "org.freedesktop.secrets",
         "--object-path", LOGIN, "--method", "org.freedesktop.Secret.Collection.SearchItems",
         attributes], capture_output=True, check=True, timeout=5,
    )
    return entries.stdout.count(("'" + LOGIN + "/").encode("ascii"))


def serve_initialized(command, ready, advance):
    with managed(command, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE) as child:
        wait_for_ready(child, ready)
        wait_for_observer(advance)
        child.terminate()
        if child.wait(timeout=10) != 0:
            raise RuntimeError("the initialized provider did not stop cleanly")


def main():
    password = secrets.token_hex(32).encode("ascii")
    directory = Path(sys.argv[2])
    fresh = Path.cwd() / "initialized"
    source = Path.cwd() / "public-enrollment.json"
    init = [sys.argv[1], "init-provider", "--profile", str(fresh), "--enrollment", str(source)]
    address = ["--listen", "192.0.2.2:4001"]
    command = [sys.argv[1], "serve", "--profile", str(directory), *address]
    new_command = [sys.argv[1], "serve", "--profile", str(fresh), *address]
    with unlocked_keyring(password):
        prepare_profile(directory, command)
        exercise(command, directory)
        # exercise() leaves the login keyring locked. The new agreement contains
        # only the owner's public enrollment, with neither provider key nor seed.
        public = json.loads((directory / "provider.json").read_bytes())
        terms = {k: v for k, v in public.items() if k not in {"provider_key", "store_id"}}
        source.write_text(json.dumps(terms), encoding="utf-8")
        locked = subprocess.run(init, stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
        if locked.returncode == 0 or fresh.exists():
            raise RuntimeError("initialization with a locked keyring published a profile")

    with unlocked_keyring(password):
        if identity_count() != 1:
            raise RuntimeError("the disposable keyring must contain only the original recovery provider")
        created = subprocess.run(init, stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
        if created.returncode != 0:
            raise RuntimeError("could not initialize a provider with the unlocked keyring")
        profile = (fresh / "provider.json").read_bytes()
        binding = json.loads(profile)
        if (set(binding) != set(public) or any(binding[k] != v for k, v in terms.items())
                or binding["store_id"] == public["store_id"] or binding["provider_key"] == public["provider_key"]):
            raise RuntimeError("initialization did not bind fresh provider identifiers to the supplied enrollment")
        fingerprint = hashlib.sha256(bytes.fromhex(binding["provider_key"])).hexdigest().encode("ascii")
        if created.stdout.splitlines() != [b"Provider initialized.", b"Provider key SHA-256: " + fingerprint]:
            raise RuntimeError("initialization did not report the enrolled public key fingerprint")
        original = store_identity(fresh)
        duplicate = subprocess.run(init, stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
        if duplicate.returncode == 0 or identity_count() != 2:
            raise RuntimeError("repeat initialization accepted the profile or changed its enrolled identities")
        serve_initialized(new_command, "Initialized provider ready.", "vault-restart")

    # A newly launched daemon must unlock the same persistent login collection.
    # The owner pins the first public key and checks the first signed grant on the LAN.
    with unlocked_keyring(password):
        serve_initialized(new_command, "Initialized provider restarted.", "finish")
        if store_identity(fresh) != original or (fresh / "provider.json").read_bytes() != profile:
            raise RuntimeError("reopening the initialized provider replaced its store or enrollment")


if __name__ == "__main__":
    if sys.argv[1] == "--keyring-exec":
        # The first line unlocks this disposable session. A second, optional
        # line carries a separate backup passphrase to a terminal driver.
        password = sys.stdin.buffer.readline().rstrip(b"\n")
        if not password:
            raise RuntimeError("missing disposable keyring passphrase")
        child_input = sys.stdin.buffer.read(258)
        if len(child_input) > 257:
            raise RuntimeError("trial input exceeded its bound")
        with unlocked_keyring(password):
            subprocess.run(sys.argv[2:], input=child_input, check=True)
    else:
        main()

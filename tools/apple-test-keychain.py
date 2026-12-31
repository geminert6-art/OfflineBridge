#!/usr/bin/env python3
"""Run a validation command with a clean macOS file keychain in a DISPOSABLE user.

Only keychain paths are queried; no signing identities/credentials are read or
imported. Restores the previous default/search list in finally. Never run this
in a person's everyday Mac account. CI uses an ephemeral hosted runner.
"""
from pathlib import Path
import os
import secrets
import shlex
import subprocess
import sys
import tempfile


def invoke(operation, *args, output=False):
    p = subprocess.run(['/usr/bin/security', operation, *args], stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, text=True, check=False)
    if p.returncode:
        # In particular, don't disclose create/unlock arguments or local paths.
        raise RuntimeError(f'Could not complete temporary keychain operation: {operation}')
    return shlex.split(p.stdout) if output else None


def main(argv):
    if sys.platform != 'darwin' or os.environ.get('OB_DISPOSABLE_MAC_USER') != '1':
        raise RuntimeError('Native macOS tests require a disposable Mac user. See tools/APPLE_BUILD.md.')
    if not argv:
        raise RuntimeError('Missing validation command.')
    previous = invoke('default-keychain', '-d', 'user', output=True)
    search = invoke('list-keychains', '-d', 'user', output=True)
    if len(previous) != 1 or not search:
        raise RuntimeError('Cannot preserve the existing keychain configuration.')
    with tempfile.TemporaryDirectory(prefix='offlinebridge-test-keychain-') as td:
        name = str(Path(td).resolve() / 'fixtures.keychain-db')
        password = secrets.token_hex(32)
        try:
            invoke('create-keychain', '-p', password, name)
            invoke('set-keychain-settings', '-lut', '7200', name)
            invoke('unlock-keychain', '-p', password, name)
            # All generic password queries/writes resolve only in the fixture.
            invoke('list-keychains', '-d', 'user', '-s', name)
            invoke('default-keychain', '-d', 'user', '-s', name)
            check = invoke('default-keychain', '-d', 'user', output=True)
            if len(check) != 1 or Path(check[0]).resolve() != Path(name):
                raise RuntimeError('Could not isolate test keychain.')
            return subprocess.run(argv, check=False).returncode
        finally:
            try:
                invoke('list-keychains', '-d', 'user', '-s', *search)
                invoke('default-keychain', '-d', 'user', '-s', previous[0])
            finally:
                if Path(name).exists():
                    invoke('delete-keychain', name)


if __name__ == '__main__':
    try:
        sys.exit(main(sys.argv[1:]))
    except (OSError, ValueError, RuntimeError) as exc:
        sys.exit(str(exc))

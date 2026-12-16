#!/usr/bin/env python3
"""Pull completed PostgreSQL dumps over SSH, storing only age ciphertext locally."""
import argparse
import datetime as dt
import fcntl
import hashlib
import os
from pathlib import Path
import re
import subprocess as sp
import tempfile

NAME = re.compile(r'(main|fscc)-(\d{8}-\d{4})\.sql\.gz')
SSH = ['/usr/bin/ssh', '-n', '-T', '-oBatchMode=yes', '-oStrictHostKeyChecking=yes',
       '-oConnectTimeout=12', '-oServerAliveInterval=20', '-oServerAliveCountMax=3']
REMOTE = 'cd /var/backups/pgsql && '
LIST = """set -e
for f in main-*.sql.gz fscc-*.sql.gz; do
  [ -f "$f" ] && [ ! -L "$f" ] || continue
  sha256sum -- "$f"
done"""


def parse_list(output):
    items = {}
    for line in output.splitlines():
        fields = line.split()
        if len(fields) != 2 or not re.fullmatch('[0-9a-f]{64}', fields[0]) or not NAME.fullmatch(fields[1]):
            raise ValueError('invalid backup listing')
        digest, name = fields
        if name in items:
            raise ValueError('duplicate backup name')
        items[name] = digest
    if not any(n.startswith('main-') for n in items):
        raise ValueError('no main backup')
    return items


def verify(age, key, path, expected):
    h = hashlib.sha256()
    with sp.Popen([age, '-d', '-i', key, path], stdout=sp.PIPE) as proc:
        for block in iter(lambda: proc.stdout.read(1 << 20), b''):
            h.update(block)
        if proc.wait() or h.hexdigest() != expected:
            raise ValueError('decryption or SHA-256 mismatch: ' + path.name)


def receive(ssh, age, key, recipient, dest, name, digest):
    # Bind the complete source digest to the filename, never replace a good copy.
    final = dest / (name + '.' + digest + '.age')
    if final.exists():
        verify(age, key, final, digest)
        return False
    with tempfile.NamedTemporaryFile(dir=dest, prefix='.partial-') as out:
        with sp.Popen(ssh + [REMOTE + 'gzip -t -- ' + name + ' && cat -- ' + name],
                      stdout=sp.PIPE) as src:
            try:
                sp.run([age, '-r', recipient], stdin=src.stdout, stdout=out, check=True)
            finally:
                src.stdout.close()
            if src.wait():
                raise RuntimeError('source failed: ' + name)
        out.flush()
        os.fsync(out.fileno())
        verify(age, key, Path(out.name), digest)
        os.link(out.name, final)
    return True


def main():
    os.umask(0o077)
    p = argparse.ArgumentParser()
    p.add_argument('host')
    p.add_argument('key', type=Path)
    p.add_argument('dest', type=Path)
    args = p.parse_args()
    if not re.fullmatch(r'[a-zA-Z0-9_][a-zA-Z0-9_@.\-]*', args.host):
        p.error('invalid host')
    home = Path(__file__).resolve().parent
    args.dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    for path in (args.dest, args.key, args.key.parent):
        if path.is_symlink() or path.stat().st_uid != os.getuid() or path.stat().st_mode & 0o077:
            raise ValueError('unsafe permissions: ' + str(path))
    lock = (args.dest / '.lock').open('a')
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    ssh = SSH + [args.host]
    items = parse_list(sp.check_output(ssh + [REMOTE + LIST], text=True, timeout=180))
    recipient = sp.check_output([home / 'age-keygen', '-y', args.key], text=True).strip()
    added = 0
    failures = []
    for name, digest in sorted(items.items(), reverse=True):
        try:
            added += receive(ssh, home / 'age', args.key, recipient, args.dest, name, digest)
        except (OSError, RuntimeError, ValueError, sp.SubprocessError) as exc:
            failures.append(name)
            print('FAILED', name, str(exc), flush=True)
    print(dt.datetime.now().astimezone().isoformat(), 'archives', len(items), 'added', added,
          'failed', len(failures), flush=True)
    if failures:
        raise SystemExit(1)


if __name__ == '__main__':
    main()

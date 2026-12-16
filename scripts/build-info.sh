#!/usr/bin/env bash
# Source identity for local builds. --check rejects edits during precompilation.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
python3 - "$@" <<'PY'
import datetime
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def git(*args):
    return subprocess.check_output(['git', *args])


def source_digest():
    # Hash bytes from the working tree, including new non-ignored files. Never
    # hash .env overrides, generated release metadata or prebuilt binaries.
    paths = git('ls-files', '-z', '--cached', '--others', '--exclude-standard', '--',
                'microservices', 'platform', 'scripts', 'freeswitch-cc', 'deploy')
    digest = hashlib.sha256()
    for name in sorted(set(paths.split(b'\0')) - {b''}):
        path = Path(os.fsdecode(name))
        if path.name.startswith('.env') or '.bin' in path.parts or name == b'microservices/web/public/version.json':
            continue
        if path.is_symlink():
            data = b'L' + os.fsencode(os.readlink(path))
        elif path.is_file():
            data = (b'X' if path.stat().st_mode & 0o111 else b'F') + path.read_bytes()
        else:
            continue  # deleted files do not belong to the build
        digest.update(name + b'\0' + hashlib.sha256(data).digest())
    return digest.hexdigest()


files = (Path('BUILD_INFO.json'), Path('microservices/web/public/version.json'))
info = dict(sha=git('rev-parse', '--short=12', 'HEAD').decode().strip(),
            branch=git('rev-parse', '--abbrev-ref', 'HEAD').decode().strip(),
            dirty=len(git('status', '--porcelain').splitlines()), source_sha256=source_digest())
try:
    prior = json.loads(files[0].read_bytes())
    unchanged = (isinstance(prior, dict) and all(prior.get(k) == v for k, v in info.items())
                 and prior.get('generated_at') and files[0].read_bytes() == files[1].read_bytes())
except (OSError, ValueError):
    unchanged = False
if '--check' in sys.argv:
    if not unchanged:
        sys.exit('[build-info] 编译期间源码或版本文件发生变化，请重新构建')
    sys.exit(0)
if os.getenv('GAK_SYNC_CONTINUOUS') == '1' and unchanged:
    sys.exit(0)
info['generated_at'] = datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
body = json.dumps(info, separators=(',', ':')) + '\n'
for path in files:
    with tempfile.NamedTemporaryFile(mode='w', dir=path.parent, delete=False) as tmp:
        tmp.write(body)
    os.chmod(tmp.name, 0o644)
    os.replace(tmp.name, path)
if '-q' not in sys.argv:
    print('[build-info]', body.strip())
PY

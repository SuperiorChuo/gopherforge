#!/usr/bin/env python3
"""Discover CI coverage and run the ancillary Go modules with explicit skip policy."""

import argparse
import json
import os
from pathlib import Path
import runpy
import signal
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
# Services retain their existing service jobs. Every other tracked module must
# have an explicit CI assignment here; newly added or missing modules fail closed.
SERVICE_MODULE = 'microservices/services'
HERMES_PACKAGE = 'github.com/go-admin-kit/clients/hermes-manager/internal/adapter'
CONTROL_PACKAGE = 'github.com/SuperiorChuo/go-freeswitch-cc/control-api'
POLICY = {
    'clients/hermes-manager': {
        'runners': ['ubuntu-24.04', 'macos-15', 'windows-2022'],
        'allow_skip': [HERMES_PACKAGE + '::' + name for name in (
            'TestE2EInstallRealArtifact', 'TestE2EManagedProfileAcceptedByHermes',
            'TestE2EModelTokenActuallyResolves')],
        'allow_empty': [],
        'require_tests': [HERMES_PACKAGE + '::' + name for name in (
            'TestLifecycleUpgradeAndRollback', 'TestLifecycleExplicitRetry',
            'TestLifecycleRollbackStartFailureKeepsTargetQuarantined',
            'TestLifecycleInterruptedRecovery')],
    },
    'freeswitch-cc/control-api': {
        'runners': ['ubuntu-24.04'], 'allow_skip': [],
        'allow_empty': [CONTROL_PACKAGE + '/' + package for package in (
            'cmd', 'internal/config', 'internal/fullread', 'internal/store', 'internal/webhook')],
    },
    'microservices/tools/dbdoc': {
        'runners': ['ubuntu-24.04'], 'allow_skip': [],
        'allow_empty': ['github.com/go-admin-kit/tools/dbdoc'],
    },
}


def discover(root):
    scan = runpy.run_path(str(ROOT / 'scripts/scan-go-modules.py'))['scan_modules']
    actual = set(scan(root))
    expected = {SERVICE_MODULE, *POLICY}
    if actual != expected:
        raise ValueError(f'Go CI coverage mismatch: unassigned={sorted(actual - expected)}; '
                         f'missing={sorted(expected - actual)}')
    return sorted(POLICY)


def matrix(root):
    return {'include': [{'module': module, 'os': runner}
                        for module in discover(root) for runner in POLICY[module]['runners']]}


def run_stage(command, directory, env, log):
    # The checker creates its own Go process group. Forward termination to the
    # checker and give its inner cleanup time to finish before escalation.
    stop = runpy.run_path(str(ROOT / 'scripts/verify-go-tests.py'))['stop_process']
    process = None
    previous = signal.getsignal(signal.SIGTERM)

    def terminated(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, terminated)
    try:
        with log.open('w', encoding='utf-8') as output:
            try:
                process = subprocess.Popen(
                    command, cwd=directory, env=env, stdout=output, stderr=subprocess.STDOUT,
                    start_new_session=os.name != 'nt',
                    creationflags=subprocess.CREATE_NEW_PROCESS_GROUP if os.name == 'nt' else 0)
                return process.wait()
            finally:
                if process is not None and process.poll() is None:
                    stop(process, timeout_seconds=30)
    finally:
        signal.signal(signal.SIGTERM, previous)


def verify(root, modules, destination):
    env = os.environ | {'GOWORK': 'off', 'PYTHONUTF8': '1'}
    # Ordinary CI must never accidentally trigger the opt-in installer.
    if env.get('GAK_HERMES_E2E') == '1':
        raise ValueError('ordinary module checks reject GAK_HERMES_E2E=1; use hermes-e2e explicitly')
    runs = []
    for module in modules:
        policy = POLICY[module]
        output = destination / module
        output.mkdir(parents=True)
        checker = [sys.executable, '-B', str(ROOT / 'scripts/verify-go-tests.py'), '--strict',
                   '--json-output', str(output / 'tests.jsonl')]
        for case in policy.get('require_tests', []):
            checker += ['--require-test', case]
        for case in policy['allow_skip']:
            checker += ['--allow-skip', case]
        for package in policy['allow_empty']:
            checker += ['--allow-empty-package', package]
        checker += ['./...']
        commands = [('build', ['go', 'build', './...']), ('vet', ['go', 'vet', './...']),
                    ('test', checker)]
        run = {'module': module, 'policy': policy, 'steps': [], 'verification': 'FAILED'}
        runs.append(run)
        for stage, command in commands:
            print(f'== {module}: {stage} ==', flush=True)
            started = time.monotonic()
            try:
                code = run_stage(command, root / module, env, output / (stage + '.log'))
                text = (output / (stage + '.log')).read_text(encoding='utf-8')
            except OSError as error:
                code, text = 1, str(error) + '\n'
            (output / (stage + '.log')).write_text(text, encoding='utf-8')
            print(text, end='', flush=True)
            run['steps'].append({'stage': stage, 'command': command, 'exit': code,
                                 'seconds': round(time.monotonic() - started, 3)})
            (destination / 'summary.json').write_text(json.dumps(runs, indent=2) + '\n', encoding='utf-8')
            if code:
                return code if 0 < code < 126 else 1
        run['verification'] = 'PASSED'
        (destination / 'summary.json').write_text(json.dumps(runs, indent=2) + '\n', encoding='utf-8')
    print(f'Ancillary Go verification=PASSED; {len(runs)} modules', flush=True)
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=ROOT)
    parser.add_argument('--output-dir', type=Path,
                        help='parent for a fresh run directory with logs, JSON and summary')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--matrix', action='store_true')
    mode.add_argument('--module', choices=sorted(POLICY))
    args = parser.parse_args()
    root = args.root.resolve(strict=True)
    if args.matrix:
        print(json.dumps(matrix(root)))
        return 0
    modules = discover(root)
    if args.module:
        modules = [args.module]
    parent = args.output_dir or os.environ.get('GO_VALIDATION_OUTPUT_DIR')
    if parent:
        parent = Path(parent).resolve()
        parent.mkdir(parents=True, exist_ok=True)
        destination = Path(tempfile.mkdtemp(prefix='go-validation-', dir=parent))
        print(f'Go validation evidence: {destination}', flush=True)
        return verify(root, modules, destination)
    with tempfile.TemporaryDirectory(prefix='go-validation-') as directory:
        return verify(root, modules, Path(directory))


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError, RuntimeError, subprocess.SubprocessError) as error:
        sys.exit('Ancillary Go verification failed: ' + str(error))

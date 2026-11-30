#!/usr/bin/env python3
"""Run Go race tests and verify their JSON terminal results, including required cases."""
import argparse
import json
import os
from pathlib import Path
import signal
import subprocess
import sys


def stop_process(process, windows=None, timeout_seconds=10):
    """Stop the test process tree on interruption on both POSIX and Windows."""
    if windows is None:
        windows = os.name == 'nt'
    if windows:
        subprocess.run(['taskkill', '/PID', str(process.pid), '/T', '/F'],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False)
        try:
            process.wait(timeout=timeout_seconds)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
        return
    try:
        os.killpg(process.pid, signal.SIGTERM)
        process.wait(timeout=timeout_seconds)
    except subprocess.TimeoutExpired:
        os.killpg(process.pid, signal.SIGKILL)
        process.wait()
    except ProcessLookupError:
        process.wait()


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--strict', action='store_true', help='reject unlisted skipped tests/packages')
    parser.add_argument('--require-test', action='append', default=[], metavar='PACKAGE::TEST')
    parser.add_argument('--allow-skip', action='append', default=[], metavar='PACKAGE::TEST',
                        help='explicit opt-in test allowed to skip in a strict ordinary run')
    parser.add_argument('--allow-empty-package', action='append', default=[], metavar='PACKAGE',
                        help='explicit package allowed to have no tests (never counts as passing tests)')
    parser.add_argument('--json-output', type=Path, help='save the raw go test JSON stream')
    parser.add_argument('--timeout-minutes', type=int, default=10, help='Go package timeout (1-120 minutes)')
    parser.add_argument('packages', nargs='+')
    args = parser.parse_args(argv)
    if not 1 <= args.timeout_minutes <= 120:
        parser.error('--timeout-minutes must be between 1 and 120')
    if any(p.startswith('-') for p in args.packages):
        parser.error('packages cannot be Go command flags')
    required, allowed_skips = set(), set()
    for flag, cases, target in [('--require-test', args.require_test, required),
                                ('--allow-skip', args.allow_skip, allowed_skips)]:
        for case in cases:
            parts = case.split('::')
            if len(parts) != 2 or not all(parts) or '/' in parts[1] or any(c in case for c in '*?[]'):
                parser.error(flag + ' must name PACKAGE::TOP_LEVEL_TEST')
            target.add(tuple(parts))
    allowed_empty = set(args.allow_empty_package)
    if any(not p or '::' in p or any(c in p for c in '*?[]') for p in allowed_empty):
        parser.error('--allow-empty-package must name an exact package')
    if (allowed_skips or allowed_empty) and not args.strict:
        parser.error('skip/empty allowances require --strict')
    if required & allowed_skips:
        parser.error('a required test cannot also be allowed to skip')
    started_packages, started_tests = set(), set()
    package_results, test_results, output = {}, {}, {}
    errors = []
    raw = None
    process = None
    previous_term = signal.getsignal(signal.SIGTERM)

    def terminated(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, terminated)
    try:
        if args.json_output:
            raw = args.json_output.open('w', encoding='utf-8')
        process = subprocess.Popen(
            ['go', 'test', '-race', '-count=1', '-json', '-timeout', f'{args.timeout_minutes}m', *args.packages],
            stdout=subprocess.PIPE, text=True, encoding='utf-8', start_new_session=os.name != 'nt',
            creationflags=subprocess.CREATE_NEW_PROCESS_GROUP if os.name == 'nt' else 0)
        for line in process.stdout:
            if raw:
                raw.write(line)
            try:
                event = json.loads(line)
                if not isinstance(event, dict):
                    raise ValueError('expected object')
            except (ValueError, json.JSONDecodeError):
                errors.append('invalid go test JSON')
                continue
            action, package, test = event.get('Action'), event.get('Package'), event.get('Test')
            if not isinstance(package, str) or not package:
                # Compiler diagnostics use ImportPath; a failed build also has
                # a nonzero process status. They are not package/test success.
                if action not in ('build-output', 'build-fail'):
                    errors.append('event has no package')
                continue
            key = (package, test)
            if action == 'start':
                started_packages.add(package)
            elif action == 'run' and test:
                started_tests.add(key)
            elif action == 'output' and test:
                output.setdefault(key, []).append(event.get('Output', '').rstrip())
                output[key] = output[key][-20:]
            elif action in ('pass', 'fail', 'skip'):
                if test:
                    test_results[key] = action
                else:
                    package_results[package] = action
        code = process.wait()
        if code:
            errors.append(f'go test exited {code}')
        if not started_packages or not package_results:
            errors.append('no complete package results')
        if started_packages != set(package_results):
            errors.append('incomplete package results')
        if started_tests != set(test_results):
            errors.append('incomplete test results')
        for package, result in package_results.items():
            if result == 'fail' or (args.strict and result == 'skip' and package not in allowed_empty):
                errors.append(f'package {package}: {result}')
            if result == 'skip' and package in allowed_empty:
                print(f'ALLOWED EMPTY PACKAGE {package}')
        for (package, test), result in test_results.items():
            if result == 'skip':
                print(f'SKIP {package}::{test}')
                if args.strict and (package, test) not in allowed_skips:
                    errors.append(f'required integration run skipped {package}::{test}')
                elif (package, test) in allowed_skips:
                    print(f'ALLOWED SKIP {package}::{test}')
            elif result == 'fail':
                errors.append(f'FAIL {package}::{test}')
                for message in output.get((package, test), []):
                    print(message, file=sys.stderr)
        for case in sorted(required):
            if test_results.get(case) != 'pass':
                errors.append('required test did not pass: ' + '::'.join(case))
        passed = sum(value == 'pass' for value in test_results.values())
        skipped = sum(value == 'skip' for value in test_results.values())
        no_tests = sum(value == 'skip' for value in package_results.values())
        empty_only = bool(package_results) and not test_results and all(
            result == 'skip' and package in allowed_empty for package, result in package_results.items())
        if args.strict and not passed and not empty_only:
            errors.append('strict run executed no passing tests')
        for error in dict.fromkeys(errors):
            print(error, file=sys.stderr)
        print(f'Go results: {passed} test items passed, {skipped} tests skipped, '
              f'{no_tests} packages without tests; verification={"FAILED" if errors else "PASSED"}')
        return 1 if errors else 0
    except KeyboardInterrupt:
        return 130
    except OSError as exc:
        print(f'cannot run/record Go tests: {exc}', file=sys.stderr)
        return 1
    finally:
        if process is not None:
            if process.poll() is None:
                stop_process(process)
            if process.stdout:
                process.stdout.close()
        if raw:
            raw.close()
        signal.signal(signal.SIGTERM, previous_term)


if __name__ == '__main__':
    sys.exit(main())

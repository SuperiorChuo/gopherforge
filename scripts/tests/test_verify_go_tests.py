"""Go JSON result verification and subprocess failure propagation regressions."""
import json
import os
import runpy
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

SCRIPT = Path(__file__).resolve().parents[1] / 'verify-go-tests.py'
PACKAGE = 'example.test/pkg'


def event(action, test=None, package=PACKAGE, **fields):
    result = {'Action': action, 'Package': package, **fields}
    if test is not None:
        result['Test'] = test
    return result


def passing(test='TestWorks', package=PACKAGE):
    return [event('start', package=package), event('run', test, package),
            event('pass', test, package), event('pass', package=package)]


class GoResultsTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='go results ')
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.spec = self.root / 'spec.json'
        self.arguments = self.root / 'args.json'
        binary = self.root / 'go'
        binary.write_text(f'#!{sys.executable}\n' + '''import json,os,sys,time
from pathlib import Path
spec=json.loads(Path(os.environ['FAKE_GO_SPEC']).read_text())
Path(os.environ['FAKE_GO_ARGS']).write_text(json.dumps(sys.argv[1:]))
for item in spec['events']:
 print(item if isinstance(item,str) else json.dumps(item),flush=True)
if spec.get('hold'):
 Path(os.environ['FAKE_GO_PID']).write_text(str(os.getpid()))
 while True: time.sleep(1)
sys.exit(spec.get('exit',0))
''')
        binary.chmod(0o755)
        self.env = os.environ | {'PATH': str(self.root) + os.pathsep + os.environ['PATH'],
                                 'FAKE_GO_SPEC': str(self.spec), 'FAKE_GO_ARGS': str(self.arguments),
                                 'FAKE_GO_PID': str(self.root / 'go.pid')}

    def run_check(self, events, *flags, code=0, packages=None):
        self.spec.write_text(json.dumps({'events': events, 'exit': code}))
        return subprocess.run([sys.executable, '-I', str(SCRIPT), *flags, '--', *(packages or ['./...'])],
                              cwd=self.root, env=self.env, text=True, capture_output=True, timeout=15)

    def assert_failed(self, result, message):
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn(message, result.stderr)
        self.assertNotIn('verification=PASSED', result.stdout)

    def test_success_and_exact_go_arguments(self):
        result = self.run_check(passing(), '--strict', '--require-test', PACKAGE + '::TestWorks')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('1 test items passed, 0 tests skipped', result.stdout)
        self.assertEqual(json.loads(self.arguments.read_text()),
                         ['test', '-race', '-count=1', '-json', '-timeout', '10m', './...'])

    def test_long_timeout_preserves_strict_and_required_results(self):
        result = self.run_check(passing(), '--timeout-minutes', '60', '--strict',
                                '--require-test', PACKAGE + '::TestWorks')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(self.arguments.read_text()),
                         ['test', '-race', '-count=1', '-json', '-timeout', '60m', './...'])
        self.assert_failed(self.run_check(passing('TestOther'), '--timeout-minutes', '60',
                                         '--strict', '--require-test', PACKAGE + '::TestWorks'),
                           'required test did not pass')

    def test_invalid_timeout_does_not_start_go(self):
        for value in ['0', '-1', '121', '1.5', '60m', '1; touch injected']:
            with self.subTest(value=value):
                self.assert_failed(self.run_check(passing(), '--timeout-minutes', value), 'timeout-minutes')
                self.assertFalse(self.arguments.exists())

    def test_exact_allowed_skip_remains_visible_and_does_not_allow_other_skips(self):
        events = passing()[:-1] + [event('run', 'TestOptional'), event('skip', 'TestOptional'), event('pass')]
        flags = ['--strict', '--allow-skip', PACKAGE + '::TestOptional']
        result = self.run_check(events, *flags)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('ALLOWED SKIP ' + PACKAGE + '::TestOptional', result.stdout)
        self.assertIn('1 test items passed, 1 tests skipped', result.stdout)
        for test, package in [('TestOther', PACKAGE), ('TestOptional/child', PACKAGE),
                              ('TestOptional', 'other/pkg')]:
            bad = passing()[:-1] + [event('run', test, package), event('skip', test, package), event('pass')]
            self.assert_failed(self.run_check(bad, *flags), 'skipped')

    def test_exact_empty_package_is_not_a_passing_test(self):
        events = [event('start'), event('skip')]
        result = self.run_check(events, '--strict', '--allow-empty-package', PACKAGE)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('0 test items passed, 0 tests skipped, 1 packages without tests', result.stdout)
        self.assertIn('ALLOWED EMPTY PACKAGE ' + PACKAGE, result.stdout)
        self.assert_failed(self.run_check(events, '--strict', '--allow-empty-package', 'other/pkg'), 'skip')
        skipped = [event('start'), event('run', 'TestWorks'), event('skip', 'TestWorks'), event('pass')]
        self.assert_failed(self.run_check(skipped, '--strict', '--allow-empty-package', PACKAGE), 'skipped')

    def test_skip_allowance_does_not_satisfy_an_all_skipped_run(self):
        events = [event('start'), event('run', 'TestOptional'), event('skip', 'TestOptional'), event('pass')]
        self.assert_failed(self.run_check(events, '--strict', '--allow-skip', PACKAGE + '::TestOptional'),
                           'no passing tests')

    def test_invalid_or_contradictory_allowances_fail_before_go(self):
        for flags in [('--allow-skip', PACKAGE + '::TestWorks'),
                      ('--strict', '--allow-skip', PACKAGE + '::*'),
                      ('--strict', '--allow-empty-package', 'example.*'),
                      ('--strict', '--allow-skip', PACKAGE + '::TestWorks',
                       '--require-test', PACKAGE + '::TestWorks')]:
            with self.subTest(flags=flags):
                result = self.run_check(passing(), *flags)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.arguments.exists())

    def test_empty_allowance_cannot_hide_missing_required_test_or_broken_stream(self):
        flags = ['--strict', '--allow-empty-package', PACKAGE]
        self.assert_failed(self.run_check([event('start'), event('skip')], *flags,
                                         '--require-test', PACKAGE + '::TestWorks'), 'required test did not pass')
        self.assert_failed(self.run_check([event('start')], *flags), 'incomplete package results')
        self.assert_failed(self.run_check([event('start'), event('skip')], *flags, code=7), 'exited 7')

    def test_windows_interrupt_uses_process_tree_termination(self):
        stop = runpy.run_path(str(SCRIPT))['stop_process']
        process = Mock(pid=12345)
        with patch('subprocess.run') as command, patch('os.killpg') as killpg:
            stop(process, windows=True)
        self.assertEqual(command.call_args.args[0], ['taskkill', '/PID', '12345', '/T', '/F'])
        process.wait.assert_called_once_with(timeout=10)
        killpg.assert_not_called()

    def test_windows_interrupt_escalates_if_process_does_not_exit(self):
        stop = runpy.run_path(str(SCRIPT))['stop_process']
        process = Mock(pid=12345)
        process.wait.side_effect = [subprocess.TimeoutExpired('go', 10), 1]
        with patch('subprocess.run'):
            stop(process, windows=True)
        process.kill.assert_called_once_with()
        self.assertEqual(process.wait.call_count, 2)

    def test_default_reports_skips_without_counting_as_pass(self):
        events = passing()[:-1] + [event('run', 'TestExternal'), event('skip', 'TestExternal'), event('pass')]
        result = self.run_check(events)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('SKIP ' + PACKAGE + '::TestExternal', result.stdout)
        self.assertIn('1 test items passed, 1 tests skipped', result.stdout)

    def test_strict_rejects_skipped_test(self):
        events = [event('start'), event('run', 'TestExternal'), event('skip', 'TestExternal'), event('pass')]
        self.assert_failed(self.run_check(events, '--strict'), 'skipped')

    def test_strict_rejects_empty_package(self):
        self.assert_failed(self.run_check([event('start'), event('skip')], '--strict'), 'skip')

    def test_default_accepts_package_without_tests_but_reports_it(self):
        result = self.run_check([event('start'), event('skip')])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('1 packages without tests', result.stdout)

    def test_exit_code_is_not_hidden_by_passing_events(self):
        self.assert_failed(self.run_check(passing(), code=7), 'go test exited 7')

    def test_test_failure_cannot_be_hidden_by_zero_exit(self):
        events = [event('start'), event('run', 'TestBroken'),
                  event('output', 'TestBroken', Output='specific failure'),
                  event('fail', 'TestBroken'), event('pass')]
        self.assert_failed(self.run_check(events), 'FAIL ' + PACKAGE + '::TestBroken')

    def test_package_failure_cannot_be_hidden_by_zero_exit(self):
        self.assert_failed(self.run_check(passing()[:-1] + [event('fail')]), 'package ' + PACKAGE + ': fail')

    def test_malformed_json_is_rejected(self):
        self.assert_failed(self.run_check(['not json', *passing()]), 'invalid go test JSON')

    def test_non_object_json_is_rejected(self):
        self.assert_failed(self.run_check([[], *passing()]), 'invalid go test JSON')

    def test_empty_stream_is_rejected(self):
        self.assert_failed(self.run_check([]), 'no complete package results')

    def test_incomplete_package_is_rejected(self):
        self.assert_failed(self.run_check(passing()[:-1]), 'incomplete package results')

    def test_incomplete_test_is_rejected(self):
        self.assert_failed(self.run_check([event('start'), event('run', 'TestHung'), event('pass')]), 'incomplete test results')

    def test_required_test_missing_or_skipped_is_rejected(self):
        for events in [passing('TestOther'), [event('start'), event('run', 'TestWorks'), event('skip', 'TestWorks'), event('pass')]]:
            with self.subTest(events=events):
                self.assert_failed(self.run_check(events, '--require-test', PACKAGE + '::TestWorks'), 'required test did not pass')

    def test_same_name_in_other_package_does_not_satisfy_requirement(self):
        self.assert_failed(self.run_check(passing(package='example.test/other'), '--require-test', PACKAGE + '::TestWorks'), 'required test did not pass')

    def test_raw_json_output_is_preserved_even_on_failure(self):
        path = self.root / 'evidence.jsonl'
        result = self.run_check(passing(), '--json-output', str(path), code=5)
        self.assert_failed(result, 'go test exited 5')
        self.assertEqual([json.loads(line) for line in path.read_text().splitlines()], passing())

    def test_unwritable_output_does_not_start_go(self):
        result = self.run_check(passing(), '--json-output', str(self.root / 'missing/log'))
        self.assert_failed(result, 'cannot run/record')
        self.assertFalse(self.arguments.exists())

    def test_package_argument_is_not_interpreted_by_shell(self):
        package = './pkg; touch injected'
        result = self.run_check(passing(), packages=[package])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(self.arguments.read_text())[-1], package)
        self.assertFalse((self.root / 'injected').exists())

    def test_go_flags_cannot_be_injected_as_packages(self):
        self.assert_failed(self.run_check(passing(), packages=['-run', 'Nothing']), 'cannot be Go command flags')
        self.assertFalse(self.arguments.exists())

    def test_sigterm_stops_its_go_child(self):
        self.spec.write_text(json.dumps({'events': [event('start')], 'hold': True}))
        process = subprocess.Popen([sys.executable, '-I', str(SCRIPT), './...'], cwd=self.root, env=self.env,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        pid_file = self.root / 'go.pid'
        try:
            deadline = time.monotonic() + 5
            while not pid_file.exists() and time.monotonic() < deadline:
                time.sleep(0.02)
            self.assertTrue(pid_file.exists(), 'fake Go never started')
            child_pid = int(pid_file.read_text())
            process.send_signal(signal.SIGTERM)
            process.communicate(timeout=5)
            self.assertEqual(process.returncode, 143)
            with self.assertRaises(ProcessLookupError):
                os.kill(child_pid, 0)
        finally:
            if process.poll() is None:
                process.kill()
                process.communicate()


if __name__ == '__main__':
    unittest.main()

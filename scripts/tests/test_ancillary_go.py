"""Real Git discovery and command-boundary regressions for ancillary Go CI."""
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / 'scripts/verify-ancillary-go.py'
MODULES = {
    'microservices/services': 'github.com/go-admin-kit/services',
    'clients/hermes-manager': 'github.com/go-admin-kit/clients/hermes-manager',
    'freeswitch-cc/control-api': 'github.com/SuperiorChuo/go-freeswitch-cc/control-api',
    'microservices/tools/dbdoc': 'github.com/go-admin-kit/tools/dbdoc',
}


class AncillaryGoTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='ancillary go ')
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name) / 'repo'
        self.root.mkdir()
        self.git('init', '-q')
        for path, module in MODULES.items():
            self.add_module(path, module)
        self.bin = Path(self.tmp.name) / 'bin'
        self.bin.mkdir()
        self.calls = Path(self.tmp.name) / 'calls.jsonl'
        binary = self.bin / 'go'
        binary.write_text(f'#!{sys.executable}\n' + '''import json,os,sys,time
from pathlib import Path
args=sys.argv[1:]
with open(os.environ['FAKE_CALLS'],'a') as f:
 f.write(json.dumps({'args':args,'cwd':str(Path.cwd()),'gowork':os.getenv('GOWORK')})+'\\n')
if args[0]==os.getenv('HOLD_STAGE'):
 message='holding '+args[0]
 print(json.dumps({'Action':'output','Package':'example.test/held','Output':message}) if args[0]=='test' else message,flush=True)
 Path(os.environ['HOLD_PID']).write_text(str(os.getpid()))
 time.sleep(120)
if args[0]==os.getenv('FAIL_STAGE'):sys.exit(7)
if args[0]!='test':sys.exit(0)
module=Path('go.mod').read_text().split()[1]
package=module+('/internal/adapter' if 'hermes-manager' in module else '/internal/api' if 'control-api' in module else '')
def emit(action,test=None):
 event={'Action':action,'Package':package}
 if test:event['Test']=test
 print(json.dumps(event))
emit('start')
if module.endswith('/dbdoc'):
 emit('skip');sys.exit(0)
emit('run','TestWorks')
emit('skip' if os.getenv('FAKE_MODE')=='skip' else 'pass','TestWorks')
if 'hermes-manager' in module:
 for name in ['TestLifecycleUpgradeAndRollback','TestLifecycleExplicitRetry',
              'TestLifecycleRollbackStartFailureKeepsTargetQuarantined','TestLifecycleInterruptedRecovery']:
  if name==os.getenv('MISSING_LIFECYCLE'):continue
  emit('run',name)
  emit('skip' if name==os.getenv('SKIP_LIFECYCLE') else 'pass',name)
if os.getenv('FAKE_MODE')=='allowed-skip':
 emit('run','TestE2EInstallRealArtifact');emit('skip','TestE2EInstallRealArtifact')
emit('pass')
''')
        binary.chmod(0o755)
        self.env = os.environ | {'PATH': str(self.bin) + os.pathsep + os.environ['PATH'],
                                 'FAKE_CALLS': str(self.calls), 'GAK_HERMES_E2E': '0',
                                 'GOWORK': '/must/not/use/parent/go.work'}
        self.output = Path(self.tmp.name) / 'results with spaces'

    def git(self, *args):
        return subprocess.run(['git', '-C', str(self.root), *args], check=True,
                              capture_output=True, text=True)

    def add_module(self, path, module='example.test/new', tracked=True):
        file = self.root / path / 'go.mod'
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text('module ' + module + '\ngo 1.27.4\n')
        if tracked:
            self.git('add', '--', str(file))

    def run_check(self, *args, **changes):
        return subprocess.run([sys.executable, '-B', str(SCRIPT), '--root', str(self.root),
                               '--output-dir', str(self.output), *args],
                              env=self.env | changes, text=True, capture_output=True, timeout=15)

    def test_matrix_covers_every_ancillary_module_and_hermes_platform(self):
        result = self.run_check('--matrix')
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = json.loads(result.stdout)['include']
        self.assertEqual(len(rows), 5)
        self.assertEqual({r['module'] for r in rows}, set(MODULES) - {'microservices/services'})
        self.assertEqual({r['os'] for r in rows if r['module']=='clients/hermes-manager'},
                         {'ubuntu-24.04', 'macos-15', 'windows-2022'})
        self.assertFalse(self.calls.exists())

    def test_unassigned_missing_and_untracked_modules(self):
        self.add_module('scratch', tracked=False)
        self.assertEqual(self.run_check('--matrix').returncode, 0)
        self.add_module('new-module')
        result = self.run_check('--matrix')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, '')
        self.assertIn("unassigned=['new-module']", result.stderr)
        self.git('rm', '--cached', 'new-module/go.mod', 'microservices/tools/dbdoc/go.mod')
        result = self.run_check('--matrix')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("missing=['microservices/tools/dbdoc']", result.stderr)
        self.assertFalse(self.calls.exists())

    def test_all_modules_use_build_vet_race_and_leave_evidence(self):
        result = self.run_check()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        calls = [json.loads(line) for line in self.calls.read_text().splitlines()]
        self.assertEqual([c['args'][0] for c in calls], ['build', 'vet', 'test'] * 3)
        self.assertTrue(all(c['gowork']=='off' for c in calls))
        for call in calls:
            if call['args'][0]=='test':
                self.assertEqual(call['args'][1:], ['-race', '-count=1', '-json', '-timeout', '10m', './...'])
        summaries = list(self.output.glob('go-validation-*/summary.json'))
        self.assertEqual(len(summaries), 1)
        runs = json.loads(summaries[0].read_text())
        self.assertEqual(len(runs), 3)
        self.assertTrue(all(r['verification']=='PASSED' for r in runs))
        self.assertEqual(len(list(self.output.rglob('tests.jsonl'))), 3)
        self.assertIn('0 test items passed, 0 tests skipped, 1 packages without tests', result.stdout)

    def test_build_and_vet_failure_stop_tests_and_preserve_failed_stage(self):
        for stage, count in [('build', 1), ('vet', 2)]:
            with self.subTest(stage=stage):
                self.calls.unlink(missing_ok=True)
                result = self.run_check('--module', 'clients/hermes-manager', FAIL_STAGE=stage)
                self.assertEqual(result.returncode, 7, result.stderr)
                self.assertNotIn('verification=PASSED', result.stdout)
                self.assertEqual(len(self.calls.read_text().splitlines()), count)
                summaries = sorted(self.output.glob('go-validation-*/summary.json'), key=lambda p:p.stat().st_mtime_ns)
                run = json.loads(summaries[-1].read_text())[0]
                self.assertEqual(run['verification'], 'FAILED')
                self.assertEqual(run['steps'][-1]['stage'], stage)
                self.assertEqual(run['steps'][-1]['exit'], 7)

    def test_unexpected_skip_is_rejected_but_exact_opt_in_skip_is_reported(self):
        result = self.run_check('--module', 'clients/hermes-manager', FAKE_MODE='skip')
        self.assertEqual(result.returncode, 1)
        self.assertNotIn('verification=PASSED', result.stdout)
        result = self.run_check('--module', 'clients/hermes-manager', FAKE_MODE='allowed-skip')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('ALLOWED SKIP', result.stdout)
        result = self.run_check('--module', 'freeswitch-cc/control-api', FAKE_MODE='allowed-skip')
        self.assertEqual(result.returncode, 1)

    def test_required_lifecycle_cases_cannot_be_missing_or_skipped(self):
        for name in ['TestLifecycleUpgradeAndRollback', 'TestLifecycleExplicitRetry',
                     'TestLifecycleRollbackStartFailureKeepsTargetQuarantined',
                     'TestLifecycleInterruptedRecovery']:
            for variable in ['MISSING_LIFECYCLE', 'SKIP_LIFECYCLE']:
                with self.subTest(test=name, mutation=variable):
                    result = self.run_check('--module', 'clients/hermes-manager', **{variable:name})
                    self.assertEqual(result.returncode, 1, result.stderr + result.stdout)
                    self.assertIn('required test did not pass', result.stdout)
                    self.assertNotIn('verification=PASSED', result.stdout)

    def test_real_install_opt_in_is_rejected_before_go(self):
        result = self.run_check(GAK_HERMES_E2E='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('use hermes-e2e explicitly', result.stderr)
        self.assertFalse(self.calls.exists())

    def test_same_output_parent_preserves_earlier_runs(self):
        for _ in range(2):
            result = self.run_check('--module', 'microservices/tools/dbdoc')
            self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(list(self.output.glob('go-validation-*/summary.json'))), 2)

    @unittest.skipIf(os.name == 'nt', 'POSIX signal integration; Windows cleanup mocked separately')
    def test_sigterm_stops_active_build_vet_and_test_processes(self):
        for stage in ['build', 'vet', 'test']:
            with self.subTest(stage=stage):
                pid_file = self.root / 'held-go.pid'
                pid_file.unlink(missing_ok=True)
                process = subprocess.Popen(
                    [sys.executable, '-B', str(SCRIPT), '--root', str(self.root),
                     '--module', 'clients/hermes-manager', '--output-dir', str(self.output)],
                    env=self.env | {'HOLD_STAGE': stage, 'HOLD_PID': str(pid_file)},
                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
                child = None
                try:
                    deadline = time.monotonic() + 10
                    while not pid_file.exists() and time.monotonic() < deadline:
                        time.sleep(0.02)
                    self.assertTrue(pid_file.exists(), 'held Go stage did not start')
                    child = int(pid_file.read_text())
                    process.send_signal(signal.SIGTERM)
                    stdout, stderr = process.communicate(timeout=15)
                    self.assertEqual(process.returncode, 143, stderr)
                    with self.assertRaises(ProcessLookupError):
                        os.kill(child, 0)
                    self.assertNotIn('verification=PASSED', stdout)
                    pattern = 'tests.jsonl' if stage == 'test' else stage + '.log'
                    logs = list(self.output.rglob(pattern))
                    self.assertTrue(logs, 'interrupted stage must retain its evidence file')
                    if stage != 'test':
                        self.assertTrue(any('holding ' + stage in log.read_text() for log in logs))
                finally:
                    if child is not None:
                        try:
                            os.kill(child, signal.SIGKILL)
                        except ProcessLookupError:
                            pass
                    try:
                        os.killpg(process.pid, signal.SIGTERM)
                    except ProcessLookupError:
                        pass
                    if process.poll() is None:
                        process.kill()
                        process.communicate()

    def test_product_entrypoint_uses_shared_runner_and_propagates_failure(self):
        scripts = self.root / 'scripts'
        scripts.mkdir()
        for name in ['verify-product.sh', 'verify-ancillary-go.py', 'scan-go-modules.py', 'verify-go-tests.py']:
            shutil.copyfile(ROOT / 'scripts' / name, scripts / name)
        for target in ['ancillary-go', 'hermes-lifecycle']:
            result = subprocess.run(['bash', str(scripts/'verify-product.sh'), target],
                                    env=self.env | {'FAIL_STAGE':'vet'}, text=True, capture_output=True, timeout=15)
            self.assertEqual(result.returncode, 7, result.stderr)
            self.assertNotIn('执行完成', result.stdout)


class WorkflowWiringTests(unittest.TestCase):
    def job(self, text, name):
        match = re.search(r'^  ' + re.escape(name) + r':\n(.*?)(?=^  [A-Za-z0-9_-]+:|\Z)', text, re.M | re.S)
        self.assertIsNotNone(match, 'missing workflow job: ' + name)
        return match.group(1)

    def test_ci_consumes_discovery_matrix_and_preserves_failed_results(self):
        text = (ROOT/'.github/workflows/ci.yml').read_text()
        discovery = self.job(text, 'ancillary-discover')
        self.assertIn('scripts/verify-ancillary-go.py --matrix', discovery)
        self.assertIn('matrix: ${{ steps.modules.outputs.matrix }}', discovery)
        runner = self.job(text, 'ancillary-go')
        for required in ['needs: ancillary-discover', 'runs-on: ${{ matrix.os }}',
                         'matrix: ${{ fromJson(needs.ancillary-discover.outputs.matrix) }}',
                         'scripts/verify-ancillary-go.py --module "$GO_MODULE"',
                         "GAK_HERMES_E2E: '0'", 'cache-dependency-path: ${{ matrix.module }}/go.*',
                         'if: always()', 'actions/upload-artifact@v4']:
            self.assertIn(required, runner)
        self.assertNotIn('continue-on-error:', discovery + runner)
        self.assertNotRegex(runner, re.compile(r'^    if:', re.M), 'ordinary coverage must not be conditional')

    def test_real_installation_is_explicit_strict_and_has_failure_cleanup(self):
        text = (ROOT/'.github/workflows/hermes-e2e.yml').read_text()
        self.assertIn('  workflow_dispatch:', text)
        self.assertNotRegex(text, re.compile(r'^  (push|pull_request|schedule):', re.M))
        runner = self.job(text, 'hermes-e2e')
        self.assertIn('runs-on: macos-15', runner)
        self.assertIn('bash scripts/verify-product.sh hermes-e2e', runner)
        self.assertIn('shell: bash', runner)
        self.assertIn("GAK_HERMES_E2E: '1'", runner)
        self.assertIn('GO_TEST_JSON_OUTPUT:', runner)
        self.assertIn('actions/upload-artifact@v4', runner)
        self.assertEqual(runner.count('if: always()'), 2)
        self.assertIn('rm -rf -- "${RUNNER_TEMP:?}/hermes-e2e-installations"', runner)
        self.assertNotIn('continue-on-error:', runner)


if __name__ == '__main__':
    unittest.main()

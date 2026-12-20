import importlib.util
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from unittest.mock import patch


def module(name):
    path = Path(__file__).resolve().parents[1] / 'ops' / (name+'.py')
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


roles = module('provision-db-roles')
pull = module('pg-pull')


class RolesTest(unittest.TestCase):
    def test_redirected_grants_only_use_disposable_psql(self):
        with tempfile.TemporaryDirectory() as directory:
            env = Path(directory)/'.env'
            env.write_text('GAK_RUNTIME_ROLES=1\nGAK_DB_HOST=writer.example\n')
            with patch.object(roles.subprocess, 'run') as run:
                run.return_value = subprocess.CompletedProcess([], 0, '', '')
                roles.provision(env, 'go-admin-kit-postgres', '', via_compose=True)
                cmd = run.call_args.args[0]
                self.assertEqual(cmd[:4], ['docker', 'compose', '--env-file', str(env.resolve())])
                self.assertIn(str(env.resolve().parent/'docker-compose.role-client.yml'), cmd)
                self.assertEqual(cmd[-5:], ['run', '--rm', '-T', '--no-deps', 'role-client'])
                self.assertNotIn('go-admin-kit-postgres', cmd)
                self.assertNotRegex(' '.join(cmd), '[a-f0-9]{64}')
                self.assertIn('COMMIT;', run.call_args.kwargs['input'])

    def test_pending_retries_do_not_replace_working_env_or_regenerate_passwords(self):
        with tempfile.TemporaryDirectory() as directory:
            env = Path(directory)/'.env'
            env.write_text('GAK_RUNTIME_ROLES=1\n')
            pending = Path(str(env)+'.roles.pending')
            with patch.object(roles.subprocess, 'run') as run:
                run.return_value = subprocess.CompletedProcess([], 1, '', 'ERROR: test')
                with self.assertRaisesRegex(RuntimeError, 'grant transaction failed'):
                    roles.provision(env, 'pg', '')
                self.assertEqual(env.read_text(), 'GAK_RUNTIME_ROLES=1\n')
                staged = pending.read_text()
                self.assertEqual(pending.stat().st_mode & 0o777, 0o600)
                self.assertEqual(len(re.findall('DB_PASSWORD=[a-f0-9]{64}', staged)), 7)
                for strict_dom in ('BPM', 'TICKET', 'NOTIFY', 'CC', 'IM', 'AI'):
                    self.assertIn(f'{strict_dom}_DB_SCOPE=strict', staged)
                self.assertIn('CORE_DB_SCOPE=mixed', staged)
                self.assertNotIn('DB_PASSWORD', str(run.call_args.args))
                run.return_value = subprocess.CompletedProcess([], 0, '', '')
                roles.provision(env, 'pg', '')
                roles.provision(env, 'pg', '')
                self.assertFalse(pending.exists())
                self.assertEqual(staged, env.read_text())

    def test_puller_rejects_unknown_paths_and_missing_main(self):
        digest = 'e'*64
        good = 'main-20260101-1234.sql.gz'
        self.assertEqual(pull.parse_list(digest+'  '+good), {good:digest})
        for name in ('../'+good, good+'.tmp',good+';echo',good.replace('main','fscc')):
            with self.assertRaises(ValueError):
                pull.parse_list(digest+'  '+name)

    def test_decryption_failure_stops_publish(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            name = 'main-20260101-1234.sql.gz'
            with patch.object(pull,'verify',side_effect=ValueError('bad digest')):
                with self.assertRaisesRegex(ValueError,'bad digest'):
                    pull.receive(['/usr/bin/true'],'/usr/bin/true','key','public',root,name,'f'*64)
            self.assertFalse(list(root.iterdir()))


if __name__=='__main__':
    unittest.main()

#!/usr/bin/env python3
"""Create/reconcile runtime privileges after migration. Passwords never enter argv or stdout."""
import argparse
import fcntl
import hashlib
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile

DOMAINS = ('core', 'ai', 'im', 'cc', 'bpm', 'ticket', 'notify')
STRICT_DOMAINS = ('core', 'ticket', 'bpm', 'notify', 'cc', 'im', 'ai')


def provision(env_path, container, database, via_compose=False):
    if env_path.is_symlink() or not env_path.is_file():
        raise RuntimeError('expected a private regular environment file')
    lock = env_path.with_name(env_path.name + '.roles.lock')
    pending = env_path.with_name(env_path.name + '.roles.pending')
    if lock.is_symlink() or pending.is_symlink():
        raise RuntimeError('unexpected symlink in runtime state')
    with lock.open('a') as handle:
        fcntl.flock(handle, fcntl.LOCK_EX)
        live = env_path.read_text()
        old = pending.read_text() if pending.exists() else live
        if not old.startswith(live.rstrip('\n')+'\n') and pending.exists():
            raise RuntimeError('environment changed during recovery, review pending role settings')
        new = []
        modes = re.findall(r'(?m)^GAK_SCHEMA_MODE=([^\n]+)$', old)
        if not modes:
            new.append('GAK_SCHEMA_MODE=verify')
        elif modes != ['verify']:
            raise ValueError('set GAK_SCHEMA_MODE=verify before enabling runtime roles')
        sql = ["BEGIN;", "SET LOCAL lock_timeout='5s';", "SET LOCAL statement_timeout='90s';",
               "SELECT pg_advisory_xact_lock(47414,96);"]
        for domain in DOMAINS:
            role = 'gak_rt_' + domain
            prefix = domain.upper() + '_DB_'
            values = {}
            for field, default in [('USER',role),('PASSWORD',secrets.token_hex(32)),
                                    ('SCOPE','strict' if domain in STRICT_DOMAINS else 'mixed')]:
                key = prefix + field
                matches = re.findall(r'(?m)^\s*(?:export\s+)?'+key+r'=([^\n]*)$', old)
                if len(matches)>1:
                    raise ValueError('duplicate ' + key)
                if not matches:
                    new.append(key+'='+default)
                values[field] = matches[0] if matches else default
            if (values['USER']!=role or values['SCOPE'] not in ('strict','mixed') or
                    not re.fullmatch('[a-f0-9]{64}',values['PASSWORD'])):
                raise ValueError('unexpected runtime configuration for ' + domain)
            # Link the role to this environment. Never adopt or reset a pre-existing login.
            marker = 'gak-managed-v1-' + hashlib.sha256(values['PASSWORD'].encode()).hexdigest()
            sql.append(f"""DO $login$
            BEGIN
              IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='{role}') THEN
                CREATE ROLE {role} LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '{values['PASSWORD']}';
                COMMENT ON ROLE {role} IS '{marker}';
              ELSIF NOT EXISTS (SELECT FROM pg_roles r WHERE r.rolname='{role}' AND r.rolcanlogin
                AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
                AND shobj_description(r.oid,'pg_authid')='{marker}'
                AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE m.member=r.oid)) THEN
                RAISE EXCEPTION 'unmanaged or privileged role {role}';
              END IF;
            END $login$;""")
        sql.append(Path(__file__).with_name('runtime-roles.sql').read_text())
        sql.append(Path(__file__).with_name('runtime-monitor.sql').read_text())
        sql.append('COMMIT;')
        if new:
            with tempfile.NamedTemporaryFile(mode='w',dir=env_path.parent,delete=False) as tmp:
                tmp.write(old.rstrip('\n')+'\n'+'\n'.join(new)+'\n')
                tmp.flush()
                os.fsync(tmp.fileno())
            os.replace(tmp.name,pending)
        env_path.chmod(0o600)
        cmd = ['docker','exec','-i',container,'sh','-c',
               'exec psql -XqAt -U "${POSTGRES_USER:-postgres}" -d "${1:-$POSTGRES_DB}" -v ON_ERROR_STOP=1','sh',database]
        if via_compose:
            if database or container != 'go-admin-kit-postgres':
                raise ValueError("compose writer cannot be combined with a local database override")
            cmd = ['docker', 'compose', '--env-file', str(env_path.resolve()),
                   '-p', 'go-admin-kit-role-client', '-f', str(env_path.resolve().parent / 'docker-compose.role-client.yml'),
                   'run', '--rm', '-T', '--no-deps', 'role-client']
        result = subprocess.run(cmd,input='\n'.join(sql),capture_output=True,text=True)
        if result.returncode:
            # PostgreSQL may quote SQL with credentials in CONTEXT or DETAIL.
            errors = [x for x in result.stderr.splitlines() if x.startswith(('ERROR:', 'FATAL:', 'psql:'))]
            msg = re.sub(r'[a-f0-9]{64}', '[redacted]', ' '.join(errors))
            raise RuntimeError('grant transaction failed: '+msg[:250])
        if pending.exists():
            if env_path.read_text()!=live:
                raise RuntimeError('concurrent environment change, role settings still pending')
            os.replace(pending,env_path)
        print('Reconciled seven runtime roles and tenant policies.')


if __name__=='__main__':
    os.umask(0o077)
    parser=argparse.ArgumentParser()
    parser.add_argument('--container',default='go-admin-kit-postgres')
    parser.add_argument('--env-file',type=Path,default=Path('.env'))
    parser.add_argument('--database',default='')
    parser.add_argument('--via-compose',action='store_true')
    options=parser.parse_args()
    provision(options.env_file,options.container,options.database,options.via_compose)

#!/usr/bin/env python3
"""Verify every local task in the single-host Swarm before recording any release."""
import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def run(*args):
    return subprocess.check_output(args, text=True, timeout=30).strip()


def check_release(build, stack, core_stack, prefix, tag, ports, services):
    if not re.fullmatch('[0-9a-f]{64}', build.get('source_sha256', '')):
        raise ValueError('缺少源码内容摘要，请先运行 dev-sync')
    if 'frontend' in services:
        for port in ports:
            live = run('curl', '-fsS', '--max-time', '8', f'http://127.0.0.1:{port}/version.json')
            if json.loads(live) != build:
                raise ValueError(f'端口 {port} 的前端指纹与本次构建不一致')

    ready = []
    for service in services:
        combined = service == 'allinone-core'
        name = f'{core_stack if combined else stack}_{service}'
        ref = f"{prefix}-{'allinone' if combined else service}:{tag}"
        digest = run('docker', 'image', 'inspect', '--format', '{{.Id}}', ref)
        if not re.fullmatch('sha256:[0-9a-f]{64}', digest):
            raise ValueError(f'{ref} 无有效镜像摘要')
        expected = int(run('docker', 'service', 'inspect', '--format', '{{.Spec.Mode.Replicated.Replicas}}', name))
        ids = run('docker', 'ps', '--no-trunc', '-q', '--filter', 'label=com.docker.swarm.service.name=' + name).split()
        if not expected or len(ids) != expected:
            raise ValueError(f'{name} 本机运行副本 {len(ids)}，期望 {expected}')
        images = run('docker', 'inspect', '--format', '{{.Image}}', *ids).splitlines()
        if images != [digest] * expected:
            raise ValueError(f'{name} 有副本镜像与本次构建不一致')
        if service == 'frontend':
            for cid in ids:
                version = run('docker', 'exec', cid, 'cat', '/usr/share/nginx/html/version.json')
                if json.loads(version) != build:
                    raise ValueError(f'{name} {cid[:12]} 的前端指纹不一致')
        print(f'[swarm] {name} {expected}/{expected} {digest}')
        ready.append(dict(service=service, build=build, image_id=digest, replicas=expected))
    return ready


def main():
    metadata, log, stack, core, prefix, tag, gateway, static, *services = sys.argv[1:]
    build = json.loads(Path(metadata).read_bytes())
    rows = check_release(build, stack, core, prefix, tag, (gateway, static), services)
    stamp = datetime.datetime.now().astimezone().strftime('%Y-%m-%dT%H:%M:%S%z')
    with open(log, 'a', encoding='utf-8') as fp:
        fp.write(''.join(json.dumps(dict(ts=stamp, **row), separators=(',', ':')) + '\n' for row in rows))
        fp.flush()
        os.fsync(fp.fileno())


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.SubprocessError) as err:
        sys.exit(f'[swarm] 部署校验失败：{err}')

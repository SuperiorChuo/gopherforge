#!/usr/bin/env python3
"""Read-only Linux cgroup v2 sample for the Swarm host. No container exec or env dumps."""
import argparse
from collections import Counter
import json
import math
from pathlib import Path
import subprocess
import time
import urllib.parse
import urllib.request


def run(*args):
    return subprocess.check_output(args, text=True).splitlines()


def snapshot():
    usage = {}
    for path in Path('/sys/fs/cgroup/system.slice').glob('*/cpu.stat'):
        try:
            usage[path.parent.name] = int(dict(line.split() for line in path.read_text().splitlines())['usage_usec'])
        except (FileNotFoundError, ProcessLookupError, KeyError):
            continue  # A task can finish between directory enumeration and read.
    return usage


def query(expr):
    url = 'http://127.0.0.1:9090/api/v1/query?' + urllib.parse.urlencode({'query': expr})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(url, timeout=10) as response:
        return json.load(response)['data']['result']


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--seconds', type=int, default=120, choices=range(10, 3601), metavar='10..3600')
    args = parser.parse_args()
    containers = dict(line.split() for line in run('docker', 'ps', '--no-trunc', '--format', '{{.ID}} {{.Names}}'))
    names = {'docker-' + key + '.scope': name for key, name in containers.items()}
    print(time.strftime('%FT%T%z'), 'sample seconds', args.seconds, flush=True)
    start = time.monotonic()
    last = snapshot()
    usage = Counter()
    while time.monotonic() - start < args.seconds:
        time.sleep(min(2, max(0, args.seconds - (time.monotonic() - start))))
        current = snapshot()
        for unit, value in current.items():
            usage[names.get(unit, unit)] += max(0, value - last.get(unit, 0))
        last = current
    elapsed = time.monotonic() - start
    print('CPU% (100 = 1 core), system.slice, top 15 plus project containers')
    for n, (unit, value) in enumerate(usage.most_common()):
        if n < 15 or unit.startswith(('go-admin-kit-', 'gak_', 'gak-core_', 'fscc-')):
            print('%7.2f' % (value / elapsed / 10000), unit)
    print('Timer activations in the same window (services can finish between samples)')
    timers = json.loads(''.join(run('systemctl', 'list-timers', '--all', '--no-pager', '--output=json')))
    for timer in timers:
        if (timer.get('last') or 0) / 1e6 >= time.time() - elapsed:
            cpu = usage.get(timer.get('activates'))
            sample = f'{cpu / 1e6:.3f} CPU s' if cpu is not None else 'no sample'
            print(timer['unit'], sample)
    print('HTTP p95 ms by service and target over 15m (no traffic omitted)')
    expr = 'histogram_quantile(0.95, sum by(service,instance,le)(rate(go_admin_kit_http_request_duration_seconds_bucket[15m])))'
    for row in query(expr):
        value = float(row['value'][1])
        if math.isfinite(value):
            print('%8.1f' % (value * 1000), row['metric'].get('service', 'monitor'), row['metric'].get('instance', ''))
    print(Path('/proc/loadavg').read_text().strip(), Path('/proc/pressure/cpu').read_text().splitlines()[0])


if __name__ == '__main__':
    main()

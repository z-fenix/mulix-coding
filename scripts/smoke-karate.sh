#!/usr/bin/env bash
# Explicitly provision a built CLI and the reviewed JAR; this smoke never
# installs or fetches a runner. It exercises a temporary project and loopback.
set -euo pipefail
: "${MULIX_BIN:?set the absolute path to the candidate mulix binary}"
: "${MULIX_KARATE_JAR:?set the absolute path to karate-agent-2.1.5.RC1.jar}"
python3 -I -B - <<'PY'
import hashlib
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
from threading import Thread

jar_sha = '9e5fc19c560fa6824aae07a52ec8ca11542ecf6e93bd9f823b039477525cf9e3'
binary = Path(os.environ['MULIX_BIN'])
jar = Path(os.environ['MULIX_KARATE_JAR'])
assert binary.is_absolute() and binary.is_file(), 'use an absolute candidate binary path'
assert jar.is_absolute() and jar.is_file(), 'use an absolute JAR path'
with jar.open('rb') as stream:
    assert hashlib.file_digest(stream, 'sha256').hexdigest() == jar_sha, 'wrong pinned JAR'

with TemporaryDirectory(prefix='mulix Karate smoke ') as directory:
    home = Path(directory).resolve()
    root = home / 'project 源码'
    temp = home / 'scratch'
    root.mkdir(); temp.mkdir()
    env = dict(os.environ, TMPDIR=str(temp), TEMP=str(temp), TMP=str(temp))
    env.pop('MULIX_SESSION_ID', None)

    def put(rel, text):
        target = root / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text, encoding='utf-8')

    def cli(*args, ok=True):
        p = subprocess.run([str(binary), *args], cwd=root, env=env,
                           text=True, encoding='utf-8', errors='replace', capture_output=True, timeout=60)
        if (p.returncode == 0) != ok:
            traces = sorted(temp.rglob('karate-events.jsonl'), key=lambda f: f.stat().st_mtime)
            if traces:
                for line in traces[-1].read_text(encoding='utf-8').splitlines():
                    event = json.loads(line)
                    if event.get('type') == 'ERROR':
                        print('fixture error:', event.get('data'), file=sys.stderr)
            raise RuntimeError(f'{args}: exit={p.returncode}\n{p.stdout}\n{p.stderr}')
        return p.stdout

    def state_set(field, value):
        cli('state', 'set', field, value)

    def git(*args):
        git_env = {key: value for key, value in env.items() if not key.startswith('GIT_')}
        git_env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM='1', GIT_ALLOW_PROTOCOL='')
        return subprocess.run(['git', '-c', 'user.name=Mulix fixture', '-c', 'user.email=fixture@example.invalid',
                               '-c', 'core.autocrlf=false', '-c', 'core.hooksPath=' + os.devnull, *args],
                              cwd=root, env=git_env, text=True, check=True, capture_output=True, timeout=30).stdout.strip()

    def transition(event, ok=True):
        return cli('state', 'transition', event, ok=ok)

    def record_review():
        preview = cli('review', '--dry-run')
        token = next(line.removeprefix('token: ') for line in preview.splitlines() if line.startswith('token: '))
        cli('review', '--expect', token)

    class Service(BaseHTTPRequestHandler):
        def do_GET(self):
            data = json.loads((root / 'behavior.json').read_text(encoding='utf-8'))
            key = self.path[1:]
            self.send_response(200 if key in data else 404)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'value': data.get(key)}).encode())

        def log_message(self, *ignored):
            pass

    with ThreadingHTTPServer(('127.0.0.1', 0), Service) as server:
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            env['SMOKE_URL'] = f'http://127.0.0.1:{server.server_port}'
            cli('_setup', '--host', 'claude', '--tracker', 'markdown')
            cli('new', 'Karate scope smoke')
            ctx = json.loads(cli('context', 'show', '--json'))
            scratch = Path(ctx['scratch_dir']) / 'verification'
            runtime = Path(ctx['runtime_dir']).relative_to(root).as_posix()
            fields = dict(line.split(':', 1) for line in cli('state', 'show').splitlines()
                          if ':' in line and not line.startswith(' '))
            assert fields['artifact_layout'].strip() == 'runtime-issues-v2'
            spec, plan, report = (fields[name].strip() for name in ('spec_path', 'tasks_dir', 'report_path'))

            def karate_runs():
                return set(scratch.glob('*-karate'))

            def cases(run):
                raw = run / 'output/karate-json/karate-events.jsonl'
                assert (run / 'karate-agent.log').is_file(), 'no separate rolling log'
                return [(e['data']['feature'], e['data']['name'], e['data']['passed'])
                        for e in map(json.loads, raw.read_text(encoding='utf-8').splitlines())
                        if e['type'] == 'SCENARIO_EXIT' and e['data']['callDepth'] == 0]

            def scenario_run(*args, ok=True):
                before = karate_runs()
                cli(*args, ok=ok)
                new = karate_runs() - before
                assert len(new) == 1, f'expected one Karate run, observed {len(new)}'
                return cases(new.pop())

            put(spec, '# Spec: the API keeps its behavior\n\n## Problem Statement\n\nAPI behavior can drift.\n\n## Solution\n\nKeep each endpoint\'s value.\n\n## User Stories\n\n1. As a client, I want each endpoint unchanged, so that I keep working.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) Each endpoint returns its specified value.\n\n## Implementation Decisions\n\n- None.\n\n## Testing Decisions\n\n- **HTTP seam**: Karate scenarios against the local service.\n\n## Out of Scope\n\n- New endpoints.\n\n## Further Notes\n\n- None.\n')
            # Workflow v2: a bounded change's confirmed spec is its design.
            state_set('design_track', 'bounded'); state_set('spec_approved', 'true')
            transition('design-skipped')
            first = 'features/task-1/first case.feature'
            second = 'features/task-2/second.feature'
            final = 'features/final/integration.feature'
            def case(id, file, scenario, task=None):
                row = dict(id=id, criterion='AC-001', suite='karate', file=f'{runtime}/tests/{file}',
                           test=f'{runtime}/tests/{file}#{scenario}')
                if task:
                    row.update(task=task, point='specified result', given='the local service',
                               when='getting its endpoint', then='its specified value is returned')
                return row
            docs_case = dict(id='TC-003', criterion='AC-001', task=3, point='fixture docs', given='the API notes',
                             when='checking the documented route', then='its spelling is correct',
                             suite='docs', test='documented route', file='check-docs.py')
            def task_doc(n, filename, heading, task_case, *, kind='code', reason=None, final_case=None):
                task = dict(number=n, kind=kind)
                if reason is not None:
                    task['reason'] = reason
                matrix = dict(tasks=[task], cases=[task_case])
                if final_case is not None:
                    matrix['verify_cases'] = [final_case]
                put(f'{plan}/{n:02d}-{filename}.md',
                    f'## Task {n}: {heading}\n\n```mulix-tests\n' + json.dumps(matrix, ensure_ascii=False) + '\n```\n')

            task_doc(1, 'first-endpoint', 'Implement first endpoint', case('TC-001', first, '值保持不变', 1))
            task_doc(2, 'second-endpoint', 'Implement second endpoint', case('TC-002', second, 'second', 2),
                     final_case=case('TC-004', final, 'joined flow'))
            task_doc(3, 'check-docs', 'Check docs', docs_case,
                     kind='documentation', reason='check the actual API notes')
            put('.mulix/quality.yaml', json.dumps(dict(schema='mulix.quality.v1', suites=[
                dict(id='karate', format='karate-jsonl', karate=dict(version='2.1.5.RC1', sha256=jar_sha, environment='smoke', env=['SMOKE_URL'])),
                dict(id='docs', format='json', cwd='.', command=[sys.executable, '-I', '-B', 'check-docs.py']),
            ])))
            transition('tasks-complete'); state_set('execution_method', 'inline')
            assert (root / runtime / 'tests').is_dir()
            for rel, name, endpoint, expected in [(first,'值保持不变','first',2),(second,'second','second',3),(final,'joined flow','joined',True)]:
                put(runtime+'/tests/'+rel, f'''Feature: {endpoint}
Scenario: {name}
* def prepared = call read('this:../../helpers/identity.feature')
Given url baseUrl
And path '{endpoint}'
When method get
Then status 200
And match prepared.ok == true
And match response.value == {json.dumps(expected)}
''')
            put(runtime+'/tests/helpers/identity.feature', 'Feature: reusable check\nScenario: nested calculation\n* def ok = 1 + 1 == 2\n')
            put(runtime+'/tests/helpers/karate-config.js', "function fn() { return { baseUrl: karate.sysenv('SMOKE_URL') }; }\n")
            put('notes.md', 'Endpoint: /first\n')
            put('check-docs.py', "import json, sys\nfrom pathlib import Path\nok = Path('notes.md').read_text().strip() == 'Endpoint: /first'\nprint(json.dumps({'name': 'documented route', 'status': 'pass' if ok else 'fail'}))\nsys.exit(not ok)\n")
            original = {f.relative_to(root).as_posix(): f.read_bytes() for f in (root/runtime/'tests').rglob('*') if f.is_file()}
            data = dict(first=0, second=0, joined=False)
            put('behavior.json', json.dumps(data))
            def receipt(n):
                token = cli('test', 'receipt', '--task', n, '--plan-path', plan, '--id-only').strip()
                assert len(token) == 32 and all(ch in '0123456789abcdef' for ch in token)
                return f'- Task {n}: complete (receipt {token})\n'

            completions = []
            for n, key, value, file, name in [('1','first',2,first,'值保持不变'),('2','second',3,second,'second')]:
                assert scenario_run('test','run','--task',n,'--stage','red') == [(file,name,False)]
                data[key] = value; put('behavior.json', json.dumps(data))
                assert scenario_run('test','run','--task',n,'--stage','green') == [(file,name,True)]
                before = karate_runs()
                completions.append(receipt(n))
                assert karate_runs() == before, 'closure relaunched JAR'
            before = karate_runs()
            cli('test','run','--task','3','--stage','check')
            completions.append(receipt('3'))
            assert karate_runs() == before, 'non-Karate task ran the JAR'
            workspace = f'{runtime}/sdd/issues'
            assert (root / workspace / 'plan-path').read_text(encoding='utf-8') == plan + '\n'
            put(f'{workspace}/progress.md', f'# SDD progress — plan: {plan}\n' + ''.join(completions))
            transition('build-complete')
            assert karate_runs() == before
            put(report, '# Synthetic smoke review\n```mulix-review\nreviewer: smoke fixture\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n')
            failed = scenario_run('verify', ok=False)
            assert sorted(failed) == sorted([(first,'值保持不变',True),(second,'second',True),(final,'joined flow',False)])
            transition('verify-pass', ok=False)
            transition('verify-fail')
            data['joined'] = True; put('behavior.json', json.dumps(data))
            transition('build-complete')
            assert sorted(scenario_run('verify')) == sorted([(first,'值保持不变',True),(second,'second',True),(final,'joined flow',True)])
            record_review()
            before = karate_runs()
            transition('verify-pass'); state_set('archive_confirmation', 'confirmed')
            data['unrelated'] = True; put('behavior.json', json.dumps(data))
            transition('archived', ok=False)
            assert karate_runs() == before, 'stale archive unexpectedly launched a runner'
            git('init', '-q', '-b', 'main')
            git('commit', '-q', '--allow-empty', '-m', 'fixture baseline')
            baseline = git('rev-parse', 'HEAD')
            git('switch', '-qc', 'feature')
            git('add', '-A', '--', '.', ':(exclude).mulix/.runtime/**', ':(exclude).mulix/active')
            git('add', '--force', '--', runtime + '/tests')
            git('commit', '-qm', 'fixture delivery')
            candidate = git('rev-parse', 'HEAD')
            assert len(scenario_run('verify')) == 3
            record_review()
            preview = cli('integration', 'target', 'local', 'main', '--dry-run')
            token = next(line.removeprefix('token: ') for line in preview.splitlines() if line.startswith('token: '))
            cli('integration', 'target', 'local', 'main', '--expect', token)
            cli('integration', 'prepare')
            state_set('archive_confirmation', 'confirmed')
            transition('archived', ok=False)
            git('merge-base', '--is-ancestor', baseline, candidate)
            git('update-ref', 'refs/heads/main', candidate, baseline)
            before = karate_runs(); transition('archived')
            assert karate_runs() == before, 'archive relaunched JAR'
            actual = {f.relative_to(root).as_posix(): f.read_bytes() for f in (root/runtime/'tests').rglob('*') if f.is_file()}
            assert actual == original, 'runtime tests received generated files or changed bytes'
            print('Karate RC1: 2 scoped RED/GREEN pairs, 1 non-Karate CHECK, full 3-scenario verify, regression/stale archive rejected, receipts closed without rerunning.')
        finally:
            server.shutdown()
            thread.join(timeout=5)
PY

#!/usr/bin/env python3
"""Initialize/verify the reviewed Robust core three-table baseline, preserving data."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

OPTIONAL_TABLES = ['workload_instances', 'gpu_workload', 'training_log_pattern', 'node_registry', 'workspace']


def load_baseline(directory):
    directory = Path(directory)
    manifest = json.loads((directory / 'manifest.json').read_text())
    names = [x['name'] for x in manifest['tables']]
    if set(names) != {'container_event', 'log_alert_rule', 'log_alert_event'} or len(names) != 3:
        raise ValueError('Expected the reviewed Robust core three-table baseline')
    for item in manifest['tables']:
        path = directory / item['file']
        if path.parent.resolve() != directory.resolve() or path.suffix != '.sql':
            raise ValueError('Invalid schema file path')
        data = path.read_bytes()
        if hashlib.sha256(data).hexdigest() != item['sha256']:
            raise ValueError('Schema checksum mismatch: ' + str(path))
        text = data.decode()
        sql = '\n'.join(line for line in text.splitlines() if not line.lstrip().startswith('--'))
        if re.search(r'\b(DROP|TRUNCATE|DELETE|INSERT|UPDATE|COPY|GRANT|REVOKE)\b', sql, re.I):
            raise ValueError('Schema package must contain structure only, without data replacement or grants')
        item['sql'] = text
    return manifest


def structure_errors(tables, manifest):
    problems = []
    for item in manifest['tables']:
        if item['name'] not in tables:
            problems.append('missing table ' + item['name'])
            continue
        columns = {c['name']: c for c in tables[item['name']]}
        for required in item['columns']:
            col = columns.get(required['name'])
            if col is None:
                problems.append(item['name'] + ': missing column ' + required['name'])
            elif col['type'] != required['type']:
                problems.append(item['name'] + '.' + required['name'] + ': type ' + col['type'] + ' differs from baseline ' + required['type'])
    return problems


class Database:
    def __init__(self, args):
        self.args = args
        for value in [args.cluster, args.database, args.user]:
            if not re.fullmatch(r'[a-zA-Z_][a-zA-Z0-9_-]*', value):
                raise ValueError('Invalid database/cluster/user identifier')
        self.kube = ['kubectl', '--context', args.context, '--request-timeout=30s', '-n', 'primus-robust']
        pods = json.loads(self.run(['get', 'pods', '-l', 'postgres-operator.crunchydata.com/cluster=' + args.cluster + ',postgres-operator.crunchydata.com/role=master', '-o', 'json']))['items']
        if len(pods) != 1:
            raise ValueError('Expected exactly one primary PostgreSQL Pod for ' + args.cluster)
        self.pod = pods[0]['metadata']['name']
        self.exec = ['exec', '-i', self.pod, '-c', 'database', '--']

    def run(self, args, data=None, binary=False):
        q = subprocess.run(self.kube + args, input=data, capture_output=True, text=not binary, timeout=180)
        if q.returncode:
            error = q.stderr.decode(errors='replace') if binary else q.stderr
            raise RuntimeError(error[:1600])
        return q.stdout

    def sql(self, text):
        return self.run(self.exec + ['env', 'PGCONNECT_TIMEOUT=5', 'psql', '-X', '-q', '-U', 'postgres', '-d', self.args.database, '-v', 'ON_ERROR_STOP=1', '-At'], text)

    def tables(self):
        text = self.sql("select coalesce(json_agg(t),'[]'::json) from (select table_name, json_agg(json_build_object('name',column_name,'type',data_type) order by ordinal_position) as columns from information_schema.columns where table_schema='public' group by table_name) t;")
        return {x['table_name']: x['columns'] for x in json.loads(text)}

    def audit_directory(self):
        path = Path(self.args.audit_root) / ('robust-db-init-' + datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%S%fZ'))
        path.mkdir(mode=0o700, parents=True)
        path.chmod(0o700)
        return path

    def initialize(self, manifest):
        tables = self.tables()
        # Never try to repair an incompatible existing table by rebuilding it.
        existing_manifest = dict(manifest, tables=[x for x in manifest['tables'] if x['name'] in tables])
        errors = structure_errors(tables, existing_manifest)
        if errors:
            raise ValueError('; '.join(errors))
        missing = [x for x in manifest['tables'] if x['name'] not in tables]
        if not missing:
            print('[Robust DB] Core baseline already present; no DDL or data changes', flush=True)
            return
        audit = self.audit_directory()
        backup = self.run(self.exec + ['pg_dump', '-U', 'postgres', '-d', self.args.database, '-Fc'], binary=True)
        (audit / 'before.dump').write_bytes(backup)
        if not backup.startswith(b'PGDMP'):
            raise ValueError('Database backup format validation failed')
        listing = self.run(self.exec + ['pg_restore', '--list'], backup, binary=True)
        (audit / 'before.list').write_bytes(listing)
        (audit / 'plan.json').write_text(json.dumps({'database': self.args.database, 'version': manifest['version'], 'create_only': [x['name'] for x in missing], 'preserve': sorted(tables)}, indent=2))
        print('[Robust DB] Backed up database; initializing absent core tables only: ' + ','.join(x['name'] for x in missing) + '; audit=' + str(audit), flush=True)
        # Existing rows/sequences are untouched. Errors roll back the complete initialization.
        sql = f'''BEGIN;
SET LOCAL lock_timeout='15s'; SET LOCAL statement_timeout='60s';
SELECT pg_advisory_xact_lock(70261026);
SET LOCAL ROLE "{self.args.user}";
'''
        sql += '\n'.join(x['sql'] for x in missing)
        sql += '\nCOMMIT;\n'
        self.sql(sql)

    def verify(self, manifest):
        tables = self.tables()
        errors = structure_errors(tables, manifest)
        if errors:
            raise ValueError('; '.join(errors))
        # Test actual application-role permissions, not just administrator connectivity.
        text = 'BEGIN READ ONLY; SET LOCAL ROLE "' + self.args.user + '";\n'
        for item in manifest['tables']:
            columns = ','.join('"' + x['name'] + '"' for x in item['columns'])
            text += 'SELECT ' + columns + ' FROM public."' + item['name'] + '" LIMIT 0;\n'
            checks = ["has_table_privilege(current_user,'public." + item['name'] + "','" + privilege + "')" for privilege in ('INSERT', 'UPDATE', 'DELETE')]
            checks.append("has_sequence_privilege(current_user,'public." + item['name'] + "_id_seq','USAGE')")
            text += 'SELECT ' + ' AND '.join(checks) + ';\n'
        result = self.sql(text + 'ROLLBACK;\n')
        if [x for x in result.splitlines() if x.strip()] != ['t', 't', 't']:
            raise ValueError('Application role lacks required table or sequence privileges')
        absent = [x for x in OPTIONAL_TABLES if x not in tables]
        print('[Robust DB] PASS: three core tables, required columns, application SELECT/write privileges and sequences', flush=True)
        if absent:
            print('[Robust DB] Optional Analyzer modules are NOT initialized (not part of historical core baseline): ' + ','.join(absent) + '. They may continue reporting missing-table errors; raw log recovery is checked separately.', flush=True)
        return {'baseline': manifest['version'], 'core_tables': [x['name'] for x in manifest['tables']], 'optional_missing': absent}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=['check-source', 'initialize', 'verify'])
    parser.add_argument('--schema-dir', default=str(Path(__file__).with_name('robust-db')))
    parser.add_argument('--context')
    parser.add_argument('--cluster', default='robust-db')
    parser.add_argument('--database', default='robust')
    parser.add_argument('--user', default='robust')
    parser.add_argument('--audit-root')
    args = parser.parse_args()
    manifest = load_baseline(args.schema_dir)
    if args.mode == 'check-source':
        print('[Robust DB] Schema source checksum/structure checks passed: ' + manifest['version'])
        return
    if not args.context or not args.audit_root:
        parser.error('--context and --audit-root are required')
    db = Database(args)
    if args.mode == 'initialize':
        db.initialize(manifest)
    result = db.verify(manifest)
    audit = db.audit_directory()
    (audit / 'verification.json').write_text(json.dumps(result, indent=2))


if __name__ == '__main__':
    try:
        main()
    except Exception as exc:
        print('[Robust DB] STOPPED: ' + str(exc), file=sys.stderr)
        raise SystemExit(1)

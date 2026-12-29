"""Checks against false-positive health and destructive database initialization."""
import copy
import importlib.util
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]


def load(name):
    spec = importlib.util.spec_from_file_location(name, ROOT / ('install-' + name + '.py'))
    obj = importlib.util.module_from_spec(spec); spec.loader.exec_module(obj)
    return obj


D, O = load('database'), load('opensearch')


class ProbeTests(unittest.TestCase):
    def instance(self):
        return O.Installer(SimpleNamespace(context='test', replicas=2, timeout=60, audit_root='/unused', mode='verify'))

    def test_actual_log_index_write_read_and_owned_document_cleanup(self):
        obj = self.instance(); calls = []; saved = {}
        def http(path, method='GET', body=None):
            calls.append((path, method, body))
            if method == 'PUT': saved['body'] = body; return {'result': 'created'}
            if method == 'GET': return {'found': True, '_source': saved['body']}
            return {'result': 'deleted'}
        with patch.object(obj, 'http', side_effect=http), patch.object(obj, 'save'):
            obj.write_read_probe()
        self.assertEqual([c[1] for c in calls], ['PUT', 'GET', 'DELETE'])
        self.assertTrue(calls[0][0].startswith('/node-'))
        self.assertIn('/_doc/primus-install-check-', calls[-1][0])
        self.assertNotIn('labels', saved['body']['kubernetes'])
        self.assertEqual(calls[0][0].split('/_create/')[1].split('?')[0], calls[-1][0].split('/_doc/')[1].split('?')[0])

    def test_read_mismatch_fails_even_if_health_is_green(self):
        obj = self.instance()
        with patch.object(obj, 'http', side_effect=[{'result': 'created'}, {'found': True, '_source': {'wrong': True}}, {'result': 'deleted'}]) as http:
            with self.assertRaisesRegex(RuntimeError, 'read-back'): obj.write_read_probe()
            self.assertEqual(http.call_args.args[1], 'DELETE')

    def test_primary_write_failure_fails_and_attempts_cleanup(self):
        obj = self.instance()
        with patch.object(obj, 'http', side_effect=[RuntimeError('shard is not in primary mode'), {'result': 'not_found'}]) as http:
            with self.assertRaisesRegex(RuntimeError, 'primary mode'): obj.write_read_probe()
            self.assertEqual(http.call_count, 2)

    def test_cleanup_failure_is_not_reported_as_success(self):
        obj = self.instance(); body = {}
        def http(path, method='GET', data=None):
            if method == 'PUT': body['saved'] = data; return {'result': 'created'}
            if method == 'GET': return {'found': True, '_source': body['saved']}
            return {'result': 'unexpected'}
        with patch.object(obj, 'http', side_effect=http):
            with self.assertRaisesRegex(RuntimeError, 'cleanup'): obj.write_read_probe()


class DatabaseTests(unittest.TestCase):
    def baseline(self):
        return D.load_baseline(ROOT / 'robust-db')

    def instance(self):
        obj = object.__new__(D.Database)
        obj.args = SimpleNamespace(database='robust', user='robust', audit_root='/unused')
        return obj

    def test_packaged_baseline_has_exact_historical_three_tables(self):
        manifest = self.baseline()
        self.assertEqual({x['name'] for x in manifest['tables']}, {'container_event', 'log_alert_rule', 'log_alert_event'})

    def test_existing_compatible_database_never_receives_ddl(self):
        obj = self.instance(); manifest = self.baseline()
        tables = {x['name']: x['columns'] for x in manifest['tables']}
        with patch.object(obj, 'tables', return_value=tables), patch.object(obj, 'sql') as sql, patch.object(obj, 'run') as run:
            obj.initialize(manifest)
            sql.assert_not_called(); run.assert_not_called()

    def test_incompatible_existing_column_is_not_rebuilt(self):
        obj = self.instance(); manifest = self.baseline()
        tables = {x['name']: copy.deepcopy(x['columns']) for x in manifest['tables']}
        tables['container_event'][0]['type'] = 'text'
        with patch.object(obj, 'tables', return_value=tables), patch.object(obj, 'sql') as sql:
            with self.assertRaisesRegex(ValueError, 'differs from baseline'): obj.initialize(manifest)
            sql.assert_not_called()

    def test_missing_table_is_visible(self):
        self.assertTrue(any('missing table' in x for x in D.structure_errors({}, self.baseline())))

    def test_verification_checks_app_permissions_not_admin_only(self):
        obj = self.instance(); manifest = self.baseline()
        tables = {x['name']: x['columns'] for x in manifest['tables']}
        with patch.object(obj, 'tables', return_value=tables), patch.object(obj, 'sql', return_value='t\nf\nt\n') as sql:
            with self.assertRaisesRegex(ValueError, 'privileges'): obj.verify(manifest)
            self.assertIn('SET LOCAL ROLE "robust"', sql.call_args.args[0])
            self.assertIn('BEGIN READ ONLY', sql.call_args.args[0])

    def test_schema_checksum_change_rejected(self):
        import shutil
        with tempfile.TemporaryDirectory() as temp:
            for p in (ROOT / 'robust-db').iterdir(): shutil.copy(p, temp)
            with (Path(temp) / 'container_event.sql').open('a') as out: out.write('\n-- modified\n')
            with self.assertRaisesRegex(ValueError, 'checksum'): D.load_baseline(temp)


if __name__ == '__main__':
    unittest.main()

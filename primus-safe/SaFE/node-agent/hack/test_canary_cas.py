import copy
import importlib.util
import json
from pathlib import Path
from types import SimpleNamespace
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('canary_cas', ROOT / 'deploy/integrated/canary_cas.py')
cas = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cas)


class API:
    def __init__(self, operation, failures=1, error=None, foreign=False, replaced=False, advance=True):
        self.obj = {'metadata': {'uid': 'original', 'resourceVersion': '1'},
                    'status': {'conditions': [{'type': 'Ready', 'status': 'True'}]},
                    'data': {'existing': '{"id":"211"}'}}
        if operation == 'condition-remove':
            self.obj['status']['conditions'].append(dict(type='primus-safe.990', reason='test', message='mine'))
        if operation == 'policy-remove':
            self.obj['data']['canary'] = '{"id":"990","action":""}'
        self.operation = operation
        self.failures = failures
        self.error = error or 'The request is invalid: the server rejected our request due to an error in our request'
        self.foreign, self.replaced, self.advance = foreign, replaced, advance
        self.patches = 0

    def __call__(self, command):
        if command[0] == 'get':
            return SimpleNamespace(returncode=0, stdout=json.dumps(self.obj), stderr='')
        self.patches += 1
        if self.patches <= self.failures:
            if self.advance:
                self.obj['metadata']['resourceVersion'] = str(int(self.obj['metadata']['resourceVersion']) + 1)
                self.obj['status']['conditions'][0]['status'] = 'False'
                self.obj['data']['unrelated-new'] = 'preserved'
            if self.replaced:
                self.obj['metadata']['uid'] = 'replacement'
            if self.foreign:
                if self.operation.startswith('condition'):
                    self.obj['status']['conditions'].append(dict(type='primus-safe.990', reason='other', message='other'))
                else:
                    self.obj['data']['canary'] = 'other'
            return SimpleNamespace(returncode=1, stdout='', stderr=self.error)
        patch = json.loads(command[command.index('-p') + 1])
        for step in patch:
            parts = step['path'].strip('/').split('/')
            parent = self.obj
            for part in parts[:-1]:
                parent = parent[part]
            key = parts[-1]
            if step['op'] == 'test':
                assert parent[key] == step['value']
            elif step['op'] == 'remove':
                del parent[key]
            else:
                parent[key] = copy.deepcopy(step['value'])
        return SimpleNamespace(returncode=0, stdout='', stderr='')


def args(operation):
    return SimpleNamespace(operation=operation, uid='original', node='node09', namespace='primus-safe',
                           condition_type='primus-safe.990', reason='test', message='mine',
                           key='canary', value='{"id":"990","action":""}', monitor_id='990')


class CanaryCAS(unittest.TestCase):
    def test_all_four_operations_retry_and_preserve_concurrent_updates(self):
        for operation in ['condition-add', 'condition-remove', 'policy-add', 'policy-remove']:
            with self.subTest(operation=operation):
                api = API(operation)
                cas.mutate(args(operation), run=api, sleep=lambda _: None)
                self.assertEqual(api.patches, 2)
                self.assertEqual(api.obj['status']['conditions'][0]['status'], 'False')
                self.assertEqual(api.obj['data']['unrelated-new'], 'preserved')
                self.assertEqual(api.obj['data']['existing'], '{"id":"211"}')
                if operation.startswith('condition'):
                    self.assertEqual(len(api.obj['status']['conditions']), 2 if operation.endswith('add') else 1)
                else:
                    self.assertEqual('canary' in api.obj['data'], operation.endswith('add'))

    def test_permanent_failures_do_not_retry_even_when_version_changes(self):
        for error in ['Forbidden', 'Unauthorized', 'invalid status value', 'request timed out']:
            with self.subTest(error=error):
                api = API('condition-add', error=error)
                with self.assertRaises(cas.CanaryError):
                    cas.mutate(args('condition-add'), run=api, sleep=lambda _: None)
                self.assertEqual(api.patches, 1)

    def test_invalid_request_without_version_change_is_not_retried(self):
        api = API('condition-add', advance=False)
        with self.assertRaises(cas.CanaryError):
            cas.mutate(args('condition-add'), run=api, sleep=lambda _: None)
        self.assertEqual(api.patches, 1)

    def test_replacement_uid_stops_retry(self):
        api = API('condition-add', replaced=True)
        with self.assertRaisesRegex(cas.CanaryError, 'replaced'):
            cas.mutate(args('condition-add'), run=api, sleep=lambda _: None)
        self.assertEqual(api.patches, 1)

    def test_foreign_state_is_not_overwritten_or_removed(self):
        for operation in ['condition-add', 'condition-remove', 'policy-add', 'policy-remove']:
            with self.subTest(operation=operation):
                api = API(operation, foreign=True)
                with self.assertRaises(cas.CanaryError):
                    cas.mutate(args(operation), run=api, sleep=lambda _: None)
                self.assertEqual(api.patches, 1)

    def test_bounded_retries(self):
        api = API('condition-add', failures=99)
        with self.assertRaisesRegex(cas.CanaryError, 'after 8 attempts'):
            cas.mutate(args('condition-add'), run=api, sleep=lambda _: None)
        self.assertEqual(api.patches, 8)

    def test_absent_cleanup_is_idempotent(self):
        for operation in ['condition-remove', 'policy-remove']:
            api = API('condition-add', failures=0)
            cas.mutate(args(operation), run=api, sleep=lambda _: None)
            self.assertEqual(api.patches, 0)

    def test_policy_id_collision_under_other_key_is_rejected(self):
        api = API('policy-add', failures=0)
        api.obj['data']['foreign'] = '{"id":"990"}'
        with self.assertRaises(cas.CanaryError):
            cas.mutate(args('policy-add'), run=api, sleep=lambda _: None)
        self.assertEqual(api.patches, 0)


if __name__ == '__main__':
    unittest.main()


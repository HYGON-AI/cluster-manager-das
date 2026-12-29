import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from immutable_runtime_image import immutable_reference

ROOT = Path(__file__).resolve().parents[1]
DIGEST = 'sha256:' + 'a' * 64


class OfflineImageResolutionTest(unittest.TestCase):
    def test_cri_id_variants(self):
        for prefix in ('', 'docker://', 'containerd://', 'cri-o://'):
            with self.subTest(prefix=prefix):
                self.assertEqual(immutable_reference('local/agent:release', prefix + DIGEST), DIGEST)
        ref = 'registry/agent@' + DIGEST
        self.assertEqual(immutable_reference('agent:release', 'docker-pullable://' + ref), ref)
        self.assertEqual(immutable_reference(ref, 'docker://sha256:' + 'b' * 64), ref)

    def test_unrecognized_or_mutable_runtime_identity_is_rejected(self):
        for value in ('', 'agent:release', 'docker://sha256:123', 'evil://' + DIGEST):
            with self.subTest(value=value), self.assertRaises(ValueError):
                immutable_reference('agent:release', value)

    def run_resolution(self, *, immutable=DIGEST, mode='offline', policy='Never', proof='', fail=False):
        source = (ROOT/'deploy/integrated/install.sh').read_text()
        functions = source[source.index('validate_image_reference() {'):source.index('validate_rollout_inputs() {')]
        with tempfile.TemporaryDirectory() as d:
            helper = Path(d)/'prove-runtime-image.sh'
            helper.write_text('#!/bin/bash\nset -eu\n' + ('exit 1\n' if fail else '''
while (($#)); do if [[ $1 == --output ]]; then out=$2; fi; shift; done
printf '%s' "$RECEIPT" > "$out"
'''))
            helper.chmod(0o755)
            script = 'set -eu\ndie() { echo "$*" >&2; exit 1; }; log() { :; }\n' + functions + '\nvalidate_image_lookup_reference\nprepare_runtime_proof\nprintf "PINNED=%s" "$IMAGE"\n'
            env = dict(os.environ, HERE=d, JOURNAL_DIR=d, IMAGE='local/agent:release',
                       IMAGE_MODE=mode, IMAGE_PULL_POLICY=policy, RUNTIME_PROOF=proof,
                       CLUSTER_UID='test', NAMESPACE='test', SELECTOR='test=yes', IMAGE_PULL_SECRET='',
                       RECEIPT=json.dumps({'immutableImage':immutable,'targetNodes':['test-node']}))
            return subprocess.run(['bash','-c',script],env=env,capture_output=True,text=True)

    def test_named_offline_tag_is_pinned_after_automatic_proof(self):
        result = self.run_resolution()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, 'PINNED=' + DIGEST)

    def test_proof_failure_or_unpinned_proof_never_reaches_rollout(self):
        for options in ({'fail':True}, {'immutable':'local/agent:release'}):
            result = self.run_resolution(**options)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn('PINNED=', result.stdout)

    def test_registry_policy_and_supplied_receipt_do_not_bypass_strict_validation(self):
        for options in ({'mode':'registry'}, {'policy':'Always'}, {'proof':'/given-proof'}):
            result = self.run_resolution(**options)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn('PINNED=', result.stdout)

    def test_canary_denied_authorization_precedes_all_mutations(self):
        with tempfile.TemporaryDirectory() as d:
            kubectl=Path(d)/'kubectl';log=Path(d)/'calls'
            kubectl.write_text('''#!/usr/bin/env python3
import json,os,sys
a=sys.argv[1:]
with open(os.environ['CALL_LOG'],'a') as f:f.write(json.dumps(a)+'\\n')
if a[:2]==['get','namespace']:print('{"metadata":{"uid":"test"}}')
elif a[:2]==['get','nodes']:print('{"items":[{"metadata":{"name":"node-a"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}')
else:sys.exit(1)
''');kubectl.chmod(0o755)
            result=subprocess.run(['bash',str(ROOT/'deploy/integrated/prove-resource-manager.sh'),'--output',d+'/receipt','--confirm','test'],env=dict(os.environ,PATH=d+':'+os.environ['PATH'],CALL_LOG=str(log),PRIMUS_SAFE_CANARY_AUTH_WAIT_SECONDS='0'),text=True,capture_output=True)
            self.assertNotEqual(result.returncode,0)
            self.assertIn('installation membership',result.stderr)
            calls=[json.loads(l) for l in log.read_text().splitlines()]
            self.assertFalse(any(a[0] in ('patch','create','apply','delete') for a in calls),calls)


if __name__ == '__main__':
    unittest.main(verbosity=2)

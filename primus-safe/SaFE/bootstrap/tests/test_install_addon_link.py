import json
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

SCRIPT=pathlib.Path(__file__).resolve().parents[2]/'addons/install-builtin.sh'

@unittest.skipUnless(shutil.which('jq'),'jq required')
class ExistingLinkTests(unittest.TestCase):
    def run_link(self, metadata):
        with tempfile.TemporaryDirectory() as root:
            helm=pathlib.Path(root)/'helm'
            helm.write_text('''#!/usr/bin/env bash
if [[ "$1" == status ]]; then
 printf '%s' '{"name":"training-analysis","info":{"status":"deployed"},"version":1,"namespace":"primus-safe"}'
elif [[ "$1 $2" == 'get metadata' ]]; then
 printf '%s' "$HELM_METADATA"
else
 exit 99
fi
''');helm.chmod(0o755)
            env=dict(os.environ,PATH=root+os.pathsep+os.environ['PATH'],KUBECONFIG='/dev/null',HELM_METADATA=json.dumps(metadata))
            return subprocess.run(['bash',str(SCRIPT),'training-analysis'],env=env,capture_output=True,text=True)

    def test_status_without_chart_links_using_metadata(self):
        result=self.run_link({'chart':'training-analysis','name':'training-analysis','namespace':'primus-safe','status':'deployed'})
        self.assertEqual(result.returncode,0,result.stderr)

    def test_wrong_chart_namespace_or_phase_is_retained_and_rejected(self):
        expected={'chart':'training-analysis','name':'training-analysis','namespace':'primus-safe','status':'deployed'}
        for key,value in [('chart','unrelated'),('namespace','other'),('status','failed')]:
            result=self.run_link(dict(expected,**{key:value}))
            self.assertNotEqual(result.returncode,0)
            self.assertIn('retained unchanged',result.stderr)

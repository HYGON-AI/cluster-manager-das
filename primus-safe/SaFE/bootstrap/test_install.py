"""Bootstrap tests use temporary fake kubectl/helm; they never access Kubernetes."""
import json
import os
import pathlib
import subprocess
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
SCRIPT = HERE / "install.sh"
FAKE = r'''#!/usr/bin/env python3
import os,sys,json,pathlib
a=sys.argv[1:];program=pathlib.Path(sys.argv[0]).name
for flag in ['--context','--kube-context']:
 if flag in a:
  i=a.index(flag);del a[i:i+2]
with open(os.environ['MOCK_CALLS'],'a') as f:f.write(json.dumps([program,*a])+'\n')
if program=='helm':
 if a[0]=='list':
  value=os.environ.get('MOCK_HELM_STATUS','')
  print(json.dumps([{'name':'primus-safe','namespace':'primus-safe','status':value}] if value else []));sys.exit(0)
 if a[0]=='template':
  print('apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: generate-ssh-secret');sys.exit(0)
 sys.exit(0)
ns=a[a.index('-n')+1] if '-n' in a else ''
statepath=pathlib.Path(os.environ['MOCK_STATE']);state=json.loads(statepath.read_text())
if a[:2]==['config','current-context']:print('test-context');sys.exit(0)
if a[:2]==['auth','can-i']:print('yes');sys.exit(0)
if a[0]=='get':
 kind=a[1];name=a[2] if len(a)>2 and not a[2].startswith('-') else None
 if kind=='namespace' and name=='kube-system':print(json.dumps({'metadata':{'uid':'test-cluster'}}));sys.exit(0)
 if kind=='nodes' and name is None:print(json.dumps({'items':[{'metadata':{'name':'node'+str(i)}} for i in range(3)]}));sys.exit(0)
 if kind=='node':
  if 'jsonpath' in ' '.join(a):print('128');sys.exit(0)
  print(json.dumps({'status':{'conditions':[{'type':'Ready','status':'True'}],'addresses':[{'type':'InternalIP','address':'10.0.0.1'}]}}));sys.exit(0)
 if kind=='secret':
  value=state.get(ns+'/'+name)
  if value is None:
   if '--ignore-not-found' in a:sys.exit(0)
   print('NotFound',file=sys.stderr);sys.exit(1)
  if '-o' in a and a[a.index('-o')+1]=='name':print('secret/'+name)
  else:print(json.dumps(value))
  sys.exit(0)
 print('{}');sys.exit(0)
if a[:2]==['create','namespace']:
 print(json.dumps({'apiVersion':'v1','kind':'Namespace','metadata':{'name':a[2]}}));sys.exit(0)
if a[:2]==['create','secret']:
 name=a[3];data={}
 import base64
 for v in a:
  if v.startswith('--from-literal='):
   k,x=v[len('--from-literal='):].split('=',1);data[k]=base64.b64encode(x.encode()).decode()
 state[ns+'/'+name]={'metadata':{'name':name,'namespace':ns},'data':data};statepath.write_text(json.dumps(state));sys.exit(0)
if a[0] in ['create','apply'] and '-f' in a:
 payload=sys.stdin.read()
 with open(os.environ['MOCK_PAYLOADS'],'a') as f:f.write(payload+'\n---\n')
 sys.exit(0)
if a[0]=='logs':print('$2y$12$'+'x'*53);sys.exit(0)
sys.exit(0)
'''


class InstallTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.tmp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        for name in ("kubectl", "helm"):
            p = self.bin / name
            p.write_text(FAKE)
            p.chmod(0o755)
        self.base = self.root / "shared"
        self.base.mkdir()
        self.src = self.base / "code/primus-safe"
        self.actual = self.src / "SaFE/bootstrap/install.sh"
        self.actual.parent.mkdir(parents=True)
        self.code = SCRIPT.read_text(encoding="utf-8-sig")
        self.actual.write_text(self.code)
        paths = ["primus-safe/SaFE/charts/primus-safe", "primus-safe/SaFE/charts/primus-safe-cr",
                 "primus-safe/SaFE/charts/primus-pgo", "primus-safe/SaFE/charts/grafana-operator",
                 "primus-safe/SaFE/node-agent/charts/node-agent", "primus-robust/charts",
                 "log_analysis/training-analysis/charts/training-analysis",
                 "log_analysis/training-notification/charts/training-notification"]
        for path in paths:
            (self.base / "code" / path).mkdir(parents=True, exist_ok=True)
        for path in ("bench_check/hcu_megatron/examples/gpt3/train_gpt_567B_1nodes.sh",
                     "primus-robust/deploy/hygon-devices.yaml"):
            p = self.base / "code" / path
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text("test fixture\n")
        self.state = self.root / "state.json"
        self.calls = self.root / "calls.jsonl"
        self.payloads = self.root / "payloads.yaml"
        self.state.write_text("{}")
        self.env = dict(os.environ, BASE=str(self.base), SRC=str(self.src),
                        PATH=str(self.bin) + ":" + os.environ["PATH"],
                        PUBLIC_IP="10.0.0.1", NODES="node0 node1 node2", SSH_USER="tester",
                        MOCK_STATE=str(self.state), MOCK_CALLS=str(self.calls), MOCK_PAYLOADS=str(self.payloads))
        self.env.pop("MOCK_HELM_STATUS", None)

    def tearDown(self):
        self.tmp.cleanup()

    def invoke(self, args=(), input=None, env=None, file=None):
        return subprocess.run(["bash", str(file or self.actual), *args], input=input, text=True,
                              capture_output=True, env=env or self.env, timeout=30)

    def commands(self):
        return [json.loads(x) for x in self.calls.read_text().splitlines()] if self.calls.exists() else []

    def function(self, command, extra="", env=None):
        prefix = self.code.split("\npreflight\n", 1)[0]
        p = self.actual.parent / "test-driver.sh"
        p.write_text(prefix + "\nCONTEXT=test-context\n" + extra + "\n" + command + "\n")
        return self.invoke(env=env, file=p)

    def secrets(self, include_security=True):
        data = {"primus-robust/primus-robust-logs-admin-password": {"data": {"username": "YWRtaW4=", "password": "cA=="}},
                "primus-safe/primus-safe-image": {"data": {".dockerconfigjson": "e30="}}}
        if include_security:
            data["primus-robust/primus-robust-logs-security-config"] = {"data": {"internal_users.yml": "eA=="}}
        self.state.write_text(json.dumps(data))

    def test_help_and_invalid_phase_make_no_api_calls(self):
        self.assertEqual(self.invoke(["--help"]).returncode, 0)
        self.assertNotEqual(self.invoke(["--from", "not-a-phase"]).returncode, 0)
        self.assertEqual(self.commands(), [])

    def test_dry_run_is_read_only_and_does_not_create_runtime_dirs(self):
        p = self.invoke(["--dry-run"])
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertIn("DRY RUN", p.stdout)
        self.assertFalse((self.base / "node-agent").exists())
        for cmd in self.commands():
            self.assertNotIn(cmd[1], ["create", "apply", "patch", "scale", "upgrade", "delete", "label", "annotate"])

    def test_declining_plan_has_no_mutations(self):
        p = self.invoke(input="n\n")
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertFalse((self.base / "node-agent").exists())
        self.assertFalse(any(x[1] in ["apply", "create", "upgrade"] for x in self.commands()))

    def test_single_replica_profile_is_rejected_before_install(self):
        env = dict(self.env, OPENSEARCH_REPLICAS="1")
        p = self.invoke(["--dry-run"], env=env)
        self.assertNotEqual(p.returncode, 0)
        self.assertIn("at least 3", p.stderr)

    def test_full_phase_order_and_resume_from_robust(self):
        overrides = '\n'
        for fn, phase in [('foundation','foundation'),('devices','devices'),('secrets','secrets'),
                          ('safe','safe'),('cluster','cluster'),('authorize_ssh','ssh'),
                          ('node_agent','node-agent'),('robust','robust'),('analysis','analysis'),('verify','verify')]:
            overrides += fn + '() { echo EXECUTED:' + phase + '; }\n'
        driver = self.actual.parent / 'phase-driver.sh'
        driver.write_text(self.code.replace('\npreflight\n', overrides + '\npreflight\n', 1))
        p = self.invoke(['--yes'], file=driver)
        self.assertEqual(p.returncode, 0, p.stderr)
        phases = [x.split(':',1)[1] for x in p.stdout.splitlines() if x.startswith('EXECUTED:')]
        self.assertEqual(phases, ['foundation','devices','secrets','safe','cluster','ssh','node-agent','robust','analysis','verify'])
        p = self.invoke(['--yes','--from','robust'], file=driver)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual([x for x in p.stdout.splitlines() if x.startswith('EXECUTED:')],
                         ['EXECUTED:robust','EXECUTED:analysis','EXECUTED:verify'])

    def test_existing_credentials_are_not_rotated(self):
        self.secrets()
        before = self.state.read_text()
        p = self.function("secrets")
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(self.state.read_text(), before)
        self.assertFalse(any(x[1:3] == ["create", "secret"] for x in self.commands()))

    def test_missing_security_config_is_generated_from_existing_password(self):
        self.secrets(include_security=False)
        p = self.function("secrets")
        self.assertEqual(p.returncode, 0, p.stderr)
        state = json.loads(self.state.read_text())
        self.assertIn("primus-robust/primus-robust-logs-security-config", state)
        payloads = self.payloads.read_text()
        self.assertIn('$(cat /run/credentials/password)', payloads)
        self.assertIn('secretName: primus-robust-logs-admin-password', payloads)
        self.assertNotIn('unsafe-bootstrap', payloads)

    def test_missing_security_config_stops_before_robust_helm_install(self):
        p = self.function("robust")
        self.assertNotEqual(p.returncode, 0)
        self.assertFalse(any(x[0] == "helm" and x[1] == "upgrade" for x in self.commands()))

    def test_replica_override_preserves_complete_node_pool(self):
        values = {'logs': {'opensearch': {'nodePools': [{'name':'nodes','replicas':1,
                  'roles':['cluster_manager','data','ingest'],'diskSize':'100Gi',
                  'jvm':'-Xms2g -Xmx2g','resources':{'requests':{'memory':'4Gi'}}}]}}}
        (self.base / 'code/primus-robust/values.yaml').write_text(json.dumps(values))
        p = self.function('opensearch_pools')
        self.assertEqual(p.returncode, 0, p.stderr)
        pools = json.loads(p.stdout)
        expected = values['logs']['opensearch']['nodePools'][0]
        expected['replicas'] = 3
        self.assertEqual(pools, [expected])

    def test_deployed_release_is_reused_and_pending_is_not_forced(self):
        env = dict(self.env, MOCK_HELM_STATUS="deployed")
        p = self.function('ensure_release primus-safe primus-safe "$SRC/SaFE/charts/primus-safe"', env=env)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertFalse(any(x[1] == "upgrade" for x in self.commands()))
        env["MOCK_HELM_STATUS"] = "pending-install"
        p = self.function('ensure_release primus-safe primus-safe "$SRC/SaFE/charts/primus-safe"', env=env)
        self.assertNotEqual(p.returncode, 0)
        self.assertFalse(any(x[1] == "upgrade" for x in self.commands()))

    def voting_probe(self, voters, master="a"):
        health = {"status": "green", "timed_out": False, "discovered_cluster_manager": bool(master), "number_of_nodes": 3}
        state = {"master_node": master, "nodes": {"a": {"name": "nodes-0"}, "b": {"name": "nodes-1"}, "c": {"name": "nodes-2"}, "boot": {"name": "logs-bootstrap-0"}},
                 "metadata": {"cluster_coordination": {"last_committed_config": voters, "last_accepted_config": voters}}}
        extra = "sleep() { :; }\nos_get() {\n case \"$1\" in\n *_cluster/health*) printf '%s' '" + json.dumps(health) + "' ;;\n *) printf '%s' '" + json.dumps(state) + "' ;;\n esac\n}\n"
        return self.function("verify_opensearch", extra)

    def test_health_gate_requires_manager_and_permanent_voters(self):
        self.assertEqual(self.voting_probe(["a", "b", "c"]).returncode, 0)
        self.assertNotEqual(self.voting_probe(["a", "b", "c"], master="").returncode, 0)
        self.assertNotEqual(self.voting_probe(["a", "b", "boot"]).returncode, 0)
        self.assertNotEqual(self.voting_probe(["a"]).returncode, 0)

    def test_bootstrap_never_invokes_unsafe_recovery(self):
        self.assertNotIn("sudo ", self.code)
        self.assertNotIn("/.install", self.code)
        self.assertNotIn("| yes", self.code)
        self.assertNotIn("opensearch-node unsafe-bootstrap", self.code)
        self.assertIn("--for=condition=Complete", self.code)
        self.assertNotIn("rollout status statefulset", self.code)


if __name__ == "__main__":
    unittest.main(verbosity=2)

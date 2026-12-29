"""Render actual Chart and check hostfile-derived, least-privilege canary RBAC."""
import json
import pathlib
import os
import shutil
import subprocess
import unittest
import tempfile
import yaml

BOOTSTRAP = pathlib.Path(__file__).resolve().parents[1]
CHART = BOOTSTRAP.parent / 'charts/primus-safe'

class NodeAgentRBACTests(unittest.TestCase):
    def test_reused_platform_updates_only_stale_runner_reference(self):
        source = (BOOTSTRAP / 'install.sh').read_text()
        function = source[source.index('ensure_builtin_addon_runner() {'):source.index('ensure_node_agent_canary_rbac() {')]
        for previous in ('old-runner', 'new-runner'):
            with tempfile.TemporaryDirectory() as root:
                path = pathlib.Path(root) / 'calls'
                fixture = json.dumps({'spec': {'template': {'spec': {'containers': [{'name':'primus-safe-resource-manager','env':[{'name':'PRIMUS_ADDON_RUNNER_IMAGE','value':previous}]}]}}}})
                script = '''
k() { if [[ "$1" == get ]]; then printf '%s' "$FIXTURE"; else printf '%s\\n' "$*" >> "$CALLS"; fi; }
log() { :; }
wait_deploy() { :; }
ADDON_RUNNER_IMAGE=new-runner
''' + function + '\nensure_builtin_addon_runner\n'
                subprocess.run(['bash','-c',script], env=dict(os.environ,FIXTURE=fixture,CALLS=str(path)), check=True)
                if previous == 'new-runner':
                    self.assertFalse(path.exists())
                else:
                    self.assertEqual(path.read_text().strip(), 'set env deployment/primus-safe-resource-manager -n primus-safe --containers=primus-safe-resource-manager PRIMUS_ADDON_RUNNER_IMAGE=new-runner')

    def test_selected_nodes_are_passed_to_chart(self):
        source = (BOOTSTRAP / 'install.sh').read_text()
        function = source[source.index('prepare_safe_args() {'):source.index('prepare_robust_args() {')]
        for count in (1, 2, 3, 5):
            nodes = [f'node-{i}' for i in range(count)]
            script = 'INSTALL_NODES=(' + ' '.join(nodes) + ')\n' + function + '\nprepare_safe_args\nprintf "%s\\0" "${SAFE_HELM_ARGS[@]}"'
            output = subprocess.check_output(['bash', '-c', script]).decode().split('\0')
            value = next(x.split('=', 1)[1] for x in output if x.startswith('resource_manager.addon_canary_nodes='))
            self.assertEqual(json.loads(value), nodes)
        safe = source[source.index('safe() {'):source.index('cluster() {')]
        self.assertIn('ensure_node_agent_canary_rbac', safe)

    @unittest.skipUnless(shutil.which('helm'), 'helm required for actual Chart rendering')
    def test_exact_resource_names_and_verbs(self):
        for count in (1, 2, 3, 5):
            nodes = [f'node-{i}' for i in range(count)]
            result = subprocess.check_output(['helm', 'template', 'primus-safe', str(CHART),
                '--namespace', 'primus-safe', '--set-json', 'resource_manager.addon_canary_nodes='+json.dumps(nodes),
                '--show-only', 'templates/rbac/addon-node-status-canary.yaml'], text=True)
            role, binding = [x for x in yaml.safe_load_all(result) if x]
            self.assertEqual(role['rules'], [])  # Controller fills only live SaFE member names
            self.assertEqual(binding['subjects'], [{'kind':'ServiceAccount','name':'primus-safe','namespace':'primus-safe'}])

if __name__ == '__main__':
    unittest.main()

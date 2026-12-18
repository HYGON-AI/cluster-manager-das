#!/usr/bin/env python3

import json
import os
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
HAS_BASH_AND_JQ = bool(shutil.which("bash") and shutil.which("jq"))


@unittest.skipUnless(HAS_BASH_AND_JQ, "bash and jq are required")
class DeployJsonContractTest(unittest.TestCase):
    def make_fake_kubectl(self, directory: Path, body: str) -> None:
        executable = directory / "kubectl"
        executable.write_text("#!/usr/bin/env bash\nset -Eeuo pipefail\n" + body, encoding="utf-8")
        executable.chmod(0o755)

    def run_bash(self, script: str, fake_bin: Path, **extra_env: str) -> subprocess.CompletedProcess:
        env = os.environ.copy()
        env["PATH"] = f"{fake_bin}{os.pathsep}{env.get('PATH', '')}"
        env.pop("HOST_STATE_ROOT", None)
        env.update(extra_env)
        return subprocess.run(
            ["bash", "-c", script],
            cwd=ROOT,
            env=env,
            text=True,
            capture_output=True,
            check=False,
        )

    def test_feishu_webhook_without_optional_token_is_nounset_safe(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            webhook = temp / "webhook.env"
            webhook.write_text(
                "WEBHOOK_URL=https://open.feishu.cn/open-apis/bot/v2/hook/redacted\n"
                "WEBHOOK_PROVIDER=feishu\n",
                encoding="utf-8",
            )
            webhook.chmod(0o600)
            command = textwrap.dedent(
                f'''
                set -Eeuo pipefail
                source {json.dumps(str(ROOT / "deploy/standalone/lib/common.sh"))}
                validate_webhook_env {json.dumps(str(webhook))} required
                [[ "${{WEBHOOK_TOKEN+x}}" == x ]]
                [[ -z "${{WEBHOOK_TOKEN}}" ]]
                '''
            )
            result = self.run_bash(command, temp)
            self.assertEqual(0, result.returncode, result.stderr)

    def test_mode_lock_accepts_complete_node_patch_response(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    case "${1:-} ${2:-}" in
                      "get node")
                        printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"1","annotations":{}}}'
                        ;;
                      "patch node")
                        if [[ "${FAKE_PATCH_MODE:-complete}" == missing ]]; then
                          printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"2","annotations":{"lock/a":"value-a"}}}'
                        else
                          printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"2","annotations":{"lock/a":"value-a","lock/b":"value-b"}}}'
                        fi
                        ;;
                      *)
                        printf 'unexpected kubectl invocation: %s\n' "$*" >&2
                        exit 90
                        ;;
                    esac
                    '''
                ),
            )
            journal = temp / "attempt.jsonl"
            command = textwrap.dedent(
                f'''
                set -Eeuo pipefail
                source {json.dumps(str(ROOT / "deploy/lib/mode-lock.sh"))}
                MODE_LOCK_ATTEMPT_ID=attempt-a
                MODE_LOCK_JOURNAL={json.dumps(str(journal))}
                export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
                planned='{{"lock/a":"value-a","lock/b":"value-b"}}'
                mode_lock_cas_set_annotations node-a "$planned" anchor
                jq -e '.[-1].phase=="applied" and .[-1].result=="created"' < <(jq -s . "$MODE_LOCK_JOURNAL")
                '''
            )
            result = self.run_bash(command, temp)
            self.assertEqual(0, result.returncode, result.stderr)
            self.assertNotIn('Cannot index string with string "metadata"', result.stderr)

    def test_mode_lock_rejects_patch_response_missing_planned_key(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    case "${1:-} ${2:-}" in
                      "get node")
                        printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"1","annotations":{}}}'
                        ;;
                      "patch node")
                        printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"2","annotations":{"lock/a":"value-a"}}}'
                        ;;
                      *) exit 90 ;;
                    esac
                    '''
                ),
            )
            journal = temp / "attempt.jsonl"
            command = textwrap.dedent(
                f'''
                set -Eeuo pipefail
                source {json.dumps(str(ROOT / "deploy/lib/mode-lock.sh"))}
                MODE_LOCK_ATTEMPT_ID=attempt-b
                MODE_LOCK_JOURNAL={json.dumps(str(journal))}
                export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
                planned='{{"lock/a":"value-a","lock/b":"value-b"}}'
                if mode_lock_cas_set_annotations node-a "$planned" anchor; then exit 91; fi
                jq -e '.[-1].phase=="outcome-unknown" and .[-1].result=="invalid-api-response"' < <(jq -s . "$MODE_LOCK_JOURNAL")
                '''
            )
            result = self.run_bash(command, temp)
            self.assertEqual(0, result.returncode, result.stderr)

    def test_mode_lock_retries_only_after_exact_prior_on_resource_version_churn(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            counter = temp / "patch-count"
            counter.write_text("0", encoding="utf-8")
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    count=$(cat "$FAKE_PATCH_COUNT")
                    case "${1:-} ${2:-}" in
                      "get node")
                        if [[ "$count" == 0 ]]; then rv=1; else rv=2; fi
                        printf '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"%s","annotations":{}}}\n' "$rv"
                        ;;
                      "patch node")
                        patch=''
                        while (($#)); do
                          if [[ "$1" == -p ]]; then patch=$2; break; fi
                          shift
                        done
                        if [[ "$count" == 0 ]]; then
                          printf '1' > "$FAKE_PATCH_COUNT"
                          printf 'resourceVersion test failed\n' >&2
                          exit 1
                        fi
                        jq -e '.[0].op=="test" and .[0].path=="/metadata/resourceVersion" and .[0].value=="2"' <<< "$patch" >/dev/null
                        printf '%s\n' '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"3","annotations":{"lock/a":"value-a","lock/b":"value-b"}}}'
                        ;;
                      *) exit 90 ;;
                    esac
                    '''
                ),
            )
            journal = temp / "attempt.jsonl"
            command = textwrap.dedent(
                f'''
                set -Eeuo pipefail
                source {json.dumps(str(ROOT / "deploy/lib/mode-lock.sh"))}
                MODE_LOCK_ATTEMPT_ID=attempt-rv-retry
                MODE_LOCK_JOURNAL={json.dumps(str(journal))}
                export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
                planned='{{"lock/a":"value-a","lock/b":"value-b"}}'
                mode_lock_cas_set_annotations node-a "$planned" anchor
                [[ $(cat "$FAKE_PATCH_COUNT") == 1 ]]
                jq -e '.[-1].phase=="applied" and .[-1].result=="created"' < <(jq -s . "$MODE_LOCK_JOURNAL")
                '''
            )
            result = self.run_bash(command, temp, FAKE_PATCH_COUNT=str(counter))
            self.assertEqual(0, result.returncode, result.stderr)

    def test_mode_lock_never_retries_after_target_annotation_conflict(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            counter = temp / "patch-count"
            counter.write_text("0", encoding="utf-8")
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    count=$(cat "$FAKE_PATCH_COUNT")
                    case "${1:-} ${2:-}" in
                      "get node")
                        if [[ "$count" == 0 ]]; then
                          annotations='{}'; rv=1
                        else
                          annotations='{"lock/a":"foreign"}'; rv=2
                        fi
                        printf '{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"%s","annotations":%s}}\n' "$rv" "$annotations"
                        ;;
                      "patch node")
                        printf '%s' "$((count+1))" > "$FAKE_PATCH_COUNT"
                        exit 1
                        ;;
                      *) exit 90 ;;
                    esac
                    '''
                ),
            )
            journal = temp / "attempt.jsonl"
            command = textwrap.dedent(
                f'''
                set -Eeuo pipefail
                source {json.dumps(str(ROOT / "deploy/lib/mode-lock.sh"))}
                MODE_LOCK_ATTEMPT_ID=attempt-conflict
                MODE_LOCK_JOURNAL={json.dumps(str(journal))}
                export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
                planned='{{"lock/a":"value-a","lock/b":"value-b"}}'
                if mode_lock_cas_set_annotations node-a "$planned" anchor; then exit 91; fi
                [[ $(cat "$FAKE_PATCH_COUNT") == 1 ]]
                jq -e '.[-1].phase=="outcome-unknown"' < <(jq -s . "$MODE_LOCK_JOURNAL")
                '''
            )
            result = self.run_bash(command, temp, FAKE_PATCH_COUNT=str(counter))
            self.assertEqual(0, result.returncode, result.stderr)

    def test_status_normalizes_empty_kubectl_outputs(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    case "${1:-} ${2:-} ${3:-}" in
                      "get namespace kube-system")
                        printf '%s\n' '{"apiVersion":"v1","kind":"Namespace","metadata":{"uid":"cluster-uid"}}'
                        ;;
                      "get nodes "*)
                        printf '%s\n' '{"apiVersion":"v1","kind":"List","items":[{"metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"1","annotations":{}},"spec":{},"status":{"conditions":[]}}]}'
                        ;;
                      "get daemonset primus-safe-node-agent"|"get pods -n")
                        ;;
                      "config current-context ")
                        printf '%s\n' 'test-context'
                        ;;
                      *)
                        printf 'unexpected kubectl invocation: %s\n' "$*" >&2
                        exit 90
                        ;;
                    esac
                    '''
                ),
            )
            env_file = temp / "node-agent.env"
            env_file.write_text("NAMESPACE=primus-safe\n", encoding="utf-8")
            status = ROOT / "deploy/standalone/status.sh"
            result = self.run_bash(
                f"bash {json.dumps(str(status))} --env {json.dumps(str(env_file))}",
                temp,
            )
            self.assertEqual(0, result.returncode, result.stderr)
            report = json.loads(result.stdout)
            self.assertIsNone(report["daemonSet"])
            self.assertEqual([], report["pods"])
            self.assertEqual([], report["anchor"])
            self.assertEqual([], report["localFences"])

    def test_status_separates_pending_state_and_reports_unsafe_paths_unreadable(self):
        with tempfile.TemporaryDirectory() as temporary:
            temp = Path(temporary)
            self.make_fake_kubectl(
                temp,
                textwrap.dedent(
                    r'''
                    case "${1:-} ${2:-} ${3:-}" in
                      "get namespace kube-system")
                        printf '%s\n' '{"apiVersion":"v1","kind":"Namespace","metadata":{"uid":"cluster-uid"}}'
                        ;;
                      "get nodes "*)
                        printf '%s\n' '{"apiVersion":"v1","kind":"List","items":[{"metadata":{"name":"node-a","uid":"uid-a","resourceVersion":"1","annotations":{}},"spec":{},"status":{"conditions":[]}}]}'
                        ;;
                      "get daemonset primus-safe-node-agent")
                        ;;
                      "get pods -n")
                        ;;
                      "config current-context ")
                        printf '%s\n' 'test-context'
                        ;;
                      *)
                        printf 'unexpected kubectl invocation: %s\n' "$*" >&2
                        exit 90
                        ;;
                    esac
                    '''
                ),
            )
            state_root = temp / "state"
            node = state_root / "node-a"
            observations = node / "pending-observation"
            observations.mkdir(parents=True)
            (node / "execution-errors.jsonl").write_text('{"monitorId":"124"}\n', encoding="utf-8")
            (observations / "transition.json").write_text('{}\n', encoding="utf-8")
            private_target = temp / "private"
            private_target.write_text('{}\n', encoding="utf-8")
            try:
                (node / "state-transition.wal").symlink_to(private_target)
                (node / "webhook-pending.json").symlink_to(private_target)
                linked_node_target = temp / "linked-node-target"
                linked_node_target.mkdir()
                (state_root / "node-link").symlink_to(linked_node_target, target_is_directory=True)
            except OSError as error:
                self.skipTest(f"symlinks unavailable: {error}")

            env_file = temp / "node-agent.env"
            env_file.write_text(
                f"NAMESPACE=primus-safe\nHOST_STATE_ROOT={state_root}\n",
                encoding="utf-8",
            )
            status = ROOT / "deploy/standalone/status.sh"
            result = self.run_bash(
                f"bash {json.dumps(str(status))} --env {json.dumps(str(env_file))}",
                temp,
            )
            self.assertEqual(0, result.returncode, result.stderr)
            self.assertIn(
                "node-a: execution-errors(current)=1 observation-pending=1 "
                "wal-bytes=unreadable webhook-outbox=0 dead-letter=0 "
                "webhook-pending=unreadable",
                result.stdout,
            )
            self.assertIn(
                "node-link: execution-errors(current)=unreadable "
                "observation-pending=unreadable wal-bytes=unreadable "
                "webhook-outbox=unreadable dead-letter=unreadable "
                "webhook-pending=unreadable",
                result.stdout,
            )

    def test_installer_makes_complete_node_state_readable_without_recursive_chmod(self):
        run_script = (ROOT / "installer/run.sh").read_text(encoding="utf-8")
        self.assertIn('declare -a readable_state_dirs=("${NODE_STATE_PATH}")', run_script)
        self.assertIn('find -P "${NODE_STATE_PATH}" -mindepth 1 -print0', run_script)
        self.assertIn('chmod 0755 -- "${candidate}"', run_script)
        self.assertIn('chmod 0644 -- "${candidate}"', run_script)
        self.assertIn('hard-linked state file is unsafe', run_script)
        self.assertIn('refusing symbolic link in state tree', run_script)
        self.assertIn('state directory must not be group/other-writable', run_script)
        self.assertNotIn("chmod -R", run_script)


if __name__ == "__main__":
    unittest.main()

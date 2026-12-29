"""Execute the installer's real sample gate with simulated monitor responses."""
from pathlib import Path
import subprocess
import tempfile
import unittest


class FirstSampleGate(unittest.TestCase):
    def run_gate(self, fail_count):
        source = (Path(__file__).resolve().parents[1] / 'deploy/integrated/install.sh').read_text()
        start = source.index('  local pods_file', source.index('verify_agent_rollout()'))
        end = source.index('\n}\n', start)
        body = source[start:end]
        with tempfile.TemporaryDirectory() as directory:
            script = r'''
set -euo pipefail
JOURNAL_DIR=$1
FAIL_COUNT=$2
STATE_ROOT=unused; FROZEN_TARGETS='["node09"]'; MODULE_DIR=unused; CONFIG_REVISION=test
NAMESPACE=primus-safe; RESOURCE_NAME=primus-safe-node-agent
pods='{"items":[]}'
log() { printf '%s\n' "$*"; }
die() { printf '%s\n' "$*" >&2; exit 1; }
kubectl() { printf '%s\n' "$pods"; }
python3() {
  n=0; [[ ! -f "$JOURNAL_DIR/count" ]] || read -r n < "$JOURNAL_DIR/count"
  n=$((n+1)); echo "$n" > "$JOURNAL_DIR/count"
  ((n > FAIL_COUNT)) || return 1
  printf '%s\n' '{"sampleSha256":"verified-first-sample"}'
}
sleep() { echo "$1" >> "$JOURNAL_DIR/sleeps"; SECONDS=$((SECONDS+500)); }
verify_gate() {
''' + body + '\n}\nverify_gate\n'
            result = subprocess.run(['bash', '-c', script, 'test', directory, str(fail_count)],
                                    capture_output=True, text=True, timeout=10)
            p = Path(directory)
            calls = int((p / 'count').read_text())
            sleeps = (p / 'sleeps').read_text().splitlines() if (p / 'sleeps').exists() else []
            return result, calls, sleeps

    def test_first_success_finishes_without_second_sample_or_sleep(self):
        result, calls, sleeps = self.run_gate(0)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, 1)
        self.assertEqual(sleeps, [])
        self.assertIn('verified-first-sample', result.stdout)

    def test_first_sample_still_waits_for_fresh_results(self):
        result, calls, sleeps = self.run_gate(1)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, 2)
        self.assertEqual(sleeps, ['10'])

    def test_missing_first_sample_still_fails(self):
        result, calls, sleeps = self.run_gate(99)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('timed out waiting for every enabled monitor', result.stderr)
        self.assertLess(calls, 5)


if __name__ == '__main__':
    unittest.main()


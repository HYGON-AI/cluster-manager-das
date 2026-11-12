"""Offline shell regressions; no SSH, runtime imports, or cluster writes."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / 'install.sh'


class ImageOptInTests(unittest.TestCase):
    def shell(self, body, directory=None):
        with tempfile.TemporaryDirectory() as tmp:
            functions = Path(tmp) / 'functions.sh'
            functions.write_text(SCRIPT.read_text().rsplit('\npreflight\n', 1)[0])
            env = os.environ.copy()
            env.pop('IMAGE_ARCHIVE_DIR', None)
            if directory is not None:
                env['IMAGE_ARCHIVE_DIR'] = directory
            return subprocess.run(['bash', '-c', 'functions=$1; shift; source "$functions"\n' + body,
                                   'test', str(functions)], env=env, capture_output=True, text=True)

    def test_unset_uses_site_archive_directory(self):
        q = self.shell('[[ "$IMAGE_ARCHIVE_DIR" == /public/home/zhaoyu/zhougf/safe-images ]]')
        self.assertEqual(q.returncode, 0, q.stderr)

    def test_explicit_empty_skips_every_image_entrypoint_even_with_stale_archives(self):
        q = self.shell('''
[[ -z "$IMAGE_ARCHIVE_DIR" && -z "$KUBERAY_IMAGE_ARCHIVE" ]]
remote() { echo 'UNEXPECTED runtime access' >&2; return 88; }
h() { echo 'UNEXPECTED image rendering' >&2; return 88; }
IMAGE_HELPER=/missing/helper.py
RENDERER=/missing/renderer.py
IMAGE_ARCHIVES=(/missing/archive.tar)
prepare_image_archives
[[ ${#IMAGE_ARCHIVES[@]} == 0 ]]
operator_archive /missing/operator.tar
verify_image_refs missing:v1
verify_manifest_images 'unparseable manifest'
prepare_image_plan
image_action missing-node check
image_action missing-node load
images
''', '')
        self.assertEqual(q.returncode, 0, q.stderr)
        self.assertIn('Skipping image phase', q.stdout)

    def test_configured_missing_directory_stops(self):
        q = self.shell('prepare_image_archives', '/definitely-missing-saFE-image-dir')
        self.assertNotEqual(q.returncode, 0)
        self.assertIn('IMAGE_ARCHIVE_DIR is unreadable', q.stderr)

    def test_relative_directory_stops(self):
        q = self.shell('prepare_image_archives', 'relative')
        self.assertNotEqual(q.returncode, 0)
        self.assertIn('absolute IMAGE_ARCHIVE_DIR', q.stderr)

    def test_configured_directory_scans_only_top_level_image_archives(self):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            for name in ['a.tar', 'b.tar.gz', 'c.tgz', 'ignore.txt']:
                (d / name).touch()
            (d / 'nested').mkdir()
            (d / 'nested/hidden.tar').touch()
            q = self.shell('prepare_image_archives; printf "ARCHIVE=%s\\n" "${IMAGE_ARCHIVES[@]}"', tmp)
            self.assertEqual(q.returncode, 0, q.stderr)
            entries = [x.removeprefix('ARCHIVE=') for x in q.stdout.splitlines() if x.startswith('ARCHIVE=')]
            self.assertEqual(entries, [str(d / x) for x in ['a.tar', 'b.tar.gz', 'c.tgz']])

    def test_explicit_archive_list_is_preserved_when_enabled(self):
        with tempfile.TemporaryDirectory() as tmp:
            q = self.shell('IMAGE_ARCHIVES=(/site/selected.tar); prepare_image_archives; [[ ${IMAGE_ARCHIVES[*]} == /site/selected.tar ]]', tmp)
            self.assertEqual(q.returncode, 0, q.stderr)

    def test_operator_archive_is_checked_when_enabled(self):
        with tempfile.TemporaryDirectory() as tmp:
            q = self.shell('operator_archive /missing/operator.tar', tmp)
            self.assertNotEqual(q.returncode, 0)
            self.assertIn('Unreadable Operator image archive', q.stderr)

    def test_enabled_verification_and_import_still_reach_runtime(self):
        with tempfile.TemporaryDirectory() as tmp:
            q = self.shell('''
INSTALL_NODES=(node1)
NODE_RUNTIMES[node1]=docker
remote() { printf 'REMOTE %s\\n' "$*"; cat >/dev/null; }
verify_image_refs site/app:v1
IMAGE_PLAN='[]'
image_action node1 load
''', tmp)
            self.assertEqual(q.returncode, 0, q.stderr)
            self.assertIn('site/app:v1', q.stdout)
            self.assertIn(' load ', q.stdout)
            self.assertEqual(q.stdout.count('REMOTE '), 2)

    def test_shared_source_check_skips_runtime_tools_only_when_disabled(self):
        text = SCRIPT.read_text()
        marker = 'runtime=$1; endpoint=$2; docker=$3; ctr=$4; crictl=$5; manage_images=$6; shift 6'
        block = 'set -euo pipefail\n' + text.split(marker, 1)[1].split('\nREMOTE', 1)[0]
        block = 'set -euo pipefail\n' + marker + block.removeprefix('set -euo pipefail\n')
        with tempfile.TemporaryDirectory() as tmp:
            for enabled in ['false', 'true']:
                q = subprocess.run(['bash', '-c', block, 'test', 'containerd', '',
                                    '/missing/docker', '/missing/ctr', '/missing/crictl', enabled, tmp],
                                   capture_output=True, text=True)
                self.assertEqual(q.returncode == 0, enabled == 'false', q.stderr)
            q = subprocess.run(['bash', '-c', block, 'test', 'containerd', '',
                                '/missing/docker', '/missing/ctr', '/missing/crictl', 'false', '/missing/source'],
                               capture_output=True, text=True)
            self.assertNotEqual(q.returncode, 0)
            self.assertIn('Not shared/readable', q.stderr)


if __name__ == '__main__':
    unittest.main()


import importlib.util
import io
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("state_snapshot_guard", ROOT / "hack" / "state_snapshot_guard.py")
assert SPEC and SPEC.loader
GUARD = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = GUARD
SPEC.loader.exec_module(GUARD)


class StateSnapshotGuardTests(unittest.TestCase):
    def make_tar(self, root: Path, members):
        archive = root / "state.tar"
        with tarfile.open(archive, "w") as bundle:
            for name, kind, payload in members:
                info = tarfile.TarInfo(name)
                if kind == "dir":
                    info.type = tarfile.DIRTYPE
                    info.size = 0
                    bundle.addfile(info)
                elif kind == "file":
                    info.size = len(payload)
                    bundle.addfile(info, io.BytesIO(payload))
                elif kind == "symlink":
                    info.type = tarfile.SYMTYPE
                    info.linkname = payload.decode()
                    bundle.addfile(info)
        return archive

    def test_extracts_only_expected_state_subset(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            archive = self.make_tar(root, [
                ("./m09r2n10", "dir", b""),
                ("./m09r2n10/fsm", "dir", b""),
                ("./m09r2n10/fsm/124.json", "file", b'{"monitorId":"124"}'),
                ("./m09r2n10/pending-observation", "dir", b""),
                ("./m09r2n10/pending-observation/124.json", "file", b"{}"),
                ("./m09r2n10/state-transition.wal", "file", b"{}\n"),
            ])
            destination = root / "out"
            destination.mkdir()
            GUARD.extract(archive, destination)
            self.assertEqual((destination / "m09r2n10/fsm/124.json").read_bytes(), b'{"monitorId":"124"}')
            self.assertEqual((destination / "m09r2n10/state-transition.wal").read_bytes(), b"{}\n")

    def test_rejects_links_traversal_duplicates_and_unrelated_content(self):
        cases = [
            [("./node/fsm/bad.json", "symlink", b"/etc/shadow")],
            [("../escape", "file", b"x")],
            [("./node/fsm/1.json", "file", b"a"), ("./node/fsm/1.json", "file", b"b")],
            [("./node/webhook-pending.json", "file", b"{}")],
            [("./node/fsm/nested/1.json", "file", b"{}")],
        ]
        for members in cases:
            with self.subTest(members=members), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                archive = self.make_tar(root, members)
                destination = root / "out"
                destination.mkdir()
                with self.assertRaises(GUARD.SnapshotError):
                    GUARD.extract(archive, destination)

    def test_rejects_nonempty_destination(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            archive = self.make_tar(root, [("./node", "dir", b"")])
            destination = root / "out"
            destination.mkdir()
            (destination / "existing").write_text("x")
            with self.assertRaises(GUARD.SnapshotError):
                GUARD.extract(archive, destination)


if __name__ == "__main__":
    unittest.main()

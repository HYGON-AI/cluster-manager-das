#!/usr/bin/env python3

import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("config_state_migration", ROOT / "hack" / "config_state_migration.py")
assert SPEC and SPEC.loader
MIGRATION = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = MIGRATION
SPEC.loader.exec_module(MIGRATION)


class ConfigStateMigrationTest(unittest.TestCase):
    def make_fsm(self, root: Path, *, active=False, streak=2, generation="old") -> Path:
        path = root / "node-1" / "fsm" / "001.json"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps({
            "schemaVersion": 1, "monitorId": "001", "active": active,
            "streak": streak, "generation": generation,
        }), encoding="utf-8")
        return path

    def test_apply_archives_then_resets_and_is_idempotent(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            state = root / "state"; state.mkdir()
            archive = root / "archive"
            fsm = self.make_fsm(state)
            plan, sources = MIGRATION.build_plan(
                state, transition_id="tx", old_revision="old", new_revision="new",
                destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
            )
            result = MIGRATION.apply_plan(state, archive, plan, sources)
            self.assertEqual("applied", result["phase"])
            self.assertEqual(0, json.loads(fsm.read_text())["streak"])
            self.assertEqual("new", json.loads(fsm.read_text())["generation"])
            plan2, sources2 = MIGRATION.build_plan(
                state, transition_id="tx", old_revision="old", new_revision="new",
                destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
            )
            self.assertEqual(result, MIGRATION.apply_plan(state, archive, plan2, sources2))

    def test_active_fsm_and_unfinished_wal_block(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = Path(temporary).resolve()
            self.make_fsm(state, active=True)
            with self.assertRaises(MIGRATION.MigrationError):
                MIGRATION.build_plan(
                    state, transition_id="tx", old_revision="old", new_revision="new",
                    destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
                )
            self.make_fsm(state, active=False)
            wal = state / "node-1" / "state-transition.wal"
            wal.write_text(json.dumps({
                "transitionId": "w1", "monitorId": "001", "phase": "prepared",
                "notificationRequired": False,
            }) + "\n", encoding="utf-8")
            with self.assertRaises(MIGRATION.MigrationError):
                MIGRATION.build_plan(
                    state, transition_id="tx", old_revision="old", new_revision="new",
                    destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
                )

    def test_retired_id_is_archived_then_removed(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            state = root / "state"; state.mkdir()
            archive = root / "archive"
            fsm = self.make_fsm(state, streak=0)
            plan, sources = MIGRATION.build_plan(
                state, transition_id="tx", old_revision="old", new_revision="new",
                destructive_ids={"001"}, configured_ids={"001"}, retained_ids=set(),
            )
            MIGRATION.apply_plan(state, archive, plan, sources)
            self.assertFalse(fsm.exists())
            self.assertTrue((archive / "fsm" / "node-1" / "001.json").is_file())

    def test_pending_current_successor_blocks_plan_and_apply_resume(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            state = root / "state"; state.mkdir()
            archive = root / "archive"
            self.make_fsm(state)
            plan, sources = MIGRATION.build_plan(
                state, transition_id="tx", old_revision="old", new_revision="new",
                destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
            )
            pending = state / "node-1" / "pending-observation"
            pending.mkdir()
            (pending / "001.json").write_text(json.dumps({
                "current": {"monitorId": "001", "intentId": "current-intent", "generation": "old"},
                "successor": {"monitorId": "001", "intentId": "successor-intent", "generation": "old"},
            }), encoding="utf-8")
            with self.assertRaisesRegex(MIGRATION.MigrationError, "pending-observation") as caught:
                MIGRATION.apply_plan(state, archive, plan, sources)
            message = str(caught.exception)
            self.assertIn("current-intent", message)
            self.assertIn("successor-intent", message)
            with self.assertRaisesRegex(MIGRATION.MigrationError, "pending-observation"):
                MIGRATION.build_plan(
                    state, transition_id="tx", old_revision="old", new_revision="new",
                    destructive_ids={"001"}, configured_ids={"001"}, retained_ids={"001"},
                )


if __name__ == "__main__":
    unittest.main()

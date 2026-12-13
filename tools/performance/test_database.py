import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch
from database import Database, private_json


class PrivateWorkspace(unittest.TestCase):
    def test_prepare_installs_trigrams_before_restore_and_vacuums_before_measurements(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            dump = root / "synthetic.dump"
            dump.write_bytes(b"synthetic archive")
            db = Database.__new__(Database)
            db.root, db.data, db.command = root, root / "pg", Mock()
            with patch("database.shutil.disk_usage", return_value=Mock(free=16 * 1024**3)):
                db.prepare(dump)
            commands = db.command.call_args_list
            self.assertEqual([call.args[0][0] for call in commands], ["createdb", "psql", "pg_restore", "psql"])
            self.assertIn("CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public", commands[1].args[0])
            self.assertIn("VACUUM (ANALYZE)", commands[-1].args[0])
            for call in commands[1:]:
                self.assertEqual(call.kwargs["name"], "performance_snapshot")

    def test_private_writes_are_atomic_and_preserve_previous_data_on_error(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "baseline.json"
            private_json(path, {"version": 1})
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            with self.assertRaises(TypeError):
                private_json(path, {"invalid": object()})
            self.assertEqual(json.loads(path.read_text()), {"version": 1})
            self.assertEqual(list(Path(directory).iterdir()), [path])

    def test_unowned_directories_are_not_modified(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / "existing").write_text("retained")
            root.chmod(0o755)
            with self.assertRaisesRegex(ValueError, "unowned"):
                Database(root)
            self.assertEqual(root.stat().st_mode & 0o777, 0o755)
            self.assertEqual((root / "existing").read_text(), "retained")

    def test_owner_mismatch_is_rejected_before_database_commands(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            private_json(root / "owner.json", {"root": str(root), "uid": os.getuid() + 1})
            with self.assertRaisesRegex(ValueError, "owner mismatch"):
                Database(root)

    def test_symlink_workspace_is_not_followed(self):
        with tempfile.TemporaryDirectory() as directory:
            parent = Path(directory).resolve()
            target = parent / "target"
            target.mkdir()
            link = parent / "link"
            link.symlink_to(target, target_is_directory=True)
            with self.assertRaisesRegex(ValueError, "symbolic link"):
                Database(link)
            self.assertEqual(list(target.iterdir()), [])


if __name__ == "__main__":
    unittest.main()

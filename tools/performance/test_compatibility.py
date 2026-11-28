import tempfile
import unittest
from pathlib import Path

from compatibility import default_workspace


class WorkspacePathTests(unittest.TestCase):
    def test_workspace_uses_the_application_name(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.assertEqual(default_workspace(root), root / ".aiosources/performance")


if __name__ == "__main__":
    unittest.main()

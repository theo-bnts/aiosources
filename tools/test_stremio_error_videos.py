import json
from pathlib import Path
import unittest


class StremioErrorVideosTest(unittest.TestCase):
    repo_root = Path(__file__).resolve().parent.parent
    manifest_path = Path(__file__).with_name("stremio-error-videos.json")
    videos_dir = repo_root / "internal" / "aiosource" / "errorvideos"

    def test_manifest_and_embedded_mp4_assets_match_one_to_one(self):
        manifest = json.loads(self.manifest_path.read_text(encoding="utf-8"))
        self.assertIsInstance(manifest, list)
        self.assertGreater(len(manifest), 0)

        slugs = []
        for entry in manifest:
            slug = entry.get("slug", "")
            self.assertRegex(slug, r"^[a-z0-9_]+$")
            self.assertIn(entry.get("tone"), ("danger", "warning", "info"))
            self.assertTrue(entry.get("badge"))
            self.assertEqual(len(entry.get("headline", [])), 2)
            self.assertTrue(entry.get("subtitle"))
            self.assertEqual(len(entry.get("steps", [])), 3)
            slugs.append(slug)

        self.assertEqual(len(slugs), len(set(slugs)), "duplicate slugs in manifest")

        actual_files = sorted(p.name for p in self.videos_dir.iterdir() if p.is_file())
        expected_files = sorted(f"{slug}.mp4" for slug in slugs)
        self.assertEqual(actual_files, expected_files)

        for slug in slugs:
            video = self.videos_dir / f"{slug}.mp4"
            raw = video.read_bytes()
            self.assertGreaterEqual(len(raw), 4 * 1024, f"{video.name} unexpectedly small")
            self.assertLessEqual(len(raw), 200 * 1024, f"{video.name} unexpectedly large")
            self.assertEqual(raw[4:8], b"ftyp", f"{video.name} missing ISO MP4 ftyp header")


if __name__ == "__main__":
    unittest.main()

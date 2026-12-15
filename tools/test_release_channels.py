import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from release_channels import images, promotion, verify_image


class ReleaseChannelsTest(unittest.TestCase):
    repository = "Example/AIOSources"
    revision = "a" * 40

    def event(self):
        return {
            "repository": {"full_name": self.repository},
            "release": {"tag_name": "v2.8.0", "draft": False, "prerelease": False},
        }

    def configs(self):
        return {
            "linux/" + arch: {
                "os": "linux",
                "architecture": arch,
                "config": {"Labels": {
                    "org.opencontainers.image.revision": self.revision,
                    "org.opencontainers.image.source": "https://github.com/" + self.repository,
                }},
            }
            for arch in ("amd64", "arm64")
        }

    def test_build_uses_only_the_full_commit_as_its_initial_tag(self):
        self.assertEqual(images(self.repository, self.revision), {
            "ghcr": "ghcr.io/example/aiosources",
            "commit_image": "ghcr.io/example/aiosources:" + self.revision,
        })

    def test_release_uses_tagged_commit_even_if_preview_or_notes_change(self):
        event = self.event()
        event["release"]["target_commitish"] = "main"
        expected = {**images(self.repository, self.revision), "tag": "2.8.0"}
        for tag in ("v2.8.0", "2.8.0"):
            event["release"]["tag_name"] = tag
            self.assertEqual(promotion(event, self.revision), expected)
            for body in (None, "", "## Notes", '<!-- AIOSources image {"digest":"wrong"} -->'):
                event["release"]["body"] = body
                self.assertEqual(promotion(event, self.revision), expected)

    def test_rejects_preview_draft_and_invalid_version_tags(self):
        for key, value in [
            ("prerelease", True), ("draft", True), ("draft", None),
            ("tag_name", "preview"), ("tag_name", "latest"), ("tag_name", "stable"),
            ("tag_name", self.revision), ("tag_name", "v2.8.0-rc.1"),
            ("tag_name", "v2.8.0\nother=value"), ("tag_name", 12),
        ]:
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                event = self.event()
                event["release"][key] = value
                promotion(event, self.revision)
        for event in (None, [], {"release": []}, {}, {"release": self.event()["release"]}):
            with self.assertRaises(ValueError):
                promotion(event, self.revision)

    def test_image_names_cannot_inject_another_registry_or_step_output(self):
        for repo in ("../example", "example/image\nother=value", "example/image:tag",
                     "example/image/extra", "one", None, []):
            with self.assertRaises(ValueError):
                images(repo, self.revision)
        for revision in (None, "main", self.revision[:12], self.revision + "\ntag=latest"):
            with self.assertRaises(ValueError):
                images(self.repository, revision)

    def test_requires_both_linux_architectures(self):
        verify_image(self.configs(), self.repository, self.revision)
        for data in (None, [], {}, {"linux/arm64": self.configs()["linux/arm64"]},
                     {**self.configs(), "linux/386": {}}):
            with self.assertRaises(ValueError):
                verify_image(data, self.repository, self.revision)

    def test_checks_every_platform_and_its_source_and_revision(self):
        for platform in self.configs():
            for field, value in (("architecture", "wrong"), ("os", "windows"), ("config", None)):
                with self.subTest(platform=platform, field=field), self.assertRaises(ValueError):
                    data = self.configs()
                    data[platform][field] = value
                    verify_image(data, self.repository, self.revision)
            for field in ("org.opencontainers.image.revision", "org.opencontainers.image.source"):
                with self.subTest(platform=platform, label=field), self.assertRaises(ValueError):
                    data = self.configs()
                    data[platform]["config"]["Labels"][field] = "b" * 40
                    verify_image(data, self.repository, self.revision)

    def test_workflow_commands_need_no_release_body_or_notes_file(self):
        script = Path(__file__).with_name("release_channels.py")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            output, event, image = root / "output", root / "event.json", root / "image.json"
            event.write_text(json.dumps(self.event()))
            image.write_text(json.dumps(self.configs()))

            def run(command, *args):
                subprocess.run([sys.executable, script, command, "--revision", self.revision, *args], check=True)

            run("images", "--repository", self.repository, "--output", output)
            self.assertEqual(dict(line.split("=", 1) for line in output.read_text().splitlines()),
                             images(self.repository, self.revision))
            output.unlink()
            run("promotion", "--event", event, "--output", output)
            self.assertEqual(dict(line.split("=", 1) for line in output.read_text().splitlines()),
                             promotion(self.event(), self.revision))
            run("verify", "--repository", self.repository, "--image", image)


if __name__ == "__main__":
    unittest.main()

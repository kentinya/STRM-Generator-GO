import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
import check_repository


class RepositoryChecks(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name) / "repo"
        files = {
            ".go-version": "1.27.2\n",
            "go.mod": "module test-fixture\n\ngo 1.27.2\n",
            "README.md": "[architecture](docs/architecture.md#overview)\n",
            "docs/architecture.md": "# Overview\n",
        }
        self.spec = self.root / "dev/environment-spec.json"
        files["dev/environment-spec.json"] = json.dumps(
            {"go": {"version": "1.27.2"}, "required_files": [*files, "dev/environment-spec.json"]}
        )
        for name, contents in files.items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(contents)

    def test_no_git_history_or_workflow_state_required(self):
        (self.root / "TASK.md").write_text("# Work log\n")
        self.assertIn("PASS", check_repository.validate(self.root))

    def test_missing_required_file(self):
        (self.root / "docs/architecture.md").unlink()
        with self.assertRaisesRegex(ValueError, "Required file"):
            check_repository.validate(self.root)

    def test_symlink_is_not_a_required_file(self):
        path = self.root / "docs/architecture.md"
        path.unlink()
        path.symlink_to("../README.md")
        with self.assertRaisesRegex(ValueError, "Required file"):
            check_repository.validate(self.root)

    def test_duplicate_required_file(self):
        spec = json.loads(self.spec.read_text())
        spec["required_files"].append("README.md")
        self.spec.write_text(json.dumps(spec))
        with self.assertRaisesRegex(ValueError, "Duplicate required file"):
            check_repository.validate(self.root)

    def test_mismatched_go_versions(self):
        for name, contents, diagnostic in (
            (".go-version", "1.0.0\n", "Go SDK pin mismatch"),
            ("go.mod", "module test-fixture\n\ngo 1.0.0\n", "go.mod version mismatch"),
        ):
            with self.subTest(name=name):
                path = self.root / name
                old = path.read_text()
                path.write_text(contents)
                with self.assertRaisesRegex(ValueError, diagnostic):
                    check_repository.validate(self.root)
                path.write_text(old)

    def test_broken_or_escaping_markdown_link(self):
        (self.root.parent / "outside.md").write_text("# Outside\n")
        for target in ("docs/nonexistent.md", "../outside.md", "%2e%2e/outside.md"):
            with self.subTest(target=target):
                (self.root / "README.md").write_text(f"[link]({target})\n")
                with self.assertRaisesRegex(ValueError, "Markdown link"):
                    check_repository.validate(self.root)

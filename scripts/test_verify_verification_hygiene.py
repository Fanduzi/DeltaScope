#!/usr/bin/env python3
"""Contract tests for the verification evidence hygiene gate."""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


REPO_ROOT = Path(__file__).resolve().parents[1]
CHECKER = REPO_ROOT / "scripts" / "verify_verification_hygiene.py"


class VerificationHygieneTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.evidence = self.root / "docs" / "verification"
        self.evidence.mkdir(parents=True)

    def check(self):
        return subprocess.run(
            [sys.executable, str(CHECKER), "--root", str(self.root)],
            capture_output=True, text=True, check=False,
        )

    def assert_pass(self, result, count):
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f"verification-hygiene: PASS ({count:,} files, ", result.stdout)

    def assert_fail(self, result, *messages):
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        for message in messages:
            self.assertIn(message, result.stderr)

    def test_markdown_and_checksum_pass_without_git(self):
        case = self.evidence / "case"
        case.mkdir()
        (case / "summary.md").write_text("# Evidence\n", encoding="utf-8")
        (case / "evidence.sha256").write_text(f"{'a' * 64}  external.json\n", encoding="utf-8")
        self.assert_pass(self.check(), 2)

    def test_empty_evidence_directory_passes(self):
        self.assert_pass(self.check(), 0)

    def test_nested_git_directory_fails(self):
        git = self.evidence / ".git"
        git.mkdir()
        (git / "metadata").touch()
        self.assert_fail(self.check(), "docs/verification/.git: nested .git directories are not allowed")

    def test_disallowed_extensions_and_dotfiles_fail(self):
        names = ("case.json", "command.txt", "run.log", "stderr", "plan.sql", "dump.tar.gz", "README.MD", "evidence.SHA256", ".DS_Store", ".md")
        for name in names:
            (self.evidence / name).touch()
        self.assert_fail(self.check(), *(f"{name}: only .md and .sha256" for name in names))

    def test_raw_filenames_fail_case_insensitively_even_with_allowed_extensions(self):
        names = (
            "artifact.json",
            "case-artifact.json",
            "run.stdout.md",
            "upper.STDOUT.md",
            "run.stderr.sha256",
            "upper.STDERR.sha256",
            "golden-policy-test.yaml",
        )
        for name in names:
            (self.evidence / name).touch()
        self.assert_fail(self.check(), *(f"{name}: raw evidence filename" for name in names))

    def test_file_size_limit_is_inclusive(self):
        with (self.evidence / "summary.md").open("wb") as summary:
            summary.truncate(256 * 1024)
            self.assert_pass(self.check(), 1)
            summary.truncate(256 * 1024 + 1)
        self.assert_fail(self.check(), "summary.md: 262,145 bytes exceeds 256 KiB per file")

    def test_file_count_limit_is_inclusive(self):
        for index in range(1_000):
            (self.evidence / f"case-{index}.md").touch()
        self.assert_pass(self.check(), 1_000)
        (self.evidence / "extra.md").touch()
        self.assert_fail(self.check(), "1,001 files exceeds the 1,000-file limit")

    def test_total_size_limit_is_inclusive(self):
        for index in range(40):
            with (self.evidence / f"case-{index}.md").open("wb") as summary:
                summary.truncate(256 * 1024)
        self.assert_pass(self.check(), 40)
        (self.evidence / "extra.md").write_bytes(b"x")
        self.assert_fail(self.check(), "10,485,761 bytes exceeds the 10 MiB total limit")

    def test_missing_evidence_directory_fails(self):
        self.evidence.rmdir()
        self.assert_fail(self.check(), "cannot scan", "docs/verification")

    def test_symlinks_and_non_dir_evidence_root_fail(self):
        target = self.root / "artifact.json"
        target.touch()
        (self.evidence / "summary.md").symlink_to(target)
        (self.evidence / "outside").symlink_to(self.root, target_is_directory=True)
        (self.evidence / "broken.md").symlink_to(self.root / "does-not-exist")
        (self.evidence / "loop").symlink_to(self.evidence, target_is_directory=True)
        self.assert_fail(
            self.check(),
            "summary.md: only regular files",
            "outside: only regular files",
            "broken.md: only regular files",
            "loop: only regular files",
        )

        # docs/verification itself must be a real directory, not a file or symlink.
        for child in self.evidence.iterdir():
            child.unlink()
        self.evidence.rmdir()
        self.evidence.write_text("not a dir\n", encoding="utf-8")
        self.assert_fail(self.check(), "must be a directory")
        self.evidence.unlink()
        real_dir = self.root / "real_dir"
        real_dir.mkdir()
        self.evidence.symlink_to(real_dir, target_is_directory=True)
        self.assert_fail(self.check(), "must be a directory")

    def test_real_repository_passes_with_default_root(self):
        result = subprocess.run(
            [sys.executable, str(CHECKER)], cwd=REPO_ROOT,
            capture_output=True, text=True, check=False,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("verification-hygiene: PASS (", result.stdout)


if __name__ == "__main__":
    unittest.main()

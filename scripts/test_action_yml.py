#!/usr/bin/env python3
"""Hermetic contract tests for action.yml.

The tests never touch the external network: local release fixtures drive the
install step, a fake deltascope binary supplies audit results, and a loopback
HTTP server stands in for the GitHub comments API.
"""

from __future__ import annotations

import hashlib
import json
import os
import platform
import re
import shutil
import socket
import subprocess
import tarfile
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parent.parent
ACTION = ROOT / "action.yml"
MARKER = "<!-- deltascope-sql-audit-comment -->"
TOKEN = "test-token"

REQUIRED_INPUTS = {
    "version": "latest",
    "files": "migrations/*.sql",
    "dialect": "mysql",
    "preset": "",
    "target-version": "",
    "fail-on": "blocker",
    "config": "",
    "migration-format": "auto",
    "order": "independent",
    "sort": "lexical",
    "git-diff": "",
    "annotations": "true",
    "token": "${{ github.token }}",
}
REQUIRED_OUTPUTS = ("has-issues", "result")

FAKE_BINARY = '''#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path

args = sys.argv[1:]
fmt = args[args.index("--format") + 1]
fail_on = args[args.index("--fail-on") + 1]
samples = json.loads(Path(os.environ["FAKE_SAMPLE_PATH"]).read_text())
is_batch = "--order" in args or "--git-diff" in args
file = "__batch__" if is_batch and "__batch__" in samples else args[args.index("--file") + 1]
sample = samples[file]
with open(os.environ["FAKE_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps(args) + "\\n")

if fail_on not in ("none", "notice", "warning", "blocker"):
    print("invalid fail-on: private diagnostic", file=sys.stderr)
    raise SystemExit(2)

result = sample.get("report", sample)
if fmt == "json" and "exit_code" in sample:
    if result is not None:
        print(json.dumps(result))
    print(sample["stderr"], file=sys.stderr)
    raise SystemExit(sample["exit_code"])

findings = list(result.get("global_findings") or [])
for statement in (result.get("statements") or []):
    findings.extend(statement.get("findings") or [])

if fmt == "json":
    print(json.dumps(result))
    ranks = {"notice": 0, "warning": 1, "blocker": 2}
    threshold = {"none": None, "notice": 0, "warning": 1, "blocker": 2}[fail_on]
    worst = max((ranks[finding["level"]] for finding in findings), default=-1)
    has_gaps = any(statement.get("evidence_gaps") for statement in (result.get("statements") or []))
    if has_gaps:
        worst = max(worst, ranks["warning"])
    has_unsupported = bool(result.get("unsupported"))
    raise SystemExit(int(has_unsupported or (threshold is not None and worst >= threshold)))

if fmt == "github-actions":
    for statement in (result.get("statements") or []):
        target_file = statement.get("file") or file
        for finding in (statement.get("findings") or []):
            print("::error file=%s,line=%d,col=1,title=[%s] %s::%s" % (
                target_file, int(statement.get("line") or 1),
                finding["level"], finding["rule_id"], finding["message"]))
    for finding in (result.get("global_findings") or []):
        loc = finding.get("location") or {}
        target_file = loc.get("file") or file
        print("::error file=%s,line=1,col=1,title=[%s] %s::%s" % (
            target_file, finding["level"], finding["rule_id"], finding["message"]))
    raise SystemExit(0)

if fmt == "github-summary":
    print("## DeltaScope SQL Review")
    print()
    if not findings:
        print("No findings.")
        raise SystemExit(0)
    counts = result["summary"]
    print("Verdict: " + result["verdict"].upper())
    print()
    print("| Metric | Count |")
    print("| --- | ---: |")
    for key, label in (("statements", "Statements"), ("blockers", "Blockers"),
                       ("warnings", "Warnings"), ("notices", "Notices")):
        print("| %s | %s |" % (label, counts[key]))
    raise SystemExit(0)

raise SystemExit(2)
'''


def parse_action(text):
    inputs, outputs = {}, {}
    section = current = None
    for raw in text.splitlines():
        if raw in ("inputs:", "outputs:", "runs:"):
            section, current = raw[:-1], None
            continue
        if section not in ("inputs", "outputs"):
            continue
        entry = re.match(r"^  ([A-Za-z][\w-]*):\s*$", raw)
        if entry:
            current = entry.group(1)
            (inputs if section == "inputs" else outputs)[current] = {}
            continue
        field = re.match(r"^    ([a-z][\w-]*):\s*(.*)$", raw)
        if current and field:
            value = field.group(2).strip()
            if len(value) >= 2 and value[0] == value[-1] == "'":
                value = value[1:-1]
            (inputs if section == "inputs" else outputs)[current][field.group(1)] = value
    return inputs, outputs


def extract_run(text, step_id):
    lines = text.splitlines()
    start = next(i for i, line in enumerate(lines) if line.strip() == "id: " + step_id)
    run = next(i for i in range(start, len(lines)) if lines[i] == "      run: |")
    body = []
    for line in lines[run + 1:]:
        if line and len(line) - len(line.lstrip(" ")) < 8:
            break
        body.append(line[8:])
    return "\n".join(body).rstrip() + "\n"


def result(verdict, coverage, blockers, warnings, notices, findings):
    return {
        "verdict": verdict,
        "coverage": {"status": coverage},
        "summary": {"statements": 1, "blockers": blockers, "warnings": warnings, "notices": notices},
        "statements": [{
            "index": 0,
            "kind": "DML",
            "raw_sql": "DELETE FROM accounts WHERE id = 7",
            "findings": findings,
        }],
        "global_findings": [],
    }


SAMPLE = {
    "ok.sql": result("pass", "complete", 0, 0, 0, []),
    "blocked file.sql": result("reject", "complete", 1, 0, 0, [{
        "level": "blocker",
        "rule_id": "dml.where.require",
        "message": "UPDATE and DELETE statements must include a WHERE clause",
    }]),
    "migrations/2026 add index.sql": result("pass", "complete", 0, 0, 0, []),
}


class Workspace:
    def __init__(self):
        self.tmp = tempfile.mkdtemp(prefix="deltascope-action-")
        self.root = Path(self.tmp) / "repo"
        self.runner = Path(self.tmp) / "runner"
        self.root.mkdir()
        self.runner.mkdir()
        self.fake = Path(self.tmp) / "fake"
        self.fake.mkdir()
        binary = self.fake / "deltascope"
        binary.write_text(FAKE_BINARY, encoding="utf-8")
        binary.chmod(0o755)
        self.sample = Path(self.tmp) / "sample.json"
        self.sample.write_text(json.dumps(SAMPLE), encoding="utf-8")
        self.log = Path(self.tmp) / "calls.jsonl"
        self.log.write_text("", encoding="utf-8")
        self.output = self.runner / "output"
        self.output.write_text("", encoding="utf-8")
        self.summary = self.runner / "summary.md"
        self.summary.write_text("", encoding="utf-8")
        self.comment = self.runner / "deltascope-pr-comment.md"

    def env(self, **values):
        env = os.environ.copy()
        env.update(values)
        for name in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY",
                     "http_proxy", "https_proxy", "all_proxy"):
            env.pop(name, None)
        env.update({
            "NO_PROXY": "127.0.0.1,localhost",
            "no_proxy": "127.0.0.1,localhost",
            "RUNNER_TEMP": str(self.runner),
            "GITHUB_OUTPUT": str(self.output),
            "GITHUB_STEP_SUMMARY": str(self.summary),
            "FAKE_SAMPLE_PATH": str(self.sample),
            "FAKE_LOG": str(self.log),
        })
        return env

    def set_sample(self, reports):
        self.sample.write_text(json.dumps(reports), encoding="utf-8")
        for name in reports:
            if name == "__batch__":
                continue
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("select 1;\n", encoding="utf-8")

    def audit_calls(self):
        return [json.loads(line) for line in self.log.read_text(encoding="utf-8").splitlines()]

    def run_script(self, body, **values):
        script = Path(self.tmp) / "step.sh"
        script.write_text(body, encoding="utf-8")
        return subprocess.run(
            ["bash", "--noprofile", "--norc", "-eo", "pipefail", str(script)],
            cwd=self.root, env=self.env(**values), capture_output=True, text=True, timeout=30,
        )

    def cleanup(self):
        shutil.rmtree(self.tmp, ignore_errors=True)


class ActionContractTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.text = ACTION.read_text(encoding="utf-8")
        cls.inputs, cls.outputs = parse_action(cls.text)

    def test_structure_inputs_outputs_and_pin(self):
        self.assertEqual(self.inputs["version"]["default"], REQUIRED_INPUTS["version"])
        for name, default in REQUIRED_INPUTS.items():
            self.assertIn(name, self.inputs)
            self.assertEqual(self.inputs[name]["default"], default, name)
            self.assertTrue(self.inputs[name]["description"], name)
        self.assertEqual(self.inputs["dialect"]["description"], "SQL dialect: mysql | tidb | postgresql | clickhouse")
        self.assertEqual(self.inputs["fail-on"]["description"],
                         "Fail Threshold for non-zero exit: blocker | warning | notice | none")
        self.assertIn("safety | standard | strict", self.inputs["preset"]["description"])
        self.assertIn("[v]MAJOR.MINOR.PATCH", self.inputs["target-version"]["description"])
        self.assertIn("auto | none | goose | dbmate", self.inputs["migration-format"]["description"])
        self.assertIn("independent | ordered", self.inputs["order"]["description"])
        self.assertIn("lexical | numeric", self.inputs["sort"]["description"])
        self.assertIn("origin/main...HEAD", self.inputs["git-diff"]["description"])
        for name in REQUIRED_OUTPUTS:
            self.assertEqual(self.outputs[name]["value"],
                             "${{ steps.audit.outputs.%s }}" % name)
        description = self.text.split("description:", 1)[1].splitlines()[0]
        for token in ("MySQL", "TiDB", "PostgreSQL", "ClickHouse", "inline annotations", "job summary", "PR comment"):
            self.assertIn(token, description)
        self.assertIn("using: 'composite'", self.text)
        version_source = (ROOT / "pkg/deltascope/version.go").read_text(encoding="utf-8")
        version = re.search(r'^\s*DefaultVersion\s*=\s*"(v\d+\.\d+\.\d+)"',
                            version_source, re.MULTILINE)
        self.assertIsNotNone(version, "DefaultVersion not found in pkg/deltascope/version.go")
        self.assertRegex(self.text, r"(?m)^# Caller usage: uses: Fanduzi/DeltaScope@"
                         + re.escape(version.group(1)) + r"$")
        self.assertNotIn("severity", self.text.lower())
        action_uses = [line for line in self.text.splitlines()
                       if re.match(r"^\s*(-\s*)?uses:", line)]
        self.assertEqual(action_uses, [])

    def test_step_contracts(self):
        resolve = extract_run(self.text, "resolve-version")
        self.assertIn("releases/latest", resolve)
        self.assertEqual(resolve.count("curl -fsSL --connect-timeout 15 --max-time 60"), 2)
        self.assertEqual(resolve.count("2>/dev/null"), 3)
        self.assertIn(r"^v[0-9]+\.[0-9]+\.[0-9]+$", resolve)

        install = extract_run(self.text, "install")
        for token in ("Linux", "Darwin", "x86_64", "aarch64|arm64", "GITHUB_PATH", "binary="):
            self.assertIn(token, install)
        self.assertIn("deltascope-bin", install)
        self.assertIn("curl -fsSL --connect-timeout 15 --max-time 60", install)

        audit = extract_run(self.text, "audit")
        for token in ("github-actions", "github-summary", "GITHUB_STEP_SUMMARY",
                      "shlex.split", "recursive=True", "GITHUB_OUTPUT"):
            self.assertIn(token, audit)

        comment = extract_run(self.text, "comment")
        for token in (MARKER, "per_page=100", "'PATCH'", "'POST'", "GITHUB_API_URL"):
            self.assertIn(token, comment)
        self.assertIn("(success() || failure()) && github.event_name == 'pull_request' && inputs.token != ''",
                      self.text)

    def test_workspace_disables_inherited_proxies(self):
        proxies = {name: "http://127.0.0.1:1" for name in (
            "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy",
        )}
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        with patch.dict(os.environ, proxies):
            env = workspace.env()
        self.assertFalse(proxies.keys() & env.keys())
        self.assertEqual(env["NO_PROXY"], "127.0.0.1,localhost")
        self.assertEqual(env["no_proxy"], env["NO_PROXY"])


class InstallStepTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.body = extract_run(ACTION.read_text(encoding="utf-8"), "install")

    def test_install_verifies_archive_before_extraction(self):
        os_name = {"Linux": "linux", "Darwin": "darwin"}[platform.system()]
        arch = {"x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"}[platform.machine()]
        tag = "v1.2.3"
        archive_base = f"deltascope_1.2.3_{os_name}_{arch}"
        asset = f"{archive_base}.tar.gz"
        platform_checksums = f"{archive_base}_checksums.txt"
        generic_checksums = "deltascope_1.2.3_checksums.txt"
        for mode, error in (
            ("platform", None),
            ("generic", None),
            ("corrupted", "SHA-256 checksum mismatch"),
            ("missing", "Could not download release checksums"),
            ("no-entry", "Missing or invalid SHA-256 entry"),
            ("duplicate", "Missing or invalid SHA-256 entry"),
        ):
            with self.subTest(mode=mode):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                release = workspace.root / "release"
                release.mkdir()
                archive = release / asset
                binary = workspace.fake / "deltascope"
                with tarfile.open(archive, "w:gz") as package:
                    package.add(binary, arcname="deltascope")
                digest = hashlib.sha256(archive.read_bytes()).hexdigest()
                if mode == "corrupted":
                    with archive.open("ab") as downloaded:
                        downloaded.write(b"corruption")
                if mode != "missing":
                    entry = f"{digest}  {asset}\n"
                    manifest = f"{digest}  {asset}.other\n"
                    if mode != "no-entry":
                        manifest += entry
                    if mode == "duplicate":
                        manifest += entry
                    name = generic_checksums if mode == "generic" else platform_checksums
                    (release / name).write_text(manifest, encoding="ascii")

                curl = workspace.fake / "curl"
                curl.write_text(f'''#!/usr/bin/env python3
import os
import shutil
import sys
from pathlib import Path

url, flag, dest = sys.argv[-3:]
prefix = "https://github.com/Fanduzi/DeltaScope/releases/download/{tag}/"
assert flag == "-o" and url.startswith(prefix)
asset = url[len(prefix):]
assert "/" not in asset
with open(os.environ["FAKE_LOG"], "a", encoding="utf-8") as log:
    print(asset, file=log)
source = Path("release", asset)
if not source.is_file():
    raise SystemExit(22)
shutil.copyfile(source, dest)
''', encoding="utf-8")
                curl.chmod(0o755)
                github_path = workspace.runner / "path"
                run = workspace.run_script(self.body, DS_VERSION=tag, GITHUB_PATH=str(github_path),
                                           PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}")
                downloads = [asset, platform_checksums]
                if mode in ("generic", "missing"):
                    downloads.append(generic_checksums)
                self.assertEqual(workspace.log.read_text(encoding="utf-8").splitlines(), downloads)
                installed = workspace.runner / "deltascope-bin" / "deltascope"
                if error is None:
                    self.assertEqual(run.returncode, 0, run.stderr)
                    self.assertEqual(installed.read_bytes(), binary.read_bytes())
                    self.assertEqual(workspace.output.read_text(encoding="utf-8"), f"binary={installed}\n")
                    self.assertEqual(github_path.read_text(encoding="utf-8"), f"{installed.parent}\n")
                else:
                    self.assertNotEqual(run.returncode, 0)
                    self.assertIn(error, run.stderr)
                    self.assertFalse(installed.exists())
                    self.assertFalse(github_path.exists())
                    self.assertEqual(workspace.output.read_text(encoding="utf-8"), "")
                self.assertEqual(list(installed.parent.glob("archive.*")), [])
                self.assertEqual(list(installed.parent.glob("checksums.*")), [])


class AuditStepTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.body = extract_run(ACTION.read_text(encoding="utf-8"), "audit")

    def setUp(self):
        self.workspace = Workspace()
        self.addCleanup(self.workspace.cleanup)
        self.workspace.set_sample(SAMPLE)

    def run_audit(self, **values):
        base = {
            "DS_BINARY": str(self.workspace.fake / "deltascope"),
            "DS_FILES": "*.sql", "DS_DIALECT": "mysql", "DS_PRESET": "",
            "DS_TARGET_VERSION": "", "DS_FAIL_ON": "blocker", "DS_CONFIG": "",
            "DS_ANNOTATIONS": "true",
        }
        base.update(values)
        return self.workspace.run_script(self.body, **base)

    def outputs(self):
        lines = self.workspace.output.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(lines), 2)
        self.assertRegex(lines[0], r"^has-issues=(true|false)$")
        self.assertTrue(lines[1].startswith("result="))
        return lines[0].split("=", 1)[1], json.loads(lines[1].split("=", 1)[1])

    def test_blocker_space_filename_annotations_and_comment(self):
        run = self.run_audit(DS_FILES="'blocked file.sql'\nok.sql", DS_ANNOTATIONS="True")
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual([item["file"] for item in results], ["blocked file.sql", "ok.sql"])
        self.assertEqual(results[0]["exit_code"], 1)
        self.assertEqual(results[0]["verdict"], "reject")
        self.assertEqual(results[0]["findings"], [{
            "level": "blocker",
            "rule_id": "dml.where.require",
            "message": "UPDATE and DELETE statements must include a WHERE clause",
        }])
        self.assertEqual(results[1]["exit_code"], 0)
        self.assertEqual(set(results[0]), {"file", "exit_code", "verdict", "coverage",
                                          "summary", "findings"})
        self.assertNotIn("DELETE FROM accounts", json.dumps(results))
        self.assertIn("::error file=blocked file.sql", run.stdout)
        self.assertNotIn("::error file=ok.sql", run.stdout)

        summary = self.workspace.summary.read_text(encoding="utf-8")
        self.assertIn("## File: blocked file.sql", summary)
        self.assertIn("## File: ok.sql", summary)
        self.assertIn("## DeltaScope SQL Review", summary)

        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertTrue(comment.startswith(MARKER))
        self.assertIn("## DeltaScope SQL Audit — Failed", comment)
        self.assertIn("| blocked file.sql | reject | 1 | 0 | 0 | complete |", comment)
        self.assertIn("| ok.sql | pass | 0 | 0 | 0 | complete |", comment)
        self.assertIn("- [blocker] blocked file.sql — dml.where.require: UPDATE and DELETE", comment)
        self.assertNotIn("DELETE FROM accounts", comment)
        self.assertNotIn("select 1", comment)

    def test_postgresql_preset_target_version_and_annotations_disabled(self):
        run = self.run_audit(
            DS_FILES="migrations/**/*.sql", DS_DIALECT="postgresql", DS_PRESET="safety",
            DS_TARGET_VERSION="17.0.0", DS_ANNOTATIONS=" FALSE ",
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "false")
        self.assertEqual([item["file"] for item in results], ["migrations/2026 add index.sql"])
        self.assertEqual(run.stdout.strip(), "")
        calls = self.workspace.audit_calls()
        for args in calls:
            self.assertIn("--dialect", args)
            self.assertEqual(args[args.index("--dialect") + 1], "postgresql")
            self.assertEqual(args[args.index("--preset") + 1], "safety")
            self.assertEqual(args[args.index("--target-version") + 1], "17.0.0")
        formats = [args[args.index("--format") + 1] for args in calls]
        self.assertEqual(formats, ["json", "github-summary"])

    def test_warning_threshold_and_config(self):
        self.workspace.set_sample({
            "warn.sql": result("review", "complete", 0, 1, 0, [{
                "level": "warning", "rule_id": "ddl.index.key_length.max_bytes.require",
                "message": "index key length exceeds the InnoDB limit",
            }]),
        })
        run = self.run_audit(DS_FILES="warn.sql", DS_FAIL_ON="warning",
                             DS_CONFIG="deltascope.yaml", DS_ANNOTATIONS="false")
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(results[0]["verdict"], "review")
        call = self.workspace.audit_calls()[0]
        self.assertEqual(call[call.index("--config") + 1], "deltascope.yaml")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("- [warning] ddl.index.key&#95;length.max&#95;bytes.require: index key length", comment)

    def test_invalid_quoted_files_input_fails_cleanly(self):
        run = self.run_audit(DS_FILES="'unterminated")
        self.assertEqual(run.returncode, 1)
        self.assertIn("Invalid files input", run.stderr)

    def test_no_matches_is_clean(self):
        run = self.run_audit(DS_FILES="missing/*.sql")
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual((has_issues, results), ("false", []))
        self.assertIn("No files matched", self.workspace.summary.read_text(encoding="utf-8"))
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audited files: 0", comment)

    def test_invalid_annotations_fail_before_auditing(self):
        run = self.run_audit(DS_ANNOTATIONS="yes")
        self.assertEqual(run.returncode, 2)
        self.assertIn("annotations", run.stderr)
        self.assertEqual(run.stdout, "")
        self.assertEqual(self.workspace.audit_calls(), [])
        self.assertEqual(self.workspace.output.read_text(encoding="utf-8"), "")
        self.assertEqual(self.workspace.summary.read_text(encoding="utf-8"), "")
        self.assertFalse(self.workspace.comment.exists())

    def test_invalid_fail_on_skips_renderers_and_logs_stderr_only(self):
        run = self.run_audit(DS_FILES="ok.sql", DS_FAIL_ON="invalid")
        self.assertEqual(run.returncode, 2)
        self.assertEqual(run.stderr, "invalid fail-on: private diagnostic\n")
        calls = self.workspace.audit_calls()
        self.assertEqual([call[call.index("--format") + 1] for call in calls], ["json"])
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(results, [{"file": "ok.sql", "exit_code": 2, "verdict": None,
                                    "coverage": None, "summary": None, "findings": []}])
        summary = self.workspace.summary.read_text(encoding="utf-8")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audit summary unavailable (CLI exit 2).", summary)
        self.assertIn("| ok.sql | Error (exit 2) |", comment)
        for surface in (run.stdout, summary, comment, json.dumps(results)):
            self.assertNotIn("No findings.", surface)
            self.assertNotIn("private diagnostic", surface)

    def test_exit_code_precedence_and_partial_result(self):
        self.workspace.set_sample({
            "a-internal.sql": {"exit_code": 3, "stderr": "internal diagnostic", "report": None},
            "z-partial.sql": {"exit_code": 2, "stderr": "partial diagnostic",
                              "report": result("review", "incomplete", 0, 1, 0, [])},
            "blocked file.sql": SAMPLE["blocked file.sql"],
            "ok.sql": SAMPLE["ok.sql"],
        })
        for files, expected, codes in (
            ("z-partial.sql 'blocked file.sql' ok.sql", 2, [1, 0, 2]),
            ("*.sql", 3, [3, 1, 0, 2]),
        ):
            with self.subTest(expected=expected):
                self.workspace.output.write_text("", encoding="utf-8")
                self.workspace.log.write_text("", encoding="utf-8")
                run = self.run_audit(DS_FILES=files)
                self.assertEqual(run.returncode, expected)
                self.assertIn("partial diagnostic", run.stderr)
                has_issues, results = self.outputs()
                self.assertEqual(has_issues, "true")
                self.assertEqual([item["exit_code"] for item in results], codes)
                comment = self.workspace.comment.read_text(encoding="utf-8")
                self.assertIn("| z-partial.sql | review (exit 2) | 0 | 1 | 0 | incomplete |", comment)
                if expected == 3:
                    self.assertIn("internal diagnostic", run.stderr)
                    self.assertIn("| a-internal.sql | Error (exit 3) |", comment)
                    self.assertEqual([call[call.index("--format") + 1]
                                      for call in self.workspace.audit_calls()
                                      if call[call.index("--file") + 1] == "a-internal.sql"], ["json"])
                for surface in (run.stdout, comment, json.dumps(results),
                                self.workspace.summary.read_text(encoding="utf-8")):
                    self.assertNotIn("diagnostic", surface)

    def test_nullable_findings_escaped_markdown_and_finding_limits(self):
        file = "review | <b>_x.sql"
        message = "[click](url) | <tag> `code` _em_ **strong** " + "a" * 300 + " MESSAGE TAIL"
        report = result("review", "complete", 0, 16, 0, None)
        report["global_findings"] = [
            {"level": "warning", "rule_id": f"rule.{i}", "message": message} for i in range(16)
        ]
        clean = dict(SAMPLE["ok.sql"], statements=None, global_findings=None)
        self.workspace.set_sample({file: report, "ok.sql": clean})
        run = self.run_audit(DS_FILES=f"ok.sql\n'{file}'", DS_ANNOTATIONS="false")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(self.outputs()[1][1]["findings"], report["global_findings"])
        comment = self.workspace.comment.read_text(encoding="utf-8")
        escaped_file = "review &#124; &lt;b&gt;&#95;x.sql"
        self.assertIn(f"| {escaped_file} | review |", comment)
        self.assertIn(f"- [warning] {escaped_file} — rule.0: &#91;click&#93;(url) &#124; "
                      "&lt;tag&gt; &#96;code&#96; &#95;em&#95; &#42;&#42;strong&#42;&#42;", comment)
        self.assertRegex(comment, r"a+(?:\.\.\.|…)\n")
        self.assertNotIn("MESSAGE TAIL", comment)
        self.assertNotIn("rule.15", comment)
        self.assertEqual(comment.count("- [warning]"), 15)
        self.assertIn("Showing 15 of 16 blockers and warnings.", comment)

    def test_file_table_cap_prioritizes_problem_files(self):
        sample = {f"clean-{i:02}.sql": SAMPLE["ok.sql"] for i in range(51)}
        sample.update({
            "z-review.sql": result("review", "unverified", 0, 0, 0, []),
            "z-reject.sql": SAMPLE["blocked file.sql"],
            "z-error.sql": {"exit_code": 2, "stderr": "parse failure", "report": None},
        })
        self.workspace.set_sample(sample)
        run = self.run_audit(DS_FILES="clean-*.sql z-*.sql", DS_ANNOTATIONS="false")
        self.assertEqual(run.returncode, 2, run.stderr)
        self.assertEqual(len(self.outputs()[1]), 54)
        comment = self.workspace.comment.read_text(encoding="utf-8")
        rows = [line for line in comment.splitlines() if line.startswith("| ")][2:]
        self.assertEqual(len(rows), 50)
        self.assertEqual([row.split(" | ")[0] for row in rows[:3]],
                         ["| z-error.sql", "| z-reject.sql", "| z-review.sql"])
        self.assertIn("Showing 50 of 54 files.", comment)

    def test_comment_body_cap_preserves_marker_and_complete_lines(self):
        findings = [{"level": "blocker", "rule_id": "x" * 4000 + str(i), "message": "*" * 400}
                    for i in range(15)]
        self.workspace.set_sample({"large.sql": result("reject", "complete", 15, 0, 0, findings)})
        run = self.run_audit(DS_FILES="large.sql", DS_ANNOTATIONS="false")
        self.assertEqual(run.returncode, 1, run.stderr)
        self.assertEqual(self.outputs()[1][0]["findings"], findings)
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertLessEqual(len(comment), 60_000)
        self.assertTrue(comment.startswith(MARKER + "\n"))
        self.assertTrue(comment.endswith("\n\nPR comment truncated. See the job summary for more details.\n"))
        self.assertIn("| large.sql | reject | 15 | 0 | 0 | complete |", comment)
        bullets = [line for line in comment.splitlines() if line.startswith("- [blocker]")]
        self.assertTrue(bullets)
        self.assertLess(len(bullets), 15)
        self.assertTrue(all(line.endswith("&#42;...") for line in bullets))

    def test_invalid_new_inputs_fail_before_auditing(self):
        for key, bad_value, expected_token in (
            ("DS_MIGRATION_FORMAT", "liquibase", "migration-format"),
            ("DS_ORDER", "parallel", "order"),
            ("DS_SORT", "natural", "sort"),
            ("DS_GIT_DIFF", "--output=/tmp/x", "git-diff"),
            ("DS_GIT_DIFF", "main\nHEAD", "git-diff"),
        ):
            with self.subTest(key=key, bad_value=bad_value):
                self.workspace.output.write_text("", encoding="utf-8")
                self.workspace.summary.write_text("", encoding="utf-8")
                self.workspace.log.write_text("", encoding="utf-8")
                if self.workspace.comment.exists():
                    self.workspace.comment.unlink()
                run = self.run_audit(**{key: bad_value})
                self.assertEqual(run.returncode, 2)
                self.assertIn(expected_token, run.stderr)
                self.assertEqual(self.workspace.audit_calls(), [])
                self.assertEqual(self.workspace.output.read_text(encoding="utf-8"), "")
                self.assertEqual(self.workspace.summary.read_text(encoding="utf-8"), "")
                self.assertFalse(self.workspace.comment.exists())

    def test_migration_format_and_numeric_sort_in_independent_mode(self):
        names = [
            "db/migrations/00009_ninth.sql",
            "db/migrations/00010_tenth.sql",
            "db/migrations/0001_first.sql",
            "db/migrations/0008_eighth.sql",
        ]
        self.workspace.set_sample({name: SAMPLE["ok.sql"] for name in names})
        run = self.run_audit(
            DS_FILES="db/migrations/*.sql",
            DS_MIGRATION_FORMAT=" Goose ",
            DS_SORT=" NUMERIC ",
            DS_ANNOTATIONS="false",
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "false")
        self.assertEqual([item["file"] for item in results], [
            "db/migrations/0001_first.sql",
            "db/migrations/0008_eighth.sql",
            "db/migrations/00009_ninth.sql",
            "db/migrations/00010_tenth.sql",
        ])
        calls = self.workspace.audit_calls()
        for args in calls:
            self.assertIn("--migration-format", args)
            self.assertEqual(args[args.index("--migration-format") + 1], "goose")

    def test_ordered_git_diff_batch_mode_maps_per_file_results_and_annotations(self):
        batch_report = {
            "verdict": "reject",
            "coverage": {"status": "complete"},
            "summary": {"statements": 2, "blockers": 1, "warnings": 0, "notices": 0},
            "files": [
                {
                    "path": "db/migrations/00009_add_col.sql",
                    "verdict": "pass",
                    "coverage": {"status": "complete"},
                    "summary": {"statements": 1, "blockers": 0, "warnings": 0, "notices": 0},
                },
                {
                    "path": "db/migrations/00010_bad_delete.sql",
                    "verdict": "reject",
                    "coverage": {"status": "complete"},
                    "summary": {"statements": 1, "blockers": 1, "warnings": 0, "notices": 0},
                },
            ],
            "statements": [
                {
                    "index": 0,
                    "kind": "DDL",
                    "file": "db/migrations/00009_add_col.sql",
                    "line": 4,
                    "raw_sql": "ALTER TABLE users ADD COLUMN nickname VARCHAR(64) NOT NULL DEFAULT ''",
                    "findings": [],
                },
                {
                    "index": 1,
                    "kind": "DML",
                    "file": "db/migrations/00010_bad_delete.sql",
                    "line": 7,
                    "raw_sql": "DELETE FROM secret_users",
                    "findings": [{
                        "level": "blocker",
                        "rule_id": "dml.where.require",
                        "message": "UPDATE and DELETE statements must include a WHERE clause",
                    }],
                },
            ],
            "global_findings": [],
        }
        self.workspace.set_sample({
            "db/migrations/0001_init.sql": SAMPLE["ok.sql"],
            "db/migrations/00009_add_col.sql": SAMPLE["ok.sql"],
            "db/migrations/00010_bad_delete.sql": SAMPLE["ok.sql"],
            "__batch__": batch_report,
        })
        run = self.run_audit(
            DS_FILES="db/migrations/*.sql",
            DS_ORDER="ordered",
            DS_SORT="numeric",
            DS_GIT_DIFF="origin/main...HEAD",
            DS_MIGRATION_FORMAT="dbmate",
        )
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual([item["file"] for item in results], [
            "db/migrations/00009_add_col.sql",
            "db/migrations/00010_bad_delete.sql",
        ])
        self.assertEqual([item["exit_code"] for item in results], [0, 1])
        self.assertNotIn("secret_users", json.dumps(results))
        self.assertIn("::error file=db/migrations/00010_bad_delete.sql,line=7,col=1", run.stdout)

        calls = self.workspace.audit_calls()
        self.assertEqual([args[args.index("--format") + 1] for args in calls],
                         ["json", "github-actions", "github-summary"])
        json_args = calls[0]
        file_values = [json_args[i + 1] for i, token in enumerate(json_args) if token == "--file"]
        self.assertEqual(file_values, [
            "db/migrations/0001_init.sql",
            "db/migrations/00009_add_col.sql",
            "db/migrations/00010_bad_delete.sql",
        ])
        self.assertEqual(json_args[json_args.index("--order") + 1], "ordered")
        self.assertEqual(json_args[json_args.index("--sort") + 1], "numeric")
        self.assertEqual(json_args[json_args.index("--git-diff") + 1], "origin/main...HEAD")
        self.assertEqual(json_args[json_args.index("--migration-format") + 1], "dbmate")

        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("- Order: ordered", comment)
        self.assertIn("- Git diff: origin/main...HEAD", comment)
        self.assertIn("- Audited files: 2", comment)
        self.assertIn("| db/migrations/00010&#95;bad&#95;delete.sql | reject | 1 | 0 | 0 | complete |", comment)
        self.assertNotIn("Note: Offline audit runs without live database metadata", comment)
        self.assertNotIn("0001_init", comment)
        self.assertNotIn("0001&#95;init", comment)
        self.assertNotIn("secret_users", comment)

    def test_pr_comment_adds_offline_note_for_unverified_coverage(self):
        self.workspace.set_sample({
            "migrations/00077_data_export_xlsx_format.sql": SAMPLE["ok.sql"],
            "__batch__": {
                "verdict": "review",
                "coverage": {"status": "unverified"},
                "summary": {"statements": 1, "blockers": 0, "warnings": 0, "notices": 0},
                "files": [
                    {
                        "path": "migrations/00077_data_export_xlsx_format.sql",
                        "verdict": "review",
                        "coverage": {"status": "unverified"},
                        "summary": {"statements": 1, "blockers": 0, "warnings": 0, "notices": 0},
                    },
                ],
                "statements": [
                    {
                        "file": "migrations/00077_data_export_xlsx_format.sql",
                        "findings": [],
                    },
                ],
                "global_findings": [],
            },
        })
        run = self.run_audit(
            DS_FILES="migrations/**/*.sql",
            DS_PRESET="safety",
            DS_ORDER="ordered",
            DS_SORT="numeric",
            DS_GIT_DIFF="origin/main...HEAD",
            DS_MIGRATION_FORMAT="goose",
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Audit — Passed", comment)
        self.assertIn("| migrations/00077&#95;data&#95;export&#95;xlsx&#95;format.sql | review | 0 | 0 | 0 | unverified |", comment)
        self.assertIn(
            "Note: Offline audit runs without live database metadata, so object existence and live catalog compatibility checks remain unverified (`Verdict: review`, `Coverage: unverified`).",
            comment,
        )

    def test_git_diff_zero_changed_sql_passes_cleanly(self):
        self.workspace.set_sample({
            "db/migrations/0001_init.sql": SAMPLE["ok.sql"],
            "__batch__": {
                "verdict": "pass",
                "coverage": {"status": "complete"},
                "summary": {"statements": 0, "blockers": 0, "warnings": 0, "notices": 0},
                "statements": [],
                "global_findings": [],
            },
        })
        run = self.run_audit(DS_FILES="db/migrations/*.sql", DS_ORDER="ordered",
                             DS_GIT_DIFF="origin/main...HEAD")
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual((has_issues, results), ("false", []))
        self.assertEqual([args[args.index("--format") + 1] for args in self.workspace.audit_calls()], ["json"])
        self.assertIn("No changed SQL files matched", self.workspace.summary.read_text(encoding="utf-8"))
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Audit — Passed", comment)
        self.assertIn("- Audited files: 0", comment)
        self.assertIn("| No changed SQL files matched | — | — | — | — | — |", comment)

    def test_git_diff_cli_error_fails_closed_without_leaking_stderr(self):
        self.workspace.set_sample({
            "db/migrations/0001_init.sql": SAMPLE["ok.sql"],
            "__batch__": {"exit_code": 2, "stderr": "git diff failed: private rev", "report": None},
        })
        run = self.run_audit(DS_FILES="db/migrations/*.sql", DS_GIT_DIFF="bad..range")
        self.assertEqual(run.returncode, 2)
        self.assertIn("git diff failed: private rev", run.stderr)
        has_issues, results = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(results[0]["exit_code"], 2)
        self.assertIsNone(results[0]["verdict"])
        summary = self.workspace.summary.read_text(encoding="utf-8")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audit summary unavailable (CLI exit 2).", summary)
        self.assertIn("| git-diff:bad..range | Error (exit 2) |", comment)
        for surface in (run.stdout, summary, comment, json.dumps(results)):
            self.assertNotIn("private rev", surface)


class CommentUpsertTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.body = extract_run(ACTION.read_text(encoding="utf-8"), "comment")

    def setUp(self):
        self.workspace = Workspace()
        self.requests = []
        self.seen_headers = []
        self.existing = []
        self.page2 = []
        self.patch_status = 200
        self.patch_403_ids = set()
        self.post_status = 201
        self.server = self._serve()
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.workspace.cleanup()

    def _serve(self):
        test = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def reply(self, status, payload):
                body = json.dumps(payload).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def record(self, method, payload=None):
                test.requests.append((method, self.path, payload))
                test.seen_headers.append(dict(self.headers))

            def do_GET(self):
                self.record("GET")
                if not self.path.startswith("/repos/o/r/issues/7/comments"):
                    return self.reply(404, {})
                page = int(parse_qs(urlsplit(self.path).query).get("page", ["1"])[0])
                return self.reply(200, test.page2 if page == 2 else test.existing)

            def do_POST(self):
                length = int(self.headers["Content-Length"])
                payload = json.loads(self.rfile.read(length))
                self.record("POST", payload)
                return self.reply(test.post_status, {"id": 1})

            def do_PATCH(self):
                length = int(self.headers["Content-Length"])
                payload = json.loads(self.rfile.read(length))
                self.record("PATCH", payload)
                comment_id = int(self.path.rsplit("/", 1)[1])
                status = 403 if comment_id in test.patch_403_ids else test.patch_status
                return self.reply(status, {})

        return ThreadingHTTPServer(("127.0.0.1", 0), Handler)

    def run_comment(self, body=None, api_url=None):
        if body is not None:
            self.workspace.comment.write_text(body, encoding="utf-8")
        return self.workspace.run_script(
            self.body,
            GITHUB_API_URL=api_url or "http://127.0.0.1:%d" % self.server.server_address[1],
            GH_TOKEN=TOKEN, REPO="o/r", PR_NUMBER="7",
        )

    def test_creates_comment_when_absent(self):
        run = self.run_comment(MARKER + "\n## DeltaScope SQL Audit — Passed\n")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([item[0] for item in self.requests], ["GET", "POST"])
        self.assertEqual(self.requests[0][1], "/repos/o/r/issues/7/comments?per_page=100&page=1")
        self.assertEqual(self.requests[1][1], "/repos/o/r/issues/7/comments")
        self.assertTrue(self.requests[1][2]["body"].startswith(MARKER))
        get, post = self.seen_headers
        self.assertEqual(get["Authorization"], "Bearer " + TOKEN)
        self.assertEqual(get["User-Agent"], "DeltaScope-Action")
        self.assertNotIn("Content-Type", get)
        self.assertEqual(post["Content-Type"], "application/json")

    def test_updates_existing_marker_comment(self):
        self.existing.append({"id": 42, "body": MARKER + "\nold"})
        run = self.run_comment(MARKER + "\n## DeltaScope SQL Audit — Failed\n")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([item[0] for item in self.requests], ["GET", "PATCH"])
        self.assertEqual(self.requests[1][1], "/repos/o/r/issues/comments/42")
        self.assertIn("Failed", self.requests[1][2]["body"])

    def test_paginated_search_finds_marker_on_second_page(self):
        self.existing.extend({"id": i, "body": "unrelated"} for i in range(100))
        self.page2.append({"id": 77, "body": MARKER + "\nold"})
        run = self.run_comment(MARKER + "\nnew\n")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([item[0] for item in self.requests], ["GET", "GET", "PATCH"])
        self.assertTrue(self.requests[1][1].endswith("page=2"))
        self.assertEqual(self.requests[2][1], "/repos/o/r/issues/comments/77")

    def test_patch_403_continues_scanning_and_patches_other_marker(self):
        self.existing.append({"id": 42, "body": MARKER + "\nspoofed"})
        self.existing.extend({"id": i, "body": "unrelated"} for i in range(99))
        self.page2.append({"id": 77, "body": MARKER + "\nold"})
        # The foreign comment rejects PATCH; the next page's marker succeeds.
        self.patch_403_ids = {42}
        run = self.run_comment(MARKER + "\nnew\n")
        self.assertEqual([item[0] for item in self.requests], ["GET", "PATCH", "GET", "PATCH"])
        self.assertEqual(self.requests[3][1], "/repos/o/r/issues/comments/77")
        self.assertEqual(run.returncode, 0, run.stderr)

    def test_patch_403_with_no_patchable_comment_posts_new(self):
        self.existing.append({"id": 42, "body": MARKER + "\nspoofed"})
        self.patch_status = 403
        run = self.run_comment(MARKER + "\nnew\n")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([item[0] for item in self.requests], ["GET", "PATCH", "POST"])
        self.assertTrue(self.requests[2][2]["body"].startswith(MARKER))
        self.assertNotIn("::warning::", run.stdout)

    def test_post_403_warns_and_exits_zero(self):
        self.post_status = 403
        run = self.run_comment(MARKER + "\nnew\n")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([item[0] for item in self.requests], ["GET", "POST"])
        self.assertIn("::warning::DeltaScope could not write a PR comment", run.stdout)

    def test_patch_500_fails_without_echoing_token(self):
        self.existing.append({"id": 42, "body": MARKER + "\nold"})
        self.patch_status = 500
        run = self.run_comment(MARKER + "\nnew\n")
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("GitHub API returned 500", run.stderr)
        self.assertNotIn("Traceback", run.stderr)
        self.assertNotIn(TOKEN, run.stdout + run.stderr)

    def test_unreachable_api_fails_cleanly(self):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
            run = self.run_comment(MARKER + "\nnew\n", api_url="http://127.0.0.1:%d" % port)
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("could not reach the GitHub API", run.stderr)
        self.assertNotIn("Traceback", run.stderr)
        self.assertNotIn(TOKEN, run.stdout + run.stderr)

    def test_missing_comment_file_makes_no_request(self):
        run = self.run_comment()
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(self.requests, [])


if __name__ == "__main__":
    unittest.main(verbosity=2)

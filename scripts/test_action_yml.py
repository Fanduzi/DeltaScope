#!/usr/bin/env python3
"""Hermetic contract tests for action.yml.

The tests never touch the external network: local release fixtures drive the
version-resolution and install steps, a fake deltascope binary drives unit
contract tests, a locally compiled deltascope binary drives real end-to-end
smoke tests, and a loopback HTTP server stands in for the GitHub comments API.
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
    "version": "",
    "files": "migrations/*.sql",
    "dialect": "mysql",
    "preset": "",
    "target-version": "",
    "fail-on": "blocker",
    "config": "",
    "config-lint": "false",
    "migration-format": "auto",
    "order": "independent",
    "sort": "lexical",
    "git-diff": "",
    "annotations": "true",
    "sarif-file": "",
    "token": "${{ github.token }}",
}
REQUIRED_OUTPUTS = ("has-issues", "result", "sarif-file")

FAKE_BINARY = '''#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path

args = sys.argv[1:]
with open(os.environ["FAKE_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps(args) + "\\n")

samples = json.loads(Path(os.environ["FAKE_SAMPLE_PATH"]).read_text(encoding="utf-8"))

if len(args) >= 2 and args[0] == "config" and args[1] == "lint":
    lint_cfg = samples.get("__config_lint__", {"exit_code": 0, "stdout": "Config OK\\n", "stderr": ""})
    if lint_cfg.get("stdout"):
        sys.stdout.write(lint_cfg["stdout"])
    if lint_cfg.get("stderr"):
        sys.stderr.write(lint_cfg["stderr"])
    raise SystemExit(int(lint_cfg.get("exit_code", 0)))

if not args or args[0] != "audit":
    print("unsupported fake command", file=sys.stderr)
    raise SystemExit(2)

fmt = args[args.index("--format") + 1]
fail_on = args[args.index("--fail-on") + 1]

target_files = []
output_files = []
i = 1
while i < len(args):
    if args[i] == "--file":
        target_files.append(args[i + 1])
        i += 2
    elif args[i] == "--output-file":
        spec = args[i + 1]
        out_fmt, out_path = spec.split("=", 1)
        output_files.append((out_fmt, out_path))
        i += 2
    else:
        i += 1

if fail_on not in ("none", "notice", "warning", "blocker"):
    print("invalid fail-on: private diagnostic", file=sys.stderr)
    raise SystemExit(2)

for out_fmt, out_path in output_files:
    parent = Path(out_path).parent
    if not parent.is_dir():
        print(f"invalid --output-file path {out_path}: parent directory does not exist", file=sys.stderr)
        raise SystemExit(2)

def combine_samples(file_list):
    files_meta = []
    statements = []
    global_findings = []
    unsupported = []
    diagnostics = []
    stderr_parts = []
    highest_exit = 0
    total_stmts = total_blockers = total_warnings = total_notices = 0
    verdict_rank = {"pass": 0, "review": 1, "reject": 2}
    coverage_rank = {"complete": 0, "unverified": 1, "incomplete": 2}
    worst_verdict = "pass"
    worst_coverage = "complete"
    stmt_offset = 0

    for path in file_list:
        sample = samples[path]
        if "exit_code" in sample:
            code = int(sample["exit_code"])
            if sample.get("stderr"):
                stderr_parts.append(sample["stderr"])
            report = sample.get("report")
            if code >= 3 or report is None:
                return None, code, "".join(
                    part if part.endswith("\\n") else part + "\\n" for part in stderr_parts
                )
            highest_exit = max(highest_exit, code)
        else:
            code = 0
            report = sample

        summary = report["summary"]
        total_stmts += int(summary.get("statements") or 0)
        total_blockers += int(summary.get("blockers") or 0)
        total_warnings += int(summary.get("warnings") or 0)
        total_notices += int(summary.get("notices") or 0)
        v = report["verdict"]
        c = report["coverage"]["status"]
        if verdict_rank[v] > verdict_rank[worst_verdict]:
            worst_verdict = v
        if coverage_rank[c] > coverage_rank[worst_coverage]:
            worst_coverage = c

        file_entry = {
            "path": path,
            "verdict": v,
            "coverage": report["coverage"],
            "summary": summary,
        }
        if code == 2:
            file_entry["parse_error"] = True
            diagnostics.append({
                "classification": "parser_error",
                "file": path,
                "line": 1,
                "column": 1,
                "reason": "parse error",
                "action_hint": "fix syntax",
                "audited": False,
            })
        files_meta.append(file_entry)

        for stmt in (report.get("statements") or []):
            copied = dict(stmt)
            copied["index"] = stmt_offset
            copied.setdefault("file", path)
            statements.append(copied)
            stmt_offset += 1
        for gf in (report.get("global_findings") or []):
            copied = dict(gf)
            loc = dict(copied.get("location") or {})
            loc.setdefault("file", path)
            copied["location"] = loc
            global_findings.append(copied)
        for u in (report.get("unsupported") or []):
            copied = dict(u)
            copied.setdefault("file", path)
            unsupported.append(copied)
        for d in (report.get("diagnostics") or []):
            copied = dict(d)
            copied.setdefault("file", path)
            diagnostics.append(copied)

    combined = {
        "verdict": worst_verdict,
        "coverage": {"status": worst_coverage},
        "summary": {
            "statements": total_stmts,
            "blockers": total_blockers,
            "warnings": total_warnings,
            "notices": total_notices,
        },
        "files": files_meta,
        "statements": statements,
        "global_findings": global_findings,
        "unsupported": unsupported,
        "diagnostics": diagnostics,
    }
    stderr_text = "".join(part if part.endswith("\\n") else part + "\\n" for part in stderr_parts)
    return combined, highest_exit, stderr_text

def render_format(target_fmt, report_obj):
    findings = []
    for stmt in (report_obj.get("statements") or []):
        target_file = stmt.get("file") or (target_files[0] if target_files else "")
        for f in (stmt.get("findings") or []):
            findings.append((target_file, int(stmt.get("line") or 1), f))
    for f in (report_obj.get("global_findings") or []):
        loc = f.get("location") or {}
        target_file = loc.get("file") or (target_files[0] if target_files else "")
        findings.append((target_file, int(loc.get("line") or 1), f))

    if target_fmt == "json":
        return json.dumps(report_obj) + "\\n"
    if target_fmt == "github-actions":
        lines = []
        for target_file, line_no, finding in findings:
            lvl = {"blocker": "error", "warning": "warning", "notice": "notice"}.get(finding["level"], "notice")
            lines.append("::%s file=%s,line=%d,col=1,title=[%s] %s::%s" % (
                lvl, target_file, line_no, finding["level"], finding["rule_id"], finding["message"]))
        return ("\\n".join(lines) + "\\n") if lines else "\\n"
    if target_fmt == "github-summary":
        counts = report_obj["summary"]
        lines = [
            "## DeltaScope SQL Review",
            "",
            "Verdict: " + report_obj["verdict"].upper(),
            "",
            "| Metric | Count |",
            "| --- | ---: |",
            f"| Statements | {counts['statements']} |",
            f"| Blockers | {counts['blockers']} |",
            f"| Warnings | {counts['warnings']} |",
            f"| Notices | {counts['notices']} |",
        ]
        raw_files = report_obj.get("files") or []
        if raw_files:
            lines.append(f"| Files | {len(raw_files)} |")
            lines.extend(["", "## Files", ""])
            for entry in raw_files:
                lines.append(f"- `{entry['path']}`: {entry['verdict']}")
        lines.append("")
        if not findings:
            lines.append("No findings.")
        else:
            lines.extend(["## Action Summary", ""])
            seen = set()
            for _, _, finding in findings:
                if finding["rule_id"] not in seen:
                    seen.add(finding["rule_id"])
                    lines.append(f"- [{finding['level']}] `{finding['rule_id']}`")
        return "\\n".join(lines) + "\\n"
    if target_fmt == "sarif":
        sarif_results = []
        rule_ids = sorted({finding["rule_id"] for _, _, finding in findings})
        for target_file, line_no, finding in findings:
            lvl = {"blocker": "error", "warning": "warning", "notice": "note"}.get(finding["level"], "none")
            sarif_results.append({
                "ruleId": finding["rule_id"],
                "level": lvl,
                "message": {"text": finding["message"]},
                "locations": [{
                    "physicalLocation": {
                        "artifactLocation": {"uri": target_file},
                        "region": {"startLine": line_no, "startColumn": 1},
                    }
                }],
            })
        doc = {
            "$schema": "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json",
            "version": "2.1.0",
            "runs": [{
                "tool": {
                    "driver": {
                        "name": "DeltaScope",
                        "version": "v1.3.0-fake",
                        "informationUri": "https://github.com/Fanduzi/DeltaScope",
                        "rules": [{"id": rid} for rid in rule_ids],
                    }
                },
                "results": sarif_results,
            }],
        }
        return json.dumps(doc) + "\\n"
    raise SystemExit(2)

if "__batch__" in samples:
    sample = samples["__batch__"]
    result = sample.get("report", sample) if "exit_code" in sample else sample
    explicit_exit = sample.get("exit_code")
    stderr_text = sample.get("stderr", "")
    if stderr_text and not stderr_text.endswith("\\n"):
        stderr_text += "\\n"
    if result is None:
        if stderr_text:
            sys.stderr.write(stderr_text)
        raise SystemExit(int(explicit_exit if explicit_exit is not None else 2))
else:
    result, explicit_exit, stderr_text = combine_samples(target_files)
    if result is None:
        if stderr_text:
            sys.stderr.write(stderr_text)
        raise SystemExit(int(explicit_exit or 2))

for out_fmt, out_path in output_files:
    Path(out_path).write_text(render_format(out_fmt, result), encoding="utf-8")

sys.stdout.write(render_format(fmt, result))
if stderr_text:
    sys.stderr.write(stderr_text)

if explicit_exit:
    raise SystemExit(int(explicit_exit))

findings = list(result.get("global_findings") or [])
for statement in (result.get("statements") or []):
    findings.extend(statement.get("findings") or [])

ranks = {"notice": 0, "warning": 1, "blocker": 2}
threshold = {"none": None, "notice": 0, "warning": 1, "blocker": 2}[fail_on]
worst = max((ranks[finding["level"]] for finding in findings), default=-1)
has_gaps = any(statement.get("evidence_gaps") for statement in (result.get("statements") or []))
if has_gaps:
    worst = max(worst, ranks["warning"])
has_unsupported = bool(result.get("unsupported"))
raise SystemExit(int(has_unsupported or (threshold is not None and worst >= threshold)))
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


def extract_step_block(text, step_id):
    lines = text.splitlines()
    start = next(i for i, line in enumerate(lines) if line.strip() == "id: " + step_id)
    block_start = start
    while block_start > 0 and not lines[block_start].startswith("    - name: "):
        block_start -= 1
    end = start + 1
    while end < len(lines) and not lines[end].startswith("    - name: "):
        end += 1
    return "\n".join(lines[block_start:end])


def load_numeric_sort_key():
    body = extract_run(ACTION.read_text(encoding="utf-8"), "audit")
    match = re.search(
        r"(def numeric_sort_key\(path\):.*?\n)(?=\ndef |\n        def |\Z)",
        body,
        re.DOTALL,
    )
    assert match is not None, "numeric_sort_key not found in action.yml"
    namespace = {"re": re}
    exec(match.group(1), namespace)
    return namespace["numeric_sort_key"]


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
        self.tool_cache = Path(self.tmp) / "toolcache"
        self.root.mkdir()
        self.runner.mkdir()
        self.tool_cache.mkdir()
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
        for name in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY",
                     "http_proxy", "https_proxy", "all_proxy",
                     "RUNNER_TOOL_CACHE", "GITHUB_ACTION_REF", "GH_TOKEN"):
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
        for key, value in values.items():
            if value is None:
                env.pop(key, None)
            else:
                env[key] = value
        return env

    def set_sample(self, reports):
        self.sample.write_text(json.dumps(reports), encoding="utf-8")
        for name in reports:
            if name.startswith("__"):
                continue
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("select 1;\n", encoding="utf-8")

    def calls(self):
        text = self.log.read_text(encoding="utf-8")
        return [json.loads(line) for line in text.splitlines() if line.strip()]

    def audit_calls(self):
        return [args for args in self.calls() if args and args[0] == "audit"]

    def config_lint_calls(self):
        return [args for args in self.calls() if len(args) >= 2 and args[0] == "config" and args[1] == "lint"]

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
        self.assertEqual(set(self.inputs), set(REQUIRED_INPUTS))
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
        self.assertIn("false | true | strict", self.inputs["config-lint"]["description"])
        self.assertIn("SARIF 2.1.0", self.inputs["sarif-file"]["description"])
        self.assertEqual(set(self.outputs), set(REQUIRED_OUTPUTS))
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
        resolve_block = extract_step_block(self.text, "resolve-version")
        self.assertIn("DS_ACTION_REF: '${{ github.action_ref }}'", resolve_block)
        self.assertIn("GH_TOKEN: '${{ inputs.token }}'", resolve_block)

        resolve = extract_run(self.text, "resolve-version")
        self.assertIn("releases/latest", resolve)
        self.assertEqual(resolve.count("curl -fsSL --connect-timeout 15 --max-time 60"), 2)
        self.assertEqual(resolve.count("2>/dev/null"), 3)
        self.assertIn(r"^v[0-9]+\.[0-9]+\.[0-9]+$", resolve)
        self.assertIn("DS_ACTION_REF", resolve)

        install = extract_run(self.text, "install")
        for token in ("Linux", "Darwin", "x86_64", "aarch64|arm64", "GITHUB_PATH",
                      "binary=", "RUNNER_TOOL_CACHE", ".complete", "cache-hit="):
            self.assertIn(token, install)
        self.assertIn("curl -fsSL --connect-timeout 15 --max-time 60", install)

        audit_block = extract_step_block(self.text, "audit")
        self.assertIn("DS_CONFIG_LINT: '${{ inputs.config-lint }}'", audit_block)
        self.assertIn("DS_SARIF_FILE: '${{ inputs.sarif-file }}'", audit_block)
        self.assertIn("DS_VERSION: '${{ steps.resolve-version.outputs.version }}'", audit_block)

        audit = extract_run(self.text, "audit")
        for token in ("--output-file", "github-actions", "github-summary", "sarif=",
                      "config", "lint", "GITHUB_STEP_SUMMARY",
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


class ResolveVersionStepTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.body = extract_run(ACTION.read_text(encoding="utf-8"), "resolve-version")

    def _install_fake_curl(self, workspace, behavior):
        state = Path(workspace.tmp) / "curl_behavior.json"
        state.write_text(json.dumps(behavior), encoding="utf-8")
        curl = workspace.fake / "curl"
        curl.write_text('''#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path

args = sys.argv[1:]
cfg_content = None
if "-K" in args:
    cfg_path = args[args.index("-K") + 1]
    cfg_content = Path(cfg_path).read_text(encoding="utf-8")
url = args[-1]
with open(os.environ["FAKE_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps({"url": url, "args": args, "cfg": cfg_content}) + "\\n")

behavior = json.loads(Path(os.environ["FAKE_CURL_BEHAVIOR"]).read_text(encoding="utf-8"))
if "api.github.com" in url:
    resp = behavior.get("api", {})
    if resp.get("stderr"):
        sys.stderr.write(resp["stderr"])
    if resp.get("exit", 0) != 0:
        raise SystemExit(int(resp["exit"]))
    sys.stdout.write(resp.get("stdout", ""))
    raise SystemExit(0)

if "/releases/latest" in url:
    resp = behavior.get("redirect", {})
    if resp.get("stderr"):
        sys.stderr.write(resp["stderr"])
    if resp.get("exit", 0) != 0:
        raise SystemExit(int(resp["exit"]))
    sys.stdout.write(resp.get("stdout", ""))
    raise SystemExit(0)

raise SystemExit(22)
''', encoding="utf-8")
        curl.chmod(0o755)
        return state

    def _run_resolve(self, workspace, state, **values):
        return workspace.run_script(
            self.body,
            FAKE_CURL_BEHAVIOR=str(state),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
            **values,
        )

    def test_empty_version_auto_pins_from_action_ref_without_api_call(self):
        for env_key in ("DS_ACTION_REF", "GITHUB_ACTION_REF"):
            with self.subTest(env_key=env_key):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                state = self._install_fake_curl(workspace, {"api": {"exit": 99}})
                run = self._run_resolve(workspace, state, DS_VERSION="", **{env_key: "v1.3.0"})
                self.assertEqual(run.returncode, 0, run.stderr)
                self.assertEqual(workspace.output.read_text(encoding="utf-8"), "version=v1.3.0\n")
                self.assertEqual(workspace.calls(), [])
                self.assertIn("Resolved DeltaScope version: v1.3.0", run.stdout)

    def test_explicit_version_variants_and_precedence(self):
        cases = [
            ("v1.2.1", "v1.3.0", "v1.2.1"),
            ("1.3.0", "main", "v1.3.0"),
            (" 1.4.2 ", "", "v1.4.2"),
            (" v1.5.0 ", "v1.2.1", "v1.5.0"),
        ]
        for ds_version, action_ref, want in cases:
            with self.subTest(ds_version=ds_version, action_ref=action_ref):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                state = self._install_fake_curl(workspace, {"api": {"exit": 99}})
                run = self._run_resolve(workspace, state, DS_VERSION=ds_version, DS_ACTION_REF=action_ref)
                self.assertEqual(run.returncode, 0, run.stderr)
                self.assertEqual(workspace.output.read_text(encoding="utf-8"), f"version={want}\n")
                self.assertEqual(workspace.calls(), [])

    def test_non_semver_action_refs_and_explicit_latest_resolve_via_api_with_token(self):
        secret = "ghs_super_secret_token_value_12345"
        refs = [
            ("", "main"),
            ("", "feature/v130"),
            ("", "v1"),
            ("", "a7f8403770000000000000000000000000000000"),
            ("", "./"),
            ("", ""),
            ("latest", "v1.2.1"),
        ]
        for ds_version, action_ref in refs:
            with self.subTest(ds_version=ds_version, action_ref=action_ref):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                state = self._install_fake_curl(workspace, {
                    "api": {"exit": 0, "stdout": json.dumps({"tag_name": "v1.3.0"})},
                })
                run = self._run_resolve(
                    workspace, state,
                    DS_VERSION=ds_version, DS_ACTION_REF=action_ref, GH_TOKEN=secret,
                )
                self.assertEqual(run.returncode, 0, run.stderr)
                self.assertEqual(workspace.output.read_text(encoding="utf-8"), "version=v1.3.0\n")
                calls = workspace.calls()
                self.assertEqual(len(calls), 1)
                self.assertIn("api.github.com/repos/Fanduzi/DeltaScope/releases/latest", calls[0]["url"])
                # Token passed via -K config file, never directly in argv or logs.
                self.assertIn("-K", calls[0]["args"])
                self.assertNotIn(secret, " ".join(calls[0]["args"]))
                self.assertIn(f'Authorization: Bearer {secret}', calls[0]["cfg"])
                self.assertNotIn(secret, run.stdout + run.stderr)
                # Auth temp file must be cleaned up on exit.
                self.assertEqual(list(workspace.runner.glob("deltascope-auth.*")), [])

    def test_empty_token_latest_resolution_omits_auth_config(self):
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        state = self._install_fake_curl(workspace, {
            "api": {"exit": 0, "stdout": json.dumps({"tag_name": "v1.3.1"})},
        })
        run = self._run_resolve(workspace, state, DS_VERSION="", DS_ACTION_REF="main", GH_TOKEN="")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(workspace.output.read_text(encoding="utf-8"), "version=v1.3.1\n")
        calls = workspace.calls()
        self.assertEqual(len(calls), 1)
        self.assertNotIn("-K", calls[0]["args"])
        self.assertIsNone(calls[0]["cfg"])

    def test_api_failure_falls_back_to_redirect_without_token_or_leak(self):
        secret = "ghs_must_never_leak_on_fallback_9876"
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        state = self._install_fake_curl(workspace, {
            "api": {"exit": 22, "stderr": f"curl: 403 rate limited {secret}\n"},
            "redirect": {"exit": 0, "stdout": "https://github.com/Fanduzi/DeltaScope/releases/tag/v1.3.2"},
        })
        run = self._run_resolve(workspace, state, DS_VERSION="", DS_ACTION_REF="main", GH_TOKEN=secret)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(workspace.output.read_text(encoding="utf-8"), "version=v1.3.2\n")
        calls = workspace.calls()
        self.assertEqual(len(calls), 2)
        self.assertIn("api.github.com", calls[0]["url"])
        self.assertIn("github.com/Fanduzi/DeltaScope/releases/latest", calls[1]["url"])
        self.assertIsNone(calls[1]["cfg"])
        self.assertNotIn("-K", calls[1]["args"])
        self.assertNotIn(secret, run.stdout + run.stderr)
        self.assertEqual(list(workspace.runner.glob("deltascope-auth.*")), [])

    def test_both_api_and_redirect_failure_exits_without_leaking_token(self):
        secret = "ghs_secret_on_total_failure_555"
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        state = self._install_fake_curl(workspace, {
            "api": {"exit": 22, "stderr": f"401 {secret}\n"},
            "redirect": {"exit": 22, "stderr": "network down\n"},
        })
        run = self._run_resolve(workspace, state, DS_VERSION="latest", GH_TOKEN=secret)
        self.assertEqual(run.returncode, 1)
        self.assertIn("Could not resolve a stable DeltaScope release", run.stderr)
        self.assertNotIn(secret, run.stdout + run.stderr)
        self.assertEqual(workspace.output.read_text(encoding="utf-8"), "")
        self.assertEqual(list(workspace.runner.glob("deltascope-auth.*")), [])

    def test_invalid_explicit_version_rejected_without_network_call(self):
        for bad in ("main", "v1.2", "v1.3.0-rc.1", "../evil", "v1.2.3/extra"):
            with self.subTest(bad=bad):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                state = self._install_fake_curl(workspace, {"api": {"exit": 99}})
                run = self._run_resolve(workspace, state, DS_VERSION=bad, DS_ACTION_REF="v1.3.0")
                self.assertEqual(run.returncode, 1)
                self.assertEqual(workspace.calls(), [])
                self.assertEqual(workspace.output.read_text(encoding="utf-8"), "")


class InstallStepTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.body = extract_run(ACTION.read_text(encoding="utf-8"), "install")

    def _host_os_arch(self):
        os_name = {"Linux": "linux", "Darwin": "darwin"}[platform.system()]
        arch = {"x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"}[platform.machine()]
        return os_name, arch

    def _write_fake_curl(self, workspace, tag):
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

    def _parse_kv_output(self, path):
        return dict(line.split("=", 1) for line in path.read_text(encoding="utf-8").splitlines() if "=" in line)

    def test_install_verifies_archive_before_extraction(self):
        os_name, arch = self._host_os_arch()
        tag = "v1.2.3"
        archive_base = f"deltascope_1.2.3_{os_name}_{arch}"
        asset = f"{archive_base}.tar.gz"
        platform_checksums = f"{archive_base}_checksums.txt"
        generic_checksums = "deltascope_1.2.3_checksums.txt"
        for mode, error in (
            ("platform", None),
            ("multicall-symlinks", None),
            ("generic", None),
            ("corrupted", "SHA-256 checksum mismatch"),
            ("missing", "Could not download release checksums"),
            ("no-entry", "Missing or invalid SHA-256 entry"),
            ("duplicate", "Missing or invalid SHA-256 entry"),
            ("symlink-binary", "must contain a regular deltascope binary"),
        ):
            with self.subTest(mode=mode):
                workspace = Workspace()
                self.addCleanup(workspace.cleanup)
                release = workspace.root / "release"
                release.mkdir()
                archive = release / asset
                binary = workspace.fake / "deltascope"
                with tarfile.open(archive, "w:gz") as package:
                    if mode == "symlink-binary":
                        info = tarfile.TarInfo(name="deltascope")
                        info.type = tarfile.SYMTYPE
                        info.linkname = "/etc/passwd"
                        package.addfile(info)
                    else:
                        package.add(binary, arcname="deltascope")
                        if mode == "multicall-symlinks":
                            for alias in ("deltascope-mcp", "deltascope-server"):
                                link = tarfile.TarInfo(name=alias)
                                link.type = tarfile.SYMTYPE
                                link.linkname = "deltascope"
                                package.addfile(link)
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

                self._write_fake_curl(workspace, tag)
                github_path = workspace.runner / "path"
                run = workspace.run_script(
                    self.body,
                    DS_VERSION=tag,
                    RUNNER_TOOL_CACHE=str(workspace.tool_cache),
                    GITHUB_PATH=str(github_path),
                    PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
                )
                downloads = [asset, platform_checksums]
                if mode in ("generic", "missing"):
                    downloads.append(generic_checksums)
                self.assertEqual(workspace.log.read_text(encoding="utf-8").splitlines(), downloads)
                install_dir = workspace.tool_cache / "deltascope" / "1.2.3" / arch
                installed = install_dir / "deltascope"
                marker = Path(f"{install_dir}.complete")
                if error is None:
                    self.assertEqual(run.returncode, 0, run.stderr)
                    self.assertEqual(installed.read_bytes(), binary.read_bytes())
                    self.assertTrue(marker.is_file())
                    out_kv = self._parse_kv_output(workspace.output)
                    self.assertEqual(out_kv, {"binary": str(installed), "cache-hit": "false"})
                    self.assertEqual(github_path.read_text(encoding="utf-8"), f"{install_dir}\n")
                else:
                    self.assertNotEqual(run.returncode, 0)
                    self.assertIn(error, run.stderr)
                    self.assertFalse(installed.exists())
                    self.assertFalse(marker.exists())
                    self.assertFalse(github_path.exists())
                    self.assertEqual(workspace.output.read_text(encoding="utf-8"), "")
                self.assertEqual(list(workspace.runner.glob("deltascope-install.*")), [])
                if install_dir.exists():
                    self.assertEqual(list(install_dir.glob(".deltascope.*")), [])

    def test_runner_tool_cache_hit_skips_download_and_recovers_missing_marker(self):
        os_name, arch = self._host_os_arch()
        tag = "v1.3.0"
        archive_base = f"deltascope_1.3.0_{os_name}_{arch}"
        asset = f"{archive_base}.tar.gz"
        platform_checksums = f"{archive_base}_checksums.txt"

        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        release = workspace.root / "release"
        release.mkdir()
        archive = release / asset
        binary = workspace.fake / "deltascope"
        with tarfile.open(archive, "w:gz") as package:
            package.add(binary, arcname="deltascope")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (release / platform_checksums).write_text(f"{digest}  {asset}\n", encoding="ascii")
        self._write_fake_curl(workspace, tag)

        install_dir = workspace.tool_cache / "deltascope" / "1.3.0" / arch
        installed = install_dir / "deltascope"
        marker = Path(f"{install_dir}.complete")
        github_path = workspace.runner / "path"

        # Cold install populates cache and writes .complete marker.
        run1 = workspace.run_script(
            self.body,
            DS_VERSION=tag,
            RUNNER_TOOL_CACHE=str(workspace.tool_cache),
            GITHUB_PATH=str(github_path),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
        )
        self.assertEqual(run1.returncode, 0, run1.stderr)
        self.assertEqual(workspace.log.read_text(encoding="utf-8").splitlines(), [asset, platform_checksums])
        self.assertEqual(self._parse_kv_output(workspace.output), {"binary": str(installed), "cache-hit": "false"})
        self.assertTrue(marker.is_file())

        # Warm cache hit must not call curl at all.
        workspace.log.write_text("", encoding="utf-8")
        workspace.output.write_text("", encoding="utf-8")
        github_path.write_text("", encoding="utf-8")
        run2 = workspace.run_script(
            self.body,
            DS_VERSION=tag,
            RUNNER_TOOL_CACHE=str(workspace.tool_cache),
            GITHUB_PATH=str(github_path),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
        )
        self.assertEqual(run2.returncode, 0, run2.stderr)
        self.assertEqual(workspace.log.read_text(encoding="utf-8").splitlines(), [])
        self.assertEqual(self._parse_kv_output(workspace.output), {"binary": str(installed), "cache-hit": "true"})
        self.assertEqual(github_path.read_text(encoding="utf-8"), f"{install_dir}\n")
        self.assertIn("Using cached DeltaScope v1.3.0", run2.stdout)

        # Removing .complete marker (e.g. crashed prior install) forces fresh download.
        marker.unlink()
        installed.write_bytes(b"truncated")
        workspace.log.write_text("", encoding="utf-8")
        workspace.output.write_text("", encoding="utf-8")
        run3 = workspace.run_script(
            self.body,
            DS_VERSION=tag,
            RUNNER_TOOL_CACHE=str(workspace.tool_cache),
            GITHUB_PATH=str(github_path),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
        )
        self.assertEqual(run3.returncode, 0, run3.stderr)
        self.assertEqual(workspace.log.read_text(encoding="utf-8").splitlines(), [asset, platform_checksums])
        self.assertEqual(installed.read_bytes(), binary.read_bytes())
        self.assertTrue(marker.is_file())
        self.assertEqual(self._parse_kv_output(workspace.output), {"binary": str(installed), "cache-hit": "false"})

    def test_install_falls_back_to_runner_temp_when_tool_cache_unset_and_rejects_bad_version(self):
        os_name, arch = self._host_os_arch()
        tag = "v1.3.0"
        archive_base = f"deltascope_1.3.0_{os_name}_{arch}"
        asset = f"{archive_base}.tar.gz"

        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        release = workspace.root / "release"
        release.mkdir()
        archive = release / asset
        binary = workspace.fake / "deltascope"
        with tarfile.open(archive, "w:gz") as package:
            package.add(binary, arcname="deltascope")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (release / f"{archive_base}_checksums.txt").write_text(f"{digest}  {asset}\n", encoding="ascii")
        self._write_fake_curl(workspace, tag)

        github_path = workspace.runner / "path"
        run = workspace.run_script(
            self.body,
            DS_VERSION=tag,
            RUNNER_TOOL_CACHE=None,
            GITHUB_PATH=str(github_path),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        expected = workspace.runner / "deltascope" / "1.3.0" / arch / "deltascope"
        self.assertTrue(expected.is_file())
        self.assertEqual(self._parse_kv_output(workspace.output)["binary"], str(expected))

        bad_run = workspace.run_script(
            self.body,
            DS_VERSION="../evil",
            GITHUB_PATH=str(github_path),
            PATH=f"{workspace.fake}{os.pathsep}{os.environ['PATH']}",
        )
        self.assertNotEqual(bad_run.returncode, 0)
        self.assertIn("Invalid DeltaScope version", bad_run.stderr)


class NumericSortKeyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.sort_key = staticmethod(load_numeric_sort_key())

    def test_aligns_with_go_compare_paths_numeric_boundaries(self):
        # Exact sample aligned with internal/interfaces/cli/audit_sort_git_diff_test.go
        sample = [
            "migrations/seed.sql",
            "migrations/999999999999999999999999_overflow.sql",
            "migrations/18446744073709551616_uint64_plus_one.sql",
            "migrations/18446744073709551615_uint64_max.sql",
            "migrations/00010_ten.sql",
            "migrations/00009_nine.sql",
            "migrations/0008_eight.sql",
            "migrations/0001_one_b.sql",
            "migrations/00001_one_a.sql",
            "migrations/1.up.sql",
            "migrations/10-dash-not-numeric.sql",
            "migrations/002_two.sql",
            "migrations/\u0662_arabic_digit.sql",
            "alpha/10_tenth.sql",
            "alpha/002_second.sql",
            "0010_root.sql",
            "0002_root.sql",
            "seed_root.sql",
        ]
        ordered = sorted(sample, key=self.sort_key)
        self.assertEqual(ordered, [
            "0002_root.sql",
            "0010_root.sql",
            "seed_root.sql",
            "alpha/002_second.sql",
            "alpha/10_tenth.sql",
            "migrations/00001_one_a.sql",
            "migrations/0001_one_b.sql",
            "migrations/1.up.sql",
            "migrations/002_two.sql",
            "migrations/0008_eight.sql",
            "migrations/00009_nine.sql",
            "migrations/00010_ten.sql",
            "migrations/18446744073709551615_uint64_max.sql",
            "migrations/10-dash-not-numeric.sql",
            "migrations/18446744073709551616_uint64_plus_one.sql",
            "migrations/999999999999999999999999_overflow.sql",
            "migrations/seed.sql",
            "migrations/\u0662_arabic_digit.sql",
        ])

    def test_backslashes_and_root_slash_paths(self):
        self.assertEqual(
            self.sort_key(r"db\migrations\0009_a.sql"),
            self.sort_key("db/migrations/0009_a.sql"),
        )
        self.assertLess(self.sort_key("/0002_a.sql"), self.sort_key("/0010_b.sql"))
        self.assertLess(self.sort_key("/0010_b.sql"), self.sort_key("/seed.sql"))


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
            "DS_VERSION": "v1.3.0",
            "DS_FILES": "*.sql",
            "DS_DIALECT": "mysql",
            "DS_PRESET": "",
            "DS_TARGET_VERSION": "",
            "DS_FAIL_ON": "blocker",
            "DS_CONFIG": "",
            "DS_CONFIG_LINT": "false",
            "DS_ANNOTATIONS": "true",
            "DS_SARIF_FILE": "",
        }
        base.update(values)
        return self.workspace.run_script(self.body, **base)

    def outputs(self):
        lines = self.workspace.output.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(lines), 3, f"unexpected GITHUB_OUTPUT lines: {lines}")
        self.assertRegex(lines[0], r"^has-issues=(true|false)$")
        self.assertTrue(lines[1].startswith("result="))
        self.assertTrue(lines[2].startswith("sarif-file="))
        return (
            lines[0].split("=", 1)[1],
            json.loads(lines[1].split("=", 1)[1]),
            lines[2].split("=", 1)[1],
        )

    def _output_file_formats(self, args):
        formats = []
        for idx, token in enumerate(args):
            if token == "--output-file":
                formats.append(args[idx + 1].split("=", 1)[0])
        return formats

    def test_blocker_space_filename_annotations_single_pass_and_comment(self):
        run = self.run_audit(DS_FILES="'blocked file.sql'\nok.sql", DS_ANNOTATIONS="True")
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "")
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

        # Single-pass invariant: independent multi-file mode calls deltascope audit ONCE.
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        call = calls[0]
        self.assertEqual(call[call.index("--format") + 1], "json")
        self.assertEqual(call[call.index("--order") + 1], "independent")
        self.assertEqual(call[call.index("--sort") + 1], "lexical")
        self.assertEqual(self._output_file_formats(call), ["github-summary", "github-actions"])
        file_values = [call[i + 1] for i, token in enumerate(call) if token == "--file"]
        self.assertEqual(file_values, ["blocked file.sql", "ok.sql"])

        summary = self.workspace.summary.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Review", summary)
        self.assertIn("## Files", summary)
        self.assertIn("blocked file.sql", summary)
        self.assertIn("ok.sql", summary)
        self.assertIn("## Action Summary", summary)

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
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "false")
        self.assertEqual(sarif_out, "")
        self.assertEqual([item["file"] for item in results], ["migrations/2026 add index.sql"])
        self.assertEqual(run.stdout.strip(), "")
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        args = calls[0]
        self.assertEqual(args[args.index("--dialect") + 1], "postgresql")
        self.assertEqual(args[args.index("--preset") + 1], "safety")
        self.assertEqual(args[args.index("--target-version") + 1], "17.0.0")
        self.assertEqual(args[args.index("--format") + 1], "json")
        self.assertEqual(self._output_file_formats(args), ["github-summary"])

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
        has_issues, results, _ = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(results[0]["verdict"], "review")
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        call = calls[0]
        self.assertEqual(call[call.index("--config") + 1], "deltascope.yaml")
        self.assertEqual(self.workspace.config_lint_calls(), [])
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("- [warning] ddl.index.key&#95;length.max&#95;bytes.require: index key length", comment)

    def test_invalid_quoted_files_input_fails_cleanly(self):
        run = self.run_audit(DS_FILES="'unterminated")
        self.assertEqual(run.returncode, 1)
        self.assertIn("Invalid files input", run.stderr)

    def test_no_matches_is_clean_and_writes_minimal_sarif_when_configured(self):
        run = self.run_audit(DS_FILES="missing/*.sql", DS_SARIF_FILE="reports/empty.sarif")
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual((has_issues, results, sarif_out), ("false", [], "reports/empty.sarif"))
        self.assertEqual(self.workspace.audit_calls(), [])
        self.assertIn("No files matched", self.workspace.summary.read_text(encoding="utf-8"))
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audited files: 0", comment)
        sarif_path = self.workspace.root / "reports/empty.sarif"
        self.assertTrue(sarif_path.is_file())
        sarif_doc = json.loads(sarif_path.read_text(encoding="utf-8"))
        self.assertEqual(sarif_doc["version"], "2.1.0")
        self.assertEqual(len(sarif_doc["runs"]), 1)
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["name"], "DeltaScope")
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["version"], "v1.3.0")
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["rules"], [])
        self.assertEqual(sarif_doc["runs"][0]["results"], [])

    def test_no_matches_without_sarif_leaves_sarif_output_empty(self):
        run = self.run_audit(DS_FILES="missing/*.sql")
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual((has_issues, results, sarif_out), ("false", [], ""))

    def test_invalid_annotations_fail_before_auditing(self):
        run = self.run_audit(DS_ANNOTATIONS="yes")
        self.assertEqual(run.returncode, 2)
        self.assertIn("annotations", run.stderr)
        self.assertEqual(run.stdout, "")
        self.assertEqual(self.workspace.calls(), [])
        self.assertEqual(self.workspace.output.read_text(encoding="utf-8"), "")
        self.assertEqual(self.workspace.summary.read_text(encoding="utf-8"), "")
        self.assertFalse(self.workspace.comment.exists())

    def test_invalid_fail_on_skips_renderers_and_sarif_and_logs_stderr_only(self):
        run = self.run_audit(DS_FILES="ok.sql", DS_FAIL_ON="invalid", DS_SARIF_FILE="reports/fail.sarif")
        self.assertEqual(run.returncode, 2)
        self.assertEqual(run.stderr, "invalid fail-on: private diagnostic\n")
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][calls[0].index("--format") + 1], "json")
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "")
        self.assertFalse((self.workspace.root / "reports/fail.sarif").exists())
        self.assertEqual(results, [{"file": "ok.sql", "exit_code": 2, "verdict": None,
                                    "coverage": None, "summary": None, "findings": []}])
        summary = self.workspace.summary.read_text(encoding="utf-8")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audit summary unavailable (CLI exit 2).", summary)
        self.assertIn("| ok.sql | Error (exit 2) |", comment)
        for surface in (run.stdout, summary, comment, json.dumps(results)):
            self.assertNotIn("No findings.", surface)
            self.assertNotIn("private diagnostic", surface)

    def test_exit_code_precedence_partial_and_internal_abort(self):
        self.workspace.set_sample({
            "a-internal.sql": {"exit_code": 3, "stderr": "internal diagnostic", "report": None},
            "z-partial.sql": {"exit_code": 2, "stderr": "partial diagnostic",
                              "report": result("review", "incomplete", 0, 1, 0, [])},
            "blocked file.sql": SAMPLE["blocked file.sql"],
            "ok.sql": SAMPLE["ok.sql"],
        })
        # Renderable parse error preserves sibling files in a single pass.
        run = self.run_audit(DS_FILES="z-partial.sql 'blocked file.sql' ok.sql", DS_SARIF_FILE="out/partial.sarif")
        self.assertEqual(run.returncode, 2)
        self.assertEqual(len(self.workspace.audit_calls()), 1)
        self.assertIn("partial diagnostic", run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "out/partial.sarif")
        self.assertTrue((self.workspace.root / "out/partial.sarif").is_file())
        self.assertEqual([item["exit_code"] for item in results], [1, 0, 2])
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("| z-partial.sql | review (exit 2) | 0 | 1 | 0 | incomplete |", comment)
        for surface in (run.stdout, comment, json.dumps(results),
                        self.workspace.summary.read_text(encoding="utf-8")):
            self.assertNotIn("diagnostic", surface)

        # Runtime exit 3 aborts batch fail-closed without writing SARIF or leaking stderr.
        self.workspace.output.write_text("", encoding="utf-8")
        self.workspace.summary.write_text("", encoding="utf-8")
        self.workspace.log.write_text("", encoding="utf-8")
        run3 = self.run_audit(DS_FILES="*.sql", DS_SARIF_FILE="out/internal.sarif")
        self.assertEqual(run3.returncode, 3)
        self.assertEqual(len(self.workspace.audit_calls()), 1)
        self.assertIn("internal diagnostic", run3.stderr)
        has_issues3, results3, sarif_out3 = self.outputs()
        self.assertEqual(has_issues3, "true")
        self.assertEqual(sarif_out3, "")
        self.assertFalse((self.workspace.root / "out/internal.sarif").exists())
        self.assertEqual(results3, [{"file": "(batch)", "exit_code": 3, "verdict": None,
                                     "coverage": None, "summary": None, "findings": []}])
        comment3 = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("| (batch) | Error (exit 3) |", comment3)
        for surface in (run3.stdout, comment3, json.dumps(results3),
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
        self.assertEqual(len(self.workspace.audit_calls()), 1)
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

    def test_file_table_cap_prioritizes_problem_files_in_single_pass(self):
        sample = {f"clean-{i:02}.sql": SAMPLE["ok.sql"] for i in range(51)}
        sample.update({
            "z-review.sql": result("review", "unverified", 0, 0, 0, []),
            "z-reject.sql": SAMPLE["blocked file.sql"],
            "z-error.sql": {"exit_code": 2, "stderr": "parse failure",
                            "report": result("review", "incomplete", 0, 0, 0, [])},
        })
        self.workspace.set_sample(sample)
        run = self.run_audit(DS_FILES="clean-*.sql z-*.sql", DS_ANNOTATIONS="false")
        self.assertEqual(run.returncode, 2, run.stderr)
        # 54 files audited in ONE CLI invocation instead of 3*54=162!
        self.assertEqual(len(self.workspace.audit_calls()), 1)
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
        self.assertEqual(len(self.workspace.audit_calls()), 1)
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
        existing_dir = self.workspace.root / "existing-dir"
        existing_dir.mkdir()
        for key, bad_value, expected_token in (
            ("DS_MIGRATION_FORMAT", "liquibase", "migration-format"),
            ("DS_ORDER", "parallel", "order"),
            ("DS_SORT", "natural", "sort"),
            ("DS_GIT_DIFF", "--output=/tmp/x", "git-diff"),
            ("DS_GIT_DIFF", "main\nHEAD", "git-diff"),
            ("DS_GIT_DIFF", "main\r", "git-diff"),
            ("DS_CONFIG_LINT", "warn", "config-lint"),
            ("DS_CONFIG_LINT", "yes", "config-lint"),
            ("DS_SARIF_FILE", "-leading-dash.sarif", "sarif-file"),
            ("DS_SARIF_FILE", "bad\npath.sarif", "sarif-file"),
            ("DS_SARIF_FILE", "bad\rpath.sarif", "sarif-file"),
            ("DS_SARIF_FILE", "reports/", "sarif-file"),
            ("DS_SARIF_FILE", "existing-dir", "sarif-file"),
            ("DS_SARIF_FILE", "ok.sql/out.sarif", "sarif-file"),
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
                self.assertEqual(self.workspace.calls(), [])
                self.assertEqual(self.workspace.output.read_text(encoding="utf-8"), "")
                self.assertEqual(self.workspace.summary.read_text(encoding="utf-8"), "")
                self.assertFalse(self.workspace.comment.exists())

    def test_migration_format_and_numeric_sort_in_independent_single_pass(self):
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
        has_issues, results, _ = self.outputs()
        self.assertEqual(has_issues, "false")
        self.assertEqual([item["file"] for item in results], [
            "db/migrations/0001_first.sql",
            "db/migrations/0008_eighth.sql",
            "db/migrations/00009_ninth.sql",
            "db/migrations/00010_tenth.sql",
        ])
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        args = calls[0]
        self.assertEqual(args[args.index("--order") + 1], "independent")
        self.assertEqual(args[args.index("--sort") + 1], "numeric")
        self.assertEqual(args[args.index("--migration-format") + 1], "goose")

    def test_ordered_git_diff_batch_mode_single_pass_with_sarif(self):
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
            DS_SARIF_FILE="artifacts/security/deltascope.sarif",
        )
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "artifacts/security/deltascope.sarif")
        self.assertEqual([item["file"] for item in results], [
            "db/migrations/00009_add_col.sql",
            "db/migrations/00010_bad_delete.sql",
        ])
        self.assertEqual([item["exit_code"] for item in results], [0, 1])
        self.assertNotIn("secret_users", json.dumps(results))
        self.assertIn("::error file=db/migrations/00010_bad_delete.sql,line=7,col=1", run.stdout)

        # Single-pass invariant: ordered + git-diff + annotations + summary + sarif in ONE call.
        calls = self.workspace.audit_calls()
        self.assertEqual(len(calls), 1)
        json_args = calls[0]
        self.assertEqual(json_args[json_args.index("--format") + 1], "json")
        self.assertEqual(self._output_file_formats(json_args),
                         ["github-summary", "github-actions", "sarif"])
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

        sarif_path = self.workspace.root / "artifacts/security/deltascope.sarif"
        self.assertTrue(sarif_path.is_file())
        sarif_doc = json.loads(sarif_path.read_text(encoding="utf-8"))
        self.assertEqual(sarif_doc["version"], "2.1.0")
        self.assertEqual(len(sarif_doc["runs"][0]["results"]), 1)
        self.assertEqual(sarif_doc["runs"][0]["results"][0]["ruleId"], "dml.where.require")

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

    def test_git_diff_zero_changed_sql_passes_cleanly_with_sarif(self):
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
        run = self.run_audit(
            DS_FILES="db/migrations/*.sql", DS_ORDER="ordered",
            DS_GIT_DIFF="origin/main...HEAD", DS_SARIF_FILE="reports/zero.sarif",
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual((has_issues, results, sarif_out), ("false", [], "reports/zero.sarif"))
        self.assertEqual(len(self.workspace.audit_calls()), 1)
        sarif_doc = json.loads((self.workspace.root / "reports/zero.sarif").read_text(encoding="utf-8"))
        self.assertEqual(sarif_doc["version"], "2.1.0")
        self.assertEqual(sarif_doc["runs"][0]["results"], [])
        self.assertIn("No changed SQL files matched", self.workspace.summary.read_text(encoding="utf-8"))
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Audit — Passed", comment)
        self.assertIn("- Audited files: 0", comment)
        self.assertIn("| No changed SQL files matched | — | — | — | — | — |", comment)

    def test_git_diff_cli_error_fails_closed_without_sarif_or_leaking_stderr(self):
        self.workspace.set_sample({
            "db/migrations/0001_init.sql": SAMPLE["ok.sql"],
            "__batch__": {"exit_code": 2, "stderr": "git diff failed: private rev", "report": None},
        })
        run = self.run_audit(
            DS_FILES="db/migrations/*.sql", DS_GIT_DIFF="bad..range",
            DS_SARIF_FILE="reports/bad-diff.sarif",
        )
        self.assertEqual(run.returncode, 2)
        self.assertIn("git diff failed: private rev", run.stderr)
        has_issues, results, sarif_out = self.outputs()
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "")
        self.assertFalse((self.workspace.root / "reports/bad-diff.sarif").exists())
        self.assertEqual(results[0]["exit_code"], 2)
        self.assertIsNone(results[0]["verdict"])
        summary = self.workspace.summary.read_text(encoding="utf-8")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn("Audit summary unavailable (CLI exit 2).", summary)
        self.assertIn("| git-diff:bad..range | Error (exit 2) |", comment)
        for surface in (run.stdout, summary, comment, json.dumps(results)):
            self.assertNotIn("private rev", surface)

    def test_config_lint_modes_and_skip_without_config(self):
        # 1. config-lint=true without config prints skip note and continues audit.
        run_skip = self.run_audit(DS_FILES="ok.sql", DS_CONFIG="", DS_CONFIG_LINT="true")
        self.assertEqual(run_skip.returncode, 0, run_skip.stderr)
        self.assertIn("No config file specified; skipping config lint.", run_skip.stdout)
        self.assertEqual(self.workspace.config_lint_calls(), [])
        self.assertEqual(len(self.workspace.audit_calls()), 1)

        # 2. config-lint=true with config and preset passes --file and --preset without --strict.
        self.workspace.output.write_text("", encoding="utf-8")
        self.workspace.summary.write_text("", encoding="utf-8")
        self.workspace.log.write_text("", encoding="utf-8")
        run_true = self.run_audit(
            DS_FILES="ok.sql", DS_CONFIG="deltascope.yaml",
            DS_PRESET="safety", DS_CONFIG_LINT=" True ",
        )
        self.assertEqual(run_true.returncode, 0, run_true.stderr)
        lint_calls = self.workspace.config_lint_calls()
        self.assertEqual(lint_calls, [["config", "lint", "--file", "deltascope.yaml", "--preset", "safety"]])
        self.assertEqual(len(self.workspace.audit_calls()), 1)

        # 3. config-lint=strict passes --strict and runs audit when lint passes.
        self.workspace.output.write_text("", encoding="utf-8")
        self.workspace.summary.write_text("", encoding="utf-8")
        self.workspace.log.write_text("", encoding="utf-8")
        run_strict = self.run_audit(
            DS_FILES="ok.sql", DS_CONFIG="deltascope.yaml",
            DS_CONFIG_LINT=" STRICT ",
        )
        self.assertEqual(run_strict.returncode, 0, run_strict.stderr)
        self.assertEqual(self.workspace.config_lint_calls(),
                         [["config", "lint", "--file", "deltascope.yaml", "--strict"]])
        self.assertEqual(len(self.workspace.audit_calls()), 1)

    def test_config_lint_failure_aborts_audit_without_leaking_config_details(self):
        sample = dict(SAMPLE)
        sample["__config_lint__"] = {
            "exit_code": 2,
            "stdout": "Config OK with warnings\n- secret_rule_name replaces the whole rule policy\n",
            "stderr": "private local yaml path /etc/internal/secret-policy.yaml invalid param\n",
        }
        self.workspace.set_sample(sample)
        run = self.run_audit(
            DS_FILES="ok.sql",
            DS_CONFIG="internal-secret-config.yaml",
            DS_PRESET="standard",
            DS_CONFIG_LINT="strict",
            DS_SARIF_FILE="reports/lint-failed.sarif",
        )
        self.assertEqual(run.returncode, 2)
        # Job log gets CLI output for operator debugging.
        self.assertIn("secret_rule_name", run.stdout)
        self.assertIn("secret-policy.yaml", run.stderr)
        # SQL audit must NOT run and SARIF must NOT be written.
        self.assertEqual(len(self.workspace.config_lint_calls()), 1)
        self.assertEqual(self.workspace.audit_calls(), [])
        self.assertFalse((self.workspace.root / "reports/lint-failed.sarif").exists())

        has_issues, results, sarif_out = self.outputs()
        self.assertEqual((has_issues, results, sarif_out), ("true", [], ""))

        expected_msg = "Policy config lint failed (CLI exit 2). See the job log for details."
        summary = self.workspace.summary.read_text(encoding="utf-8")
        comment = self.workspace.comment.read_text(encoding="utf-8")
        self.assertIn(expected_msg, summary)
        self.assertTrue(comment.startswith(MARKER))
        self.assertIn("## DeltaScope SQL Audit — Failed", comment)
        self.assertIn("- Preset: standard", comment)
        self.assertIn(expected_msg, comment)

        # Neither summary, PR comment, nor outputs may leak local config details or paths.
        for surface in (summary, comment, json.dumps(results)):
            for secret_text in ("secret_rule_name", "secret-policy.yaml", "internal-secret-config.yaml", "invalid param"):
                self.assertNotIn(secret_text, surface)


class RealCLISmokeTest(unittest.TestCase):
    """End-to-end smoke tests executing action.yml's audit step with a real compiled deltascope binary."""

    @classmethod
    def setUpClass(cls):
        cls.audit_body = extract_run(ACTION.read_text(encoding="utf-8"), "audit")
        cls.build_tmp = tempfile.mkdtemp(prefix="deltascope-action-real-cli-")
        cls.binary = Path(cls.build_tmp) / "deltascope"
        env = os.environ.copy()
        env["CGO_ENABLED"] = "0"
        build = subprocess.run(
            [
                "go", "build",
                "-ldflags", "-X github.com/Fanduzi/DeltaScope/internal/interfaces/cli.Version=v1.3.0-smoke",
                "-o", str(cls.binary),
                "./cmd/deltascope",
            ],
            cwd=ROOT,
            env=env,
            capture_output=True,
            text=True,
            timeout=120,
        )
        if build.returncode != 0:
            shutil.rmtree(cls.build_tmp, ignore_errors=True)
            raise AssertionError(f"failed to build real deltascope CLI:\n{build.stdout}\n{build.stderr}")

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.build_tmp, ignore_errors=True)

    def _run_real(self, workspace, **values):
        base = {
            "DS_BINARY": str(self.binary),
            "DS_VERSION": "v1.3.0-smoke",
            "DS_FILES": "migrations/*.sql",
            "DS_DIALECT": "mysql",
            "DS_PRESET": "",
            "DS_TARGET_VERSION": "",
            "DS_FAIL_ON": "blocker",
            "DS_CONFIG": "",
            "DS_CONFIG_LINT": "false",
            "DS_ORDER": "independent",
            "DS_SORT": "numeric",
            "DS_GIT_DIFF": "",
            "DS_ANNOTATIONS": "true",
            "DS_SARIF_FILE": "",
        }
        base.update(values)
        return workspace.run_script(self.audit_body, **base)

    def _parse_outputs(self, workspace):
        lines = workspace.output.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(lines), 3, lines)
        return (
            lines[0].split("=", 1)[1],
            json.loads(lines[1].split("=", 1)[1]),
            lines[2].split("=", 1)[1],
        )

    def test_real_cli_independent_multi_file_single_pass_with_sarif(self):
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        mig = workspace.root / "migrations"
        mig.mkdir()
        (mig / "0001_init.sql").write_text(
            "CREATE TABLE users (\n"
            "  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'id',\n"
            "  name VARCHAR(64) NOT NULL COMMENT 'name'\n"
            ") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='users';\n",
            encoding="utf-8",
        )
        (mig / "0002_bad_delete.sql").write_text(
            "DELETE FROM users;\n",
            encoding="utf-8",
        )

        run = self._run_real(workspace, DS_SARIF_FILE="reports/independent.sarif")
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results, sarif_out = self._parse_outputs(workspace)
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "reports/independent.sarif")
        self.assertEqual([r["file"] for r in results], [
            "migrations/0001_init.sql",
            "migrations/0002_bad_delete.sql",
        ])
        self.assertEqual(results[0]["exit_code"], 0)
        self.assertEqual(results[1]["exit_code"], 1)
        self.assertEqual(results[1]["verdict"], "reject")
        self.assertTrue(any(f["rule_id"] == "dml.where.require" for f in results[1]["findings"]))
        self.assertNotIn("DELETE FROM users", json.dumps(results))

        self.assertIn("::error file=migrations/0002_bad_delete.sql", run.stdout)
        summary = workspace.summary.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Review", summary)
        self.assertIn("## Files", summary)
        self.assertIn("## Action Summary", summary)
        self.assertIn("dml.where.require", summary)

        sarif_doc = json.loads((workspace.root / "reports/independent.sarif").read_text(encoding="utf-8"))
        self.assertEqual(sarif_doc["version"], "2.1.0")
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["name"], "DeltaScope")
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["version"], "v1.3.0-smoke")
        self.assertTrue(any(r["ruleId"] == "dml.where.require" for r in sarif_doc["runs"][0]["results"]))

        comment = workspace.comment.read_text(encoding="utf-8")
        self.assertIn("## DeltaScope SQL Audit — Failed", comment)
        self.assertIn("migrations/0002&#95;bad&#95;delete.sql", comment)
        self.assertNotIn("DELETE FROM users", comment)

    def test_real_cli_ordered_numeric_shrink_and_sarif(self):
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        mig = workspace.root / "migrations"
        mig.mkdir()
        (mig / "0001_init.sql").write_text(
            "CREATE TABLE users (\n"
            "  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'id',\n"
            "  name VARCHAR(20) NOT NULL COMMENT 'name'\n"
            ") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='users';\n",
            encoding="utf-8",
        )
        (mig / "0008_widen.sql").write_text(
            "ALTER TABLE users MODIFY COLUMN name VARCHAR(30) NOT NULL COMMENT 'name';\n",
            encoding="utf-8",
        )
        (mig / "00009_shrink.sql").write_text(
            "ALTER TABLE users MODIFY COLUMN name VARCHAR(15) NOT NULL COMMENT 'name';\n",
            encoding="utf-8",
        )

        run = self._run_real(
            workspace,
            DS_ORDER="ordered",
            DS_SORT="numeric",
            DS_SARIF_FILE="out/ordered.sarif",
        )
        self.assertEqual(run.returncode, 1, run.stderr)
        has_issues, results, sarif_out = self._parse_outputs(workspace)
        self.assertEqual(has_issues, "true")
        self.assertEqual(sarif_out, "out/ordered.sarif")
        self.assertEqual([r["file"] for r in results], [
            "migrations/0001_init.sql",
            "migrations/0008_widen.sql",
            "migrations/00009_shrink.sql",
        ])
        self.assertTrue(any(
            f["rule_id"] == "ddl.alter.modify_column.compatibility.require"
            for f in results[2]["findings"]
        ))
        sarif_doc = json.loads((workspace.root / "out/ordered.sarif").read_text(encoding="utf-8"))
        self.assertTrue(any(
            r["ruleId"] == "ddl.alter.modify_column.compatibility.require"
            for r in sarif_doc["runs"][0]["results"]
        ))

    def test_real_cli_config_lint_true_and_strict_no_leak(self):
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)
        mig = workspace.root / "migrations"
        mig.mkdir()
        (mig / "0001_ok.sql").write_text("SELECT 1;\n", encoding="utf-8")
        # Omitting `level` on a rule override triggers a replacement-hazard lint warning.
        (workspace.root / "deltascope.yaml").write_text(
            "rules:\n"
            "  dml.where.require:\n"
            "    enabled: true\n",
            encoding="utf-8",
        )

        # config-lint=true warns in log (exit 0) and continues auditing.
        run_true = self._run_real(
            workspace,
            DS_CONFIG="deltascope.yaml",
            DS_CONFIG_LINT="true",
            DS_SARIF_FILE="out/lint-ok.sarif",
        )
        self.assertEqual(run_true.returncode, 0, run_true.stderr)
        self.assertIn("Config OK with warnings", run_true.stdout)
        has_issues, results, sarif_out = self._parse_outputs(workspace)
        self.assertEqual((has_issues, len(results), sarif_out), ("false", 1, "out/lint-ok.sarif"))
        self.assertTrue((workspace.root / "out/lint-ok.sarif").is_file())

        # config-lint=strict fails (exit 2), aborts audit, writes no SARIF, and hides details from PR comment.
        workspace.output.write_text("", encoding="utf-8")
        workspace.summary.write_text("", encoding="utf-8")
        run_strict = self._run_real(
            workspace,
            DS_CONFIG="deltascope.yaml",
            DS_CONFIG_LINT="strict",
            DS_SARIF_FILE="out/lint-strict.sarif",
        )
        self.assertEqual(run_strict.returncode, 2)
        self.assertIn("dml.where.require", run_strict.stdout)
        has_issues_s, results_s, sarif_out_s = self._parse_outputs(workspace)
        self.assertEqual((has_issues_s, results_s, sarif_out_s), ("true", [], ""))
        self.assertFalse((workspace.root / "out/lint-strict.sarif").exists())
        comment = workspace.comment.read_text(encoding="utf-8")
        summary = workspace.summary.read_text(encoding="utf-8")
        self.assertIn("Policy config lint failed (CLI exit 2). See the job log for details.", comment)
        self.assertIn("Policy config lint failed (CLI exit 2). See the job log for details.", summary)
        self.assertNotIn("dml.where.require", comment)
        self.assertNotIn("replaces the whole rule policy", comment)
        self.assertNotIn("dml.where.require", summary)

    def test_real_cli_git_diff_zero_changed_and_parse_error_and_invalid_flag(self):
        workspace = Workspace()
        self.addCleanup(workspace.cleanup)

        def git(*args):
            subprocess.run(["git", *args], cwd=workspace.root, check=True, capture_output=True, text=True)

        git("init", "-b", "main")
        git("config", "user.email", "test@example.com")
        git("config", "user.name", "DeltaScope Test")
        git("config", "commit.gpgsign", "false")
        mig = workspace.root / "migrations"
        mig.mkdir()
        (mig / "0001_init.sql").write_text("SELECT 1;\n", encoding="utf-8")
        (workspace.root / "README.md").write_text("# v1\n", encoding="utf-8")
        git("add", ".")
        git("commit", "-m", "init")
        (workspace.root / "README.md").write_text("# v2\n", encoding="utf-8")
        git("add", ".")
        git("commit", "-m", "docs only")

        run_zero = self._run_real(
            workspace,
            DS_ORDER="ordered",
            DS_GIT_DIFF="HEAD~1..HEAD",
            DS_SARIF_FILE="reports/zero-diff.sarif",
        )
        self.assertEqual(run_zero.returncode, 0, run_zero.stderr)
        has_issues, results, sarif_out = self._parse_outputs(workspace)
        self.assertEqual((has_issues, results, sarif_out), ("false", [], "reports/zero-diff.sarif"))
        sarif_doc = json.loads((workspace.root / "reports/zero-diff.sarif").read_text(encoding="utf-8"))
        self.assertEqual(sarif_doc["version"], "2.1.0")
        self.assertEqual(sarif_doc["runs"][0]["tool"]["driver"]["version"], "v1.3.0-smoke")
        self.assertEqual(sarif_doc["runs"][0]["results"], [])
        self.assertIn("No changed SQL files matched", workspace.summary.read_text(encoding="utf-8"))

        # Renderable parse error writes SARIF with parser_error and preserves sibling file.
        workspace.output.write_text("", encoding="utf-8")
        workspace.summary.write_text("", encoding="utf-8")
        (mig / "0002_bad.sql").write_text("SELECT FROM ;\n", encoding="utf-8")
        run_parse = self._run_real(
            workspace,
            DS_GIT_DIFF="",
            DS_SARIF_FILE="reports/parse-error.sarif",
        )
        self.assertEqual(run_parse.returncode, 2)
        has_issues_p, results_p, sarif_out_p = self._parse_outputs(workspace)
        self.assertEqual(has_issues_p, "true")
        self.assertEqual(sarif_out_p, "reports/parse-error.sarif")
        self.assertEqual([r["exit_code"] for r in results_p], [0, 2])
        sarif_parse = json.loads((workspace.root / "reports/parse-error.sarif").read_text(encoding="utf-8"))
        self.assertTrue(any(r["ruleId"] == "parser_error" for r in sarif_parse["runs"][0]["results"]))

        # Unrenderable CLI failure (missing config) must NOT write SARIF and keeps sarif-file output empty.
        workspace.output.write_text("", encoding="utf-8")
        workspace.summary.write_text("", encoding="utf-8")
        run_bad_cfg = self._run_real(
            workspace,
            DS_CONFIG="does-not-exist.yaml",
            DS_SARIF_FILE="reports/should-not-exist.sarif",
        )
        self.assertEqual(run_bad_cfg.returncode, 2)
        has_issues_b, _, sarif_out_b = self._parse_outputs(workspace)
        self.assertEqual((has_issues_b, sarif_out_b), ("true", ""))
        self.assertFalse((workspace.root / "reports/should-not-exist.sarif").exists())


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

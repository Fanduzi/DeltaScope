#!/usr/bin/env python3
"""Validator contract tests for scripts/ddl_golden.py.

Each test builds a synthetic-but-complete artifact in a temporary directory,
then removes or corrupts one required piece of evidence and asserts the
validator rejects it. A fully valid control artifact must pass, so the
negatives prove specific checks rather than a validator that always fails.
"""

import collections
import copy
import hashlib
import json
import pathlib
import sys
import tempfile
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import ddl_golden  # noqa: E402

MANIFEST = {
    "task_id": "TX",
    "anchors": {
        "mysqlX": {
            "service": "mysqlX",
            "container": "golden-test-mysqlX",
            "image": "mysql:9.9.9",
            "product": "mysql",
            "version_contains": "9.9.9",
            "database": "golden",
            "exec_client": ["mysql", "--defaults-extra-file=/etc/deltascope-golden-client.cnf", "-uroot"],
            "client_option_file": {
                "container_path": "/etc/deltascope-golden-client.cnf",
                "user": "root",
                "password_source": "ephemeral-run-secret",
            },
        }
    },
    "ddl_steps": [
        {
            "name": "create",
            "sql": "CREATE TABLE golden_t (id INT PRIMARY KEY)",
            "expect_rc": 0,
            "verify": [{"assert": "table exists", "sql": "SELECT COUNT(*)", "expect": "1"}],
        }
    ],
    "syntax_negative": {
        "sql": "CREATE TABLE golden_broken (",
        "expect": {"rc_nonzero": True, "error_class": "1064", "forbidden_markers": ["ERROR 1045", "Access denied"]},
    },
    "cli_audit": {"dialects": ["mysql"], "sql": "SELECT 1", "expect": {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0, "diagnostics": 0, "unsupported": 0}},
    "required_case_ids": ["TX.db.mysqlX.ddl", "TX.db.mysqlX.syntax_negative", "TX.cli.mysql"],
}

# Locked milestone baseline, independent of the editable task manifest. Mirrors
# testdata/ddl-golden/anchors-baseline.json for this synthetic task: the anchor
# set and CLI dialect coverage may not shrink even if a manifest is edited to
# match a reduced artifact.
BASELINE = {
    "required_anchors": {
        "mysqlX": {"product": "mysql", "version_contains": "9.9.9", "image": "mysql:9.9.9",
                   "expected_image_digest": "mysql@sha256:deadbeef", "platform": "linux/test64"}
    },
    "required_cli_dialects": ["mysql"],
}


def fixture_database(anchor, key, baseline=None, version=None):
    """Synthetic-but-complete anchor database record for fixture artifacts.

    Mirrors the fields the runner merges from the run-level image identity
    proof; for locked baseline anchors the digest/platform come from the
    baseline spec so fixtures stay consistent with the lock.
    """
    spec = ((baseline or {}).get("required_anchors") or {}).get(key)
    if spec is None:
        spec = ((baseline or {}).get("auxiliary_anchors") or {}).get(key)
    spec = spec or {}
    return {
        "product": anchor["product"], "image": anchor["image"],
        "image_digest": spec.get("expected_image_digest") or anchor["image"].split(":")[0] + "@sha256:stub",
        "image_id": "sha256:" + "ab" * 32,
        "container_image": "sha256:" + "ab" * 32,
        "platform": spec.get("platform") or "linux/test64",
        "container": anchor["container"], "reachable": True,
        "version": version or anchor["version_contains"],
        "schema": anchor.get("database"),
    }


def make_artifact(tmp: pathlib.Path) -> dict:
    binary = tmp / "deltascope"
    # Executable catalog stub: the validator re-runs `rules list` on the
    # recorded binary to bind generated policies to the live rule universe.
    binary.write_text(
        '#!/bin/sh\nprintf \'%s\' \'{"rules":[{"rule_id":"ddl.alter.modify_column.compatibility.require"},{"rule_id":"ddl.fake.one"},{"rule_id":"ddl.fake.two"}]}\'\n',
        encoding="utf-8",
    )
    binary.chmod(0o755)
    sha = hashlib.sha256(binary.read_bytes()).hexdigest()
    return {
        "task_id": "TX",
        "head_sha": "abc123",
        "generated_at": "2026-01-01T00:00:00+00:00",
        "cli": {"path": str(binary), "sha256": sha, "build": {"go_version": "go1.0", "built_at": "2026-01-01T00:00:00+00:00", "cgo_enabled": "0", "head_sha": "abc123"}},
        "policy_profile": {"path": str(tmp / "p.yaml"), "disabled_rules": 3, "profile": "all-rules-disabled"},
        "required_case_ids": list(MANIFEST["required_case_ids"]),
        "executed_count": 3,
        "credential_scan": {"surfaces": ["argv", "stdout", "stderr", "setup_log", "cleanup_log", "artifact_json"], "findings": []},
        "cleanup": {"compose_down_rc": 0, "compose_down_stderr": "", "residual_containers": [], "client_option_files": {"mysqlX": {"removed": True, "stderr": ""}}},
        "cases": [
            {
                "case_id": "TX.db.mysqlX.ddl",
                "kind": "db_ddl",
                "anchor": "mysqlX",
                "input_sql": [s["sql"] for s in MANIFEST["ddl_steps"]],
                "expected": {"steps": [{"name": "create", "rc": 0, "verify": [{"assert": "table exists", "sql": "SELECT COUNT(*)", "expect": "1"}]}]},
                "actual": {
                    "database": fixture_database(MANIFEST["anchors"]["mysqlX"], "mysqlX", BASELINE),
                    "steps": [{"name": "create", "sql": "CREATE TABLE golden_t (id INT PRIMARY KEY)", "rc": 0, "stdout": "", "stderr": "", "verify": [{"assert": "table exists", "sql": "SELECT COUNT(*)", "rc": 0, "output": "1", "stderr": ""}]}],
                },
                "assertions": [{"name": "a", "ok": True, "detail": "d"}],
                "status": "pass",
            },
            {
                "case_id": "TX.db.mysqlX.syntax_negative",
                "kind": "db_syntax_negative",
                "anchor": "mysqlX",
                "input_sql": MANIFEST["syntax_negative"]["sql"],
                "expected": MANIFEST["syntax_negative"]["expect"],
                "actual": {"rc": 1, "stdout": "", "stderr": "ERROR 1064 (42000): syntax error near ''", "error_class": "1064"},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}],
                "status": "pass",
            },
            {
                "case_id": "TX.cli.mysql",
                "kind": "cli_audit",
                "dialect": "mysql",
                "input_sql": MANIFEST["cli_audit"]["sql"],
                "policy_profile": "all-rules-disabled",
                "command": [str(binary), "audit", "--dialect", "mysql", "--sql", MANIFEST["cli_audit"]["sql"], "--config", str(tmp / "p.yaml"), "--format", "json"],
                "expected": MANIFEST["cli_audit"]["expect"],
                "actual": {"exit": 0, "stdout": json.dumps({"verdict": "pass", "statements": [{"findings": []}], "global_findings": [], "diagnostics": [], "unsupported": []}), "stderr": "", "parsed": {"verdict": "pass", "statements": [{"findings": []}], "global_findings": [], "diagnostics": [], "unsupported": []}},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}],
                "status": "pass",
            },
        ],
    }


def check(name, artifact, expect_failures, manifest=None, baseline=None):
    failures = ddl_golden.validate_artifact(artifact, manifest or MANIFEST,
                                            baseline=baseline if baseline is not None else BASELINE)
    has_failure = len(failures) > 0
    if expect_failures and not has_failure:
        print(f"FAIL {name}: validator accepted artifact that must be rejected")
        return False
    if not expect_failures and has_failure:
        print(f"FAIL {name}: validator rejected valid artifact: {failures}")
        return False
    matched = not expect_failures or any(expect_failures in f for f in failures)
    if not matched:
        print(f"FAIL {name}: expected failure containing {expect_failures!r}, got {failures}")
        return False
    print(f"PASS {name}")
    return True


def main():
    results = []
    with tempfile.TemporaryDirectory(prefix="ddl-golden-contract-") as td:
        tmp = pathlib.Path(td)
        base = make_artifact(tmp)

        results.append(check("valid control artifact passes", copy.deepcopy(base), ""))

        # An unchanged driver exit code and a number in DETAIL cannot substitute for the error class.
        m = copy.deepcopy(MANIFEST)
        m["ddl_steps"][0].update(expect_rc=1, error_class="1060")
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0].update(rc=1, error_class="1060")
        step = a["cases"][0]["actual"]["steps"][0]
        step.update(rc=1, stderr="ERROR 1060 (42S21): Duplicate column")
        results.append(check("DDL step with expected error class passes", a, "", manifest=m))
        step["stderr"] = "ERROR 1045 (28000): Access denied for user '1060'"
        results.append(check("DDL step with expected digits only in message rejected", a, "error class", manifest=m))
        del step["stderr"]
        results.append(check("DDL step with missing error output rejected", a, "error class", manifest=m))

        a = copy.deepcopy(base)
        a["cases"] = a["cases"][:2]
        a["executed_count"] = 2
        results.append(check("missing required case rejected", a, "not executed"))

        a = copy.deepcopy(base)
        a["cases"] = []
        a["executed_count"] = 0
        results.append(check("zero cases rejected", a, "zero executed cases"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["reachable"] = False
        a["cases"][0]["actual"]["database"]["version"] = ""
        results.append(check("unreachable required DB rejected", a, "not reachable"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["version"] = "8.8.8"
        results.append(check("version mismatch rejected", a, "version mismatch"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["image_digest"] = ""
        results.append(check("missing image digest rejected", a, "image digest"))

        # Issue #81 R2 — immutable image identity fail-closed checks.
        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["image_digest"] = "mysql@sha256:other"
        results.append(check("digest differing from locked baseline rejected", a, "!= locked"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["image_id"] = ""
        results.append(check("empty image id rejected", a, "empty image_id"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["platform"] = ""
        results.append(check("empty platform rejected", a, "empty platform"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["container_image"] = "sha256:" + "cd" * 32
        results.append(check("container image id mismatch rejected", a, "container image"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["database"]["platform"] = "linux/other"
        results.append(check("platform differing from locked baseline rejected", a, "platform"))

        a = copy.deepcopy(base)
        unlocked = {"required_anchors": {"mysqlX": {"product": "mysql", "version_contains": "9.9.9", "image": "mysql:9.9.9"}},
                    "required_cli_dialects": ["mysql"]}
        results.append(check("missing locked expected digest rejected", a, "no locked expected_image_digest", baseline=unlocked))

        # Issue #81 R2 — syntax-negative pre/post object-absence proof.
        mg = copy.deepcopy(MANIFEST)
        mg["syntax_negative"]["post_state_check"] = {"sql": "SELECT COUNT(*)", "expect": "0"}
        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["pre_query"] = {"sql": "SELECT COUNT(*)", "rc": 0, "stdout": "0", "stderr": ""}
        a["cases"][1]["actual"]["post_query"] = {"sql": "SELECT COUNT(*)", "rc": 0, "stdout": "0", "stderr": ""}
        results.append(check("valid post-state negative artifact passes", a, "", manifest=mg))

        a = copy.deepcopy(a)
        del a["cases"][1]["actual"]["pre_query"]
        results.append(check("missing pre-state record rejected", a, "pre_query", manifest=mg))

        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["pre_query"] = {"sql": "SELECT COUNT(*)", "rc": 0, "stdout": "0", "stderr": ""}
        a["cases"][1]["actual"]["post_query"] = {"sql": "SELECT COUNT(*)", "rc": 0, "stdout": "1", "stderr": ""}
        results.append(check("post-state object present rejected", a, "post_query", manifest=mg))

        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["pre_query"] = {"sql": "SELECT COUNT(*)", "rc": 1, "stdout": "", "stderr": "err"}
        a["cases"][1]["actual"]["post_query"] = {"sql": "SELECT COUNT(*)", "rc": 0, "stdout": "0", "stderr": ""}
        results.append(check("pre-state query failure rejected", a, "pre_query", manifest=mg))

        # Run-level image identity proof (issue #81 R2): each failure mode must
        # produce a blocker before fixture SQL executes, so docker inspect
        # failures or re-pointed tags can never degrade to PASS.
        def identity_probe(facts=None, digests=None, container=None, probe_baseline=None):
            good_facts = facts or {"image_id": "sha256:" + "ab" * 32, "platform": "linux/test64"}
            seen = container if container is not None else good_facts["image_id"]
            with mock.patch.object(ddl_golden, "image_facts", return_value=good_facts), \
                    mock.patch.object(ddl_golden, "image_digests",
                                      return_value=["mysql@sha256:deadbeef"] if digests is None else digests), \
                    mock.patch.object(ddl_golden, "container_image", return_value=seen):
                return ddl_golden.prove_anchor_identity(
                    MANIFEST, BASELINE if probe_baseline is None else probe_baseline)

        def probe(name, needle="", **kwargs):
            _, failures = identity_probe(**kwargs)
            if needle:
                ok = any(needle in f for f in failures)
            else:
                ok = not failures
            print(("PASS " if ok else "FAIL ") + name + ("" if ok else f": {failures}"))
            return ok

        results.append(probe("image identity proof passes on consistent evidence"))
        results.append(probe("image inspect failure blocked", "empty image id",
                             facts={"image_id": "", "platform": ""}))
        results.append(probe("resolved digest mismatch blocked", "differs from locked baseline",
                             digests=["mysql@sha256:other"]))
        results.append(probe("container image id mismatch blocked", "running container",
                             container="sha256:" + "cd" * 32))
        results.append(probe("missing container identity blocked", "unavailable", container=""))
        results.append(probe("platform mismatch blocked", "platform differs",
                             facts={"image_id": "sha256:" + "ab" * 32, "platform": "linux/other"}))
        unlocked = {"required_anchors": {"mysqlX": {"product": "mysql", "version_contains": "9.9.9", "image": "mysql:9.9.9"}},
                    "required_cli_dialects": ["mysql"]}
        results.append(probe("missing locked digest blocked", "no locked expected_image_digest",
                             probe_baseline=unlocked))

        # Issue #81 R3 — credential-safe evidence fail-closed checks.
        a = copy.deepcopy(base)
        del a["credential_scan"]
        results.append(check("missing credential_scan rejected", a, "credential_scan"))

        a = copy.deepcopy(base)
        a["credential_scan"]["findings"] = ["$.x: password-bearing argv token -pro***"]
        results.append(check("recorded credential findings rejected", a, "credential leak findings"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["steps"][0]["argv"] = ["docker", "exec", "c", "mysql", "-uroot", "-proot", "golden", "-e", "X"]
        results.append(check("inline -p password argv rejected", a, "credential leak"))

        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["stderr"] = "mysql --password=hunter2 failed"
        results.append(check("generic --password argv rejected", a, "credential leak"))

        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["stdout"] = "password=s3cr3t"
        results.append(check("password= text rejected", a, "credential leak"))

        a = copy.deepcopy(base)
        a["setup"] = {"command": ["docker", "exec", "-e", "MYSQL_PWD=root", "c"], "rc": 0, "stdout": "", "stderr": ""}
        results.append(check("fixture credential in setup log rejected", a, "credential leak"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["steps"][0]["argv"] = ["docker", "exec", "c", "mysql",
            "--defaults-extra-file=/etc/deltascope-golden-client.cnf", "-uroot", "golden", "-e", "X"]
        results.append(check("option-file argv accepted", a, ""))

        def cred_probe(name, mutate, needle):
            m = copy.deepcopy(MANIFEST)
            mutate(m["anchors"]["mysqlX"])
            failures = ddl_golden.manifest_credential_failures(m)
            ok = any(needle in f for f in failures) if needle else not failures
            print(("PASS " if ok else "FAIL ") + name + ("" if ok else f": {failures}"))
            return ok

        results.append(cred_probe("option-file manifest accepted", lambda a: None, ""))
        results.append(cred_probe("inline -p in exec_client rejected",
                                  lambda a: a["exec_client"].append("-proot"), "password-bearing"))
        results.append(cred_probe("option file without defaults-extra-file rejected",
                                  lambda a: a["exec_client"].remove(
                                      "--defaults-extra-file=/etc/deltascope-golden-client.cnf"),
                                  "defaults-extra-file"))
        results.append(cred_probe("option file missing password_source rejected",
                                  lambda a: a["client_option_file"].pop("password_source"), "missing password_source"))
        results.append(cred_probe("literal password in option file rejected",
                                  lambda a: a["client_option_file"].update(password="root"), "literal password"))
        def cred_probe_manifest(name, mutate, needle):
            m = copy.deepcopy(MANIFEST)
            mutate(m)
            failures = ddl_golden.manifest_credential_failures(m)
            ok = any(needle in f for f in failures) if needle else not failures
            print(("PASS " if ok else "FAIL ") + name + ("" if ok else f": {failures}"))
            return ok

        results.append(cred_probe_manifest("literal password in connect rejected",
                                  lambda m: m.update(metadata_cases=[{"id": "c1", "connect": {"host": "h", "password": "root"}}]),
                                  "literal password"))
        results.append(cred_probe_manifest("literal credential env rejected",
                                  lambda m: m.update(metadata_cases=[{"id": "c2", "env": {"DS_PW": "root"}}]),
                                  "literal credential"))

        a = copy.deepcopy(base)
        a["cli"]["path"] = str(tmp / "nonexistent-binary")
        results.append(check("stale/missing binary rejected", a, "binary"))

        a = copy.deepcopy(base)
        a["cli"]["sha256"] = "0" * 64
        results.append(check("binary sha mismatch rejected", a, "sha256"))

        a = copy.deepcopy(base)
        a["cases"][2]["actual"]["parsed"] = {"verdict": "pass"}
        a["cases"][2]["assertions"] = [{"name": "hand-written", "ok": True, "detail": "claims pass"}]
        results.append(check("hand-written PASS rejected", a, "TX.cli.mysql"))

        a = copy.deepcopy(base)
        a["cases"][1]["actual"]["stderr"] = "ERROR 1045 (28000): Access denied for user"
        results.append(check("permission-error-as-negative rejected", a, "error class"))

        a = copy.deepcopy(base)
        a["cleanup"]["residual_containers"] = ["abc123"]
        results.append(check("residual containers rejected", a, "residual"))

        a = copy.deepcopy(base)
        a["required_case_ids"] = a["required_case_ids"][:1]
        results.append(check("shrunk denominator rejected", a, "denominator"))

        a = copy.deepcopy(base)
        del a["cases"][0]["expected"]
        results.append(check("missing expected field rejected", a, "missing field expected"))

        a = copy.deepcopy(base)
        a["cases"][0]["actual"]["steps"][0]["verify"] = []
        results.append(check("deleted metadata query records rejected", a, "verify"))

        a = copy.deepcopy(base)
        for v in a["cases"][0]["actual"]["steps"][0]["verify"]:
            v["rc"] = 1
        results.append(check("failed metadata query rc rejected", a, "rc"))

        a = copy.deepcopy(base)
        a["cases"][2]["actual"]["stdout"] = "NOT JSON"
        results.append(check("non-JSON CLI stdout rejected", a, "not JSON"))

        a = copy.deepcopy(base)
        a["cases"][2]["expected"]["verdict"] = "reject"
        tampered = {"verdict": "reject", "statements": [{"findings": [{"rule_id": "x"}]}], "global_findings": []}
        a["cases"][2]["actual"]["stdout"] = json.dumps(tampered)
        a["cases"][2]["actual"]["parsed"] = tampered
        results.append(check("tampered expected+actual rejected", a, "manifest"))

        a = copy.deepcopy(base)
        a["cases"][2]["actual"]["parsed"] = {"verdict": "pass"}
        results.append(check("parsed disagreeing with stdout rejected", a, "parsed"))

        # Shrinking the manifest AND the artifact together must still fail: the
        # locked anchors-baseline requires the anchor's cases regardless of what
        # the edited manifest now declares.
        m = copy.deepcopy(MANIFEST)
        del m["anchors"]["mysqlX"]
        m["required_case_ids"] = ["TX.cli.mysql"]
        a = copy.deepcopy(base)
        a["cases"] = [a["cases"][2]]
        a["required_case_ids"] = ["TX.cli.mysql"]
        a["executed_count"] = 1
        results.append(check("manifest anchors + artifact shrunk together rejected", a, "baseline anchor", manifest=m))

        # T23N infra_only anchors: lifecycle-managed infrastructure services
        # (PD/TiKV/TiFlash) carry no db cases; the coverage exemption must be
        # an explicit manifest flag, never a silent skip.
        m = copy.deepcopy(MANIFEST)
        m["anchors"]["pdX"] = {
            "service": "pdX",
            "container": "golden-test-pdX",
            "image": "pingcap/pd:v9.9.9",
            "infra_only": True,
        }
        a = copy.deepcopy(base)
        results.append(check("infra_only anchor without db case accepted", a, "", manifest=m))

        m2 = copy.deepcopy(MANIFEST)
        m2["anchors"]["extraDB"] = {
            "service": "extraDB",
            "container": "golden-test-extraDB",
            "image": "mysql:9.9.9",
            "product": "mysql",
            "version_contains": "9.9.9",
            "database": "golden",
            "exec_client": ["mysql", "-uroot"],
        }
        results.append(check("non-infra anchor without db case rejected", a, "skipped", manifest=m2))

        # A baseline-required anchor can never downgrade itself to infra_only:
        # the locked denominator would silently lose its db cases.
        m3 = copy.deepcopy(MANIFEST)
        m3["anchors"]["mysqlX"]["infra_only"] = True
        results.append(check("baseline anchor infra_only downgrade rejected", a, "infra_only", manifest=m3))

        # T23N 'contains' verifies: the validator applies the same substring
        # comparator the runner records, so an EXPLAIN-row proof passes only
        # when the recorded output actually carries the marker.
        m4 = copy.deepcopy(MANIFEST)
        m4["ddl_steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "contains": "tiflash"}
        ]
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m4["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "rc": 0,
             "output": "id\ttask\n5\tcop[tiflash]", "stderr": ""}
        ]
        results.append(check("contains verify with marker accepted", a, "", manifest=m4))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m4["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "rc": 0,
             "output": "id\ttask\n5\tcop[tikv]", "stderr": ""}
        ]
        results.append(check("contains verify missing marker rejected", a, "contains", manifest=m4))

        # A poll-timeout record must still carry the decisive observation —
        # the validator re-checks the recorded output against the comparator,
        # so a timed-out verify can never validate as matched.
        m5 = copy.deepcopy(MANIFEST)
        m5["ddl_steps"][0]["verify"] = [
            {"assert": "replica up", "sql": "SELECT available",
             "expect": "1", "poll": {"attempts": 3, "interval_sec": 1}}
        ]
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "replica up", "sql": "SELECT available", "rc": 0,
             "output": "0", "stderr": "", "attempts": 3, "timeout": True}
        ]
        results.append(check("poll-timeout record rejected as unverified", a, "output", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "replica up", "sql": "SELECT available", "rc": 0,
             "output": "1", "stderr": "", "attempts": 2,
             "observations": [
                 {"n": 1, "rc": 0, "output": "0", "stderr": ""},
                 {"n": 2, "rc": 0, "output": "1", "stderr": ""}]}
        ]
        results.append(check("poll-matched record accepted", a, "", manifest=m5))

        # R19 polling contract: every attempt is preserved as an
        # observation; the validator independently re-checks the history.
        forged = {"assert": "replica up", "sql": "SELECT available",
                  "rc": 0, "output": "1", "stderr": "", "attempts": 2}
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [forged]
        results.append(check("poll without observations rejected", a, "poll", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1, "rc": 1, "output": "", "stderr": "ERROR 1142 denied"},
            {"n": 2, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll error-then-match rejected", a, "launder", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, attempts=4, observations=[
            {"n": i, "rc": 0, "output": "0" if i < 4 else "1", "stderr": ""}
            for i in range(1, 5)])]
        results.append(check("poll exceeding declared cap rejected", a, "cap", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1, "rc": 0, "output": "0", "stderr": ""},
            {"n": 2, "rc": 0, "output": "0", "stderr": ""}])]
        results.append(check("poll summary-inconsistent rejected", a, "inconsistent", manifest=m5))

        # R21: two further history invariants the R20 audit found missing —
        # observations must be numbered 1..n contiguously, and an
        # observation that already satisfied the comparator terminates the
        # history (the runner would have stopped there). All other record
        # fields stay legal, so each rejection must come from the new
        # invariant, not a neighbouring check.
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1, "rc": 0, "output": "1", "stderr": ""},
            {"n": 2, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll post-match continuation rejected", a, "matched observation", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1, "rc": 0, "output": "0", "stderr": ""},
            {"n": 1, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll duplicate sequence rejected", a, "sequence", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1, "rc": 0, "output": "0", "stderr": ""},
            {"n": 3, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll broken sequence rejected", a, "sequence", manifest=m5))

        # R23: equal-valued non-int n must not satisfy the int contract —
        # Python bool/float compare equal to ints (True == 1, 1.0 == 1).
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": True, "rc": 0, "output": "0", "stderr": ""},
            {"n": 2, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll bool sequence number rejected", a, "sequence", manifest=m5))

        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [dict(forged, observations=[
            {"n": 1.0, "rc": 0, "output": "0", "stderr": ""},
            {"n": 2, "rc": 0, "output": "1", "stderr": ""}])]
        results.append(check("poll float sequence number rejected", a, "sequence", manifest=m5))

        # Positive controls: a matched non-final via 'contains' comparator is
        # judged with the real comparator, and a clean unmatched history
        # followed by a match still passes.
        m6 = copy.deepcopy(MANIFEST)
        m6["ddl_steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "contains": "cop[tiflash]",
             "poll": {"attempts": 3, "interval_sec": 1}}
        ]
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m6["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "rc": 0,
             "output": "id\ttask\n5\tcop[tiflash]", "stderr": "", "attempts": 2,
             "observations": [
                 {"n": 1, "rc": 0, "output": "id\ttask\n5\tcop[tikv]", "stderr": ""},
                 {"n": 2, "rc": 0, "output": "id\ttask\n5\tcop[tiflash]", "stderr": ""}]}
        ]
        results.append(check("poll contains-comparator history accepted", a, "", manifest=m6))
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m6["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "engine row", "sql": "EXPLAIN SELECT 1", "rc": 0,
             "output": "id\ttask\n5\tcop[tiflash]", "stderr": "", "attempts": 2,
             "observations": [
                 {"n": 1, "rc": 0, "output": "id\ttask\n5\tcop[tiflash]", "stderr": ""},
                 {"n": 2, "rc": 0, "output": "id\ttask\n5\tcop[tiflash]", "stderr": ""}]}
        ]
        results.append(check("poll contains post-match continuation rejected", a, "matched observation", manifest=m6))

        # A forged record may not launder a timed-out read by pairing the
        # timeout marker with a matching output — undetermined evidence is
        # never a pass, whatever the output field says.
        a = copy.deepcopy(base)
        a["cases"][0]["expected"]["steps"][0]["verify"] = m5["ddl_steps"][0]["verify"]
        a["cases"][0]["actual"]["steps"][0]["verify"] = [
            {"assert": "replica up", "sql": "SELECT available", "rc": 0,
             "output": "1", "stderr": "", "attempts": 3, "timeout": True}
        ]
        results.append(check("timeout forged with matching output rejected", a, "timeout", manifest=m5))

        m = copy.deepcopy(MANIFEST)
        m["required_case_ids"] = ["TX.cli.mysql"]
        a = copy.deepcopy(base)
        a["cases"] = [a["cases"][2]]
        a["required_case_ids"] = ["TX.cli.mysql"]
        a["executed_count"] = 1
        results.append(check("required_case_ids + artifact cases shrunk together rejected", a, "baseline case", manifest=m))

        m = copy.deepcopy(MANIFEST)
        m["cli_audit"]["dialects"] = []
        m["required_case_ids"] = ["TX.db.mysqlX.ddl", "TX.db.mysqlX.syntax_negative"]
        a = copy.deepcopy(base)
        a["cases"] = a["cases"][:2]
        a["required_case_ids"] = ["TX.db.mysqlX.ddl", "TX.db.mysqlX.syntax_negative"]
        a["executed_count"] = 2
        results.append(check("cli dialect removed from manifest+artifact rejected", a, "baseline cli dialect", manifest=m))

        # cli_cases manifests: named cases with per-case dialect/SQL/args and
        # coverage + unsupported evidence expectations (issue #82).
        m = copy.deepcopy(MANIFEST)
        del m["cli_audit"]
        m["cli_cases"] = [{
            "id": "mysql",
            "dialect": "mysql",
            "sql": "CREATE SEQUENCE s START WITH 1",
            "args": ["--fail-on", "none"],
            "expect": {
                "exit": 1, "verdict": "review", "statements": 1, "findings": 0,
                "diagnostics": 1, "unsupported": 1,
                "coverage": "incomplete", "statement_coverage": ["incomplete"],
                "unsupported_features": ["create_sequence"],
            },
        }]

        def cli_cases_artifact():
            a = copy.deepcopy(base)
            cli = a["cases"][2]
            cli["cli_case"] = "mysql"
            cli["input_sql"] = "CREATE SEQUENCE s START WITH 1"
            cli["command"] = [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql",
                              "CREATE SEQUENCE s START WITH 1", "--config", str(tmp / "p.yaml"),
                              "--format", "json", "--fail-on", "none"]
            cli["expected"] = copy.deepcopy(m["cli_cases"][0]["expect"])
            parsed = {
                "verdict": "review",
                "coverage": {"status": "incomplete"},
                "statements": [{"findings": [], "coverage": {"status": "incomplete"}}],
                "global_findings": [],
                "diagnostics": [{"classification": "unsupported_statement"}],
                "unsupported": [{"feature": "create_sequence"}],
            }
            cli["actual"]["stdout"] = json.dumps(parsed)
            cli["actual"]["parsed"] = copy.deepcopy(parsed)
            cli["actual"]["exit"] = 1
            return a

        results.append(check("cli_cases coverage+unsupported artifact passes", cli_cases_artifact(), "", manifest=m))

        a = cli_cases_artifact()
        a["cases"][2]["actual"]["stdout"] = a["cases"][2]["actual"]["stdout"].replace("incomplete", "complete")
        results.append(check("cli_cases coverage downgrade rejected", a, "coverage", manifest=m))

        a = cli_cases_artifact()
        a["cases"][2]["actual"]["parsed"] = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        a["cases"][2]["actual"]["parsed"]["unsupported"] = [{"feature": "other_feature"}]
        a["cases"][2]["actual"]["stdout"] = json.dumps(a["cases"][2]["actual"]["parsed"])
        results.append(check("cli_cases wrong unsupported feature rejected", a, "unsupported features", manifest=m))

        # Paired (index, feature, reason) assertions: swapping reasons between a
        # vendor-boundary feature and an unaudited feature must be rejected even
        # though both sorted lists match independently.
        V = "parsed by the shared parser but outside the supported statement surface for this dialect"
        U = "parsed by the shared parser but not covered by audited semantics"
        m["cli_cases"][0]["expect"]["unsupported"] = 2
        m["cli_cases"][0]["expect"]["unsupported_features"] = ["create_table.column.unique", "create_table.column.unique_global"]
        m["cli_cases"][0]["expect"]["unsupported_entries"] = [
            {"feature": "create_table.column.unique_global", "reason": V},
            {"feature": "create_table.column.unique", "reason": U},
        ]

        def paired_artifact(swap=False):
            a = cli_cases_artifact()
            parsed = a["cases"][2]["actual"]["parsed"]
            parsed["unsupported"] = [
                {"index": 0, "feature": "create_table.column.unique_global", "reason": U if swap else V},
                {"index": 0, "feature": "create_table.column.unique", "reason": V if swap else U},
            ]
            a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
            a["cases"][2]["expected"] = copy.deepcopy(m["cli_cases"][0]["expect"])
            return a

        results.append(check("cli_cases paired unsupported entries pass", paired_artifact(), "", manifest=m))
        results.append(check("cli_cases swapped unsupported reasons rejected", paired_artifact(swap=True), "unsupported entries", manifest=m))

        # An out-of-range unsupported index must be rejected even when the
        # entry omits `sql` — missing text cannot mask a broken association.
        a = paired_artifact()
        parsed = a["cases"][2]["actual"]["parsed"]
        parsed["unsupported"][0]["index"] = 999
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("cli_cases out-of-range unsupported index rejected", a, "out of range", manifest=m))

        # Exact metadata pins: a matching map passes; a wrong count in the
        # actual metadata must be rejected.
        m["cli_cases"][0]["expect"]["unsupported_entries"] = [
            {"feature": "create_table.column.unique_global", "reason": V, "metadata": {"aspect": "index", "index_kind": "unique"}},
            {"feature": "create_table.column.unique", "reason": U, "metadata": {"aspect": "option"}},
        ]

        def metadata_artifact(wrong=False):
            a = cli_cases_artifact()
            parsed = a["cases"][2]["actual"]["parsed"]
            parsed["unsupported"] = [
                {"index": 0, "feature": "create_table.column.unique_global", "reason": V,
                 "metadata": {"aspect": "index", "index_kind": "unique" if not wrong else "secondary"}},
                {"index": 0, "feature": "create_table.column.unique", "reason": U, "metadata": {"aspect": "option"}},
            ]
            a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
            a["cases"][2]["expected"] = copy.deepcopy(m["cli_cases"][0]["expect"])
            return a

        results.append(check("cli_cases metadata pins pass", metadata_artifact(), "", manifest=m))
        results.append(check("cli_cases wrong metadata rejected", metadata_artifact(wrong=True), "metadata", manifest=m))

        # T27 (#106): routine-body member unsupported entries carry the
        # verbatim member slice, not the whole statement — the sql identity
        # check must accept a member slice only when metadata marks routine
        # member origin, and reject fabricated or unmarked text.
        m["cli_cases"][0]["expect"] = {
            "exit": 1, "verdict": "review", "statements": 1, "findings": 0,
            "diagnostics": 1, "unsupported": 1,
            "coverage": "incomplete", "statement_coverage": ["incomplete"],
        }

        def member_artifact(sql_text, meta):
            a = cli_cases_artifact()
            cli = a["cases"][2]
            parsed = cli["actual"]["parsed"]
            parsed["statements"][0]["raw_sql"] = "CREATE PROCEDURE p() BEGIN EXECUTE s; END"
            parsed["unsupported"] = [{"feature": "execute_prepared", "sql": sql_text, "metadata": meta}]
            cli["actual"]["stdout"] = json.dumps(parsed)
            cli["expected"] = copy.deepcopy(m["cli_cases"][0]["expect"])
            return a

        results.append(check(
            "cli_cases routine member slice passes",
            member_artifact("EXECUTE s", {"routine": "p", "routine_member": 1}), "", manifest=m))
        results.append(check(
            "cli_cases fabricated member slice rejected",
            member_artifact("EXECUTE evil", {"routine": "p", "routine_member": 1}), "sql identity", manifest=m))
        results.append(check(
            "cli_cases member slice without routine metadata rejected",
            member_artifact("EXECUTE s", {}), "sql identity", manifest=m))

        # T29 (#108): trigger-body member entries carry the same verbatim
        # member slice contract under trigger/trigger_member metadata.
        results.append(check(
            "cli_cases trigger member slice passes",
            member_artifact("EXECUTE s", {"trigger": "tr", "trigger_member": 0}), "", manifest=m))
        results.append(check(
            "cli_cases fabricated trigger member slice rejected",
            member_artifact("EXECUTE evil", {"trigger": "tr", "trigger_member": 0}), "sql identity", manifest=m))

        # ------------------------------------------------------------------
        # T04 (#83): evidence-gap, metadata-backed, and error-case contracts.
        # Gaps are a separate result channel — the validator must reject a
        # missing gap, a wrong rule_id/required_facts, a gap smuggled into
        # findings, and parsed blobs that disagree with raw stdout.
        RID = "ddl.alter.modify_column.compatibility.require"
        GAP = {"rule_id": RID, "reason_code": "missing_source_column",
               "required_facts": ["source_column.definition"]}
        mg = copy.deepcopy(MANIFEST)
        del mg["cli_audit"]
        mg["policy_profile"] = "t04-isolated"
        mg["policy"] = {"enable": {RID: {"enabled": True, "level": "blocker",
                                        "params": {"required": True, "requires_metadata": True}}}}
        mg["cli_cases"] = [{
            "id": "gap",
            "dialect": "mysql",
            "sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
            "expect": {"exit": 0, "verdict": "review", "statements": 1, "findings": 0,
                       "diagnostics": 0, "unsupported": 0, "coverage": "unverified",
                       "statement_coverage": ["unverified"],
                       "evidence_gaps": 1, "evidence_gap_entries": [dict(GAP, index=0)],
                       "fail_on_triggered": False},
        }]
        mg["metadata_cases"] = [{
            "id": "meta-ok", "anchor": "mysqlX", "dialect": "mysql",
            "sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
            "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                        "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
            "setup": [{"name": "create", "sql": "CREATE TABLE t (c VARCHAR(10))",
                       "verify": [{"assert": "col", "sql": "SELECT COLUMN_TYPE", "expect": "varchar(10)"}]}],
            "expect": {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0,
                       "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                       "statement_coverage": ["complete"], "evidence_gaps": 0},
            "execute": [{"name": "exec", "sql": "SELECT 1", "expect_rc": 0,
                         "verify": [{"assert": "x", "sql": "SELECT 'y'", "expect": "y"}]}],
            "post_verify": [{"assert": "not executed", "sql": "SELECT COLUMN_TYPE", "expect": "varchar(10)"}],
            "structure": [{"assert": "shape", "sql": "SELECT 's'", "expect": "s"}],
            "teardown": [{"name": "drop", "sql": "DROP TABLE t",
                          "verify": [{"assert": "gone", "sql": "SELECT 'z'", "expect": "z"}]}],
        }]
        mg["error_cases"] = [{
            "id": "refused", "dialect": "mysql",
            "sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
            "args": ["--host", "127.0.0.1", "--port", "23399"],
            "expect": {"exit": 3, "stderr_contains": ["connection refused"]},
        }]
        mg["required_case_ids"] = [
            "TX.cli.gap" if c == "TX.cli.mysql" else c
            for c in MANIFEST["required_case_ids"]
        ] + ["TX.meta.meta-ok", "TX.clierr.refused"]

        FAKE_CATALOG = [RID, "ddl.fake.one", "ddl.fake.two"]

        def render_policy(enabled_map):
            # Same restricted YAML shape ddl_golden.make_policies renders:
            # quoted rule IDs, `enabled` booleans, `level` scalars, and
            # JSON-serialized params values — parseable by the stdlib-only
            # validator grammar, no PyYAML required.
            lines = ["rules:"]
            for rid in FAKE_CATALOG:
                cfg = enabled_map.get(rid)
                if cfg is None:
                    lines.append(f"  {json.dumps(rid)}:\n    enabled: false")
                    continue
                lines.append(f"  {json.dumps(rid)}:")
                lines.append(f"    enabled: {str(bool(cfg.get('enabled', True))).lower()}")
                if cfg.get("level"):
                    lines.append(f"    level: {cfg['level']}")
                params = cfg.get("params") or {}
                if params:
                    lines.append("    params:")
                    for key in sorted(params):
                        lines.append(f"      {key}: {json.dumps(params[key])}")
            return "\n".join(lines) + "\n"

        iso_policy = tmp / "iso-policy.yaml"
        iso_policy.write_text(render_policy(mg["policy"]["enable"]), encoding="utf-8")
        off_policy = tmp / "off-policy.yaml"
        off_policy.write_text(render_policy({}), encoding="utf-8")
        iso_record = {"profile": "t04-isolated", "path": str(iso_policy),
                      "sha256": hashlib.sha256(iso_policy.read_bytes()).hexdigest(),
                      "catalog_rules": 3, "enabled_rules": mg["policy"]["enable"], "disabled_rules": 2}
        off_record = {"profile": "all-rules-disabled", "path": str(off_policy),
                      "sha256": hashlib.sha256(off_policy.read_bytes()).hexdigest(),
                      "catalog_rules": 3, "enabled_rules": {}, "disabled_rules": 3}

        def gap_parsed():
            return {"verdict": "review", "coverage": {"status": "unverified"},
                    "statements": [{"index": 0, "raw_sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
                                    "findings": [], "coverage": {"status": "unverified"},
                                    "evidence_gaps": [dict(GAP)]}],
                    "global_findings": [], "diagnostics": [], "unsupported": [],
                    "fail_on_triggered": False}

        def gap_artifact():
            a = copy.deepcopy(base)
            a["policy_profile"] = copy.deepcopy(iso_record)
            a["policies"] = [copy.deepcopy(iso_record), copy.deepcopy(off_record)]
            cli = a["cases"][2]
            cli["case_id"] = "TX.cli.gap"
            cli["cli_case"] = "gap"
            cli["input_sql"] = mg["cli_cases"][0]["sql"]
            cli["policy_profile"] = "t04-isolated"
            cli["command"] = [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql",
                              mg["cli_cases"][0]["sql"], "--config", str(iso_policy),
                              "--format", "json"]
            cli["expected"] = copy.deepcopy(mg["cli_cases"][0]["expect"])
            parsed = gap_parsed()
            cli["actual"]["stdout"] = json.dumps(parsed)
            cli["actual"]["parsed"] = copy.deepcopy(parsed)
            cli["actual"]["exit"] = 0
            meta_case = {
                "case_id": "TX.meta.meta-ok", "kind": "cli_metadata", "cli_case": "meta-ok",
                "anchor": "mysqlX", "dialect": "mysql", "input_sql": mg["metadata_cases"][0]["sql"],
                "policy_profile": "t04-isolated", "policy_path": str(iso_policy),
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "schema": "golden"},
                "command": [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql",
                            mg["metadata_cases"][0]["sql"], "--config", str(iso_policy),
                            "--format", "json", "--host", "127.0.0.1", "--port", "23384",
                            "--user", "root", "--password-env", "DS_PW", "--schema", "golden"],
                "expected": copy.deepcopy(mg["metadata_cases"][0]["expect"]),
                "actual": {
                    "database": fixture_database(MANIFEST["anchors"]["mysqlX"], "mysqlX", BASELINE),
                    "setup": [{"name": "create", "sql": "CREATE TABLE t (c VARCHAR(10))", "rc": 0,
                               "stdout": "", "stderr": "",
                               "verify": [{"assert": "col", "sql": "SELECT COLUMN_TYPE",
                                           "rc": 0, "output": "varchar(10)", "stderr": ""}]}],
                    "exit": 0, "stdout": json.dumps({"verdict": "pass",
                        "coverage": {"status": "complete"},
                        "statements": [{"index": 0, "raw_sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
                                        "coverage": {"status": "complete"}}],
                        "global_findings": [], "diagnostics": [], "unsupported": []}),
                    "stderr": "",
                    "parsed": {"verdict": "pass", "coverage": {"status": "complete"},
                               "statements": [{"index": 0, "raw_sql": "ALTER TABLE t MODIFY COLUMN c VARCHAR(20);",
                                               "coverage": {"status": "complete"}}],
                               "global_findings": [], "diagnostics": [], "unsupported": []},
                    "post_verify": [{"assert": "not executed", "sql": "SELECT COLUMN_TYPE",
                                     "rc": 0, "output": "varchar(10)", "stderr": ""}],
                    "execute": [{"name": "exec", "sql": "SELECT 1", "rc": 0, "stdout": "",
                                 "stderr": "", "verify": [{"assert": "x", "sql": "SELECT 'y'",
                                 "rc": 0, "output": "y", "stderr": ""}]}],
                    "structure": [{"assert": "shape", "sql": "SELECT 's'",
                                   "rc": 0, "output": "s", "stderr": ""}],
                    "teardown": [{"name": "drop", "sql": "DROP TABLE t", "rc": 0, "stderr": "",
                                  "verify": [{"assert": "gone", "sql": "SELECT 'z'",
                                              "rc": 0, "output": "z", "stderr": ""}]}],
                },
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            err_case = {
                "case_id": "TX.clierr.refused", "kind": "cli_error", "cli_case": "refused",
                "dialect": "mysql", "input_sql": mg["error_cases"][0]["sql"],
                "policy_profile": "t04-isolated", "policy_path": str(iso_policy),
                "command": [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql",
                            mg["error_cases"][0]["sql"], "--config", str(iso_policy),
                            "--format", "json", "--host", "127.0.0.1", "--port", "23399"],
                "expected": copy.deepcopy(mg["error_cases"][0]["expect"]),
                "actual": {"exit": 3, "stdout": "", "stderr": "connection refused"},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            a["cases"] += [meta_case, err_case]
            a["required_case_ids"] = list(mg["required_case_ids"])
            a["executed_count"] = len(a["cases"])
            return a

        results.append(check("t04 evidence-gap artifact passes", gap_artifact(), "", manifest=mg))

        a = gap_artifact()
        parsed = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        del parsed["statements"][0]["evidence_gaps"]
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        a["cases"][2]["actual"]["parsed"] = parsed
        results.append(check("t04 missing evidence gap rejected", a, "evidence gap", manifest=mg))

        a = gap_artifact()
        parsed = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        parsed["statements"][0]["evidence_gaps"][0]["rule_id"] = "ddl.other.rule"
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        a["cases"][2]["actual"]["parsed"] = parsed
        results.append(check("t04 wrong gap rule_id rejected", a, "evidence gap", manifest=mg))

        a = gap_artifact()
        parsed = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        parsed["statements"][0]["evidence_gaps"][0]["required_facts"] = ["source_column.type"]
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        a["cases"][2]["actual"]["parsed"] = parsed
        results.append(check("t04 wrong required_facts rejected", a, "required_facts", manifest=mg))

        a = gap_artifact()
        parsed = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        del parsed["statements"][0]["evidence_gaps"]
        parsed["statements"][0]["findings"] = [dict(GAP)]
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        a["cases"][2]["actual"]["parsed"] = parsed
        results.append(check("t04 gap smuggled as finding rejected", a, "evidence gap", manifest=mg))

        a = gap_artifact()
        parsed = copy.deepcopy(a["cases"][2]["actual"]["parsed"])
        del parsed["statements"][0]["evidence_gaps"]
        a["cases"][2]["actual"]["parsed"] = parsed  # stdout still carries the gap
        results.append(check("t04 parsed-only gap removal rejected", a, "parsed", manifest=mg))

        a = gap_artifact()
        a["cases"][3]["actual"]["post_verify"][0]["output"] = "varchar(20)"
        results.append(check("t04 tampered post_verify rejected", a, "post_verify", manifest=mg))

        # R19 A1: a timeout or execution-error marker paired with a
        # *matching* output is rejected at every one of the six verify
        # record sites — undetermined or failed evidence can never be
        # laundered by a good-looking output field.
        site_records = {
            "db_ddl": lambda a: a["cases"][0]["actual"]["steps"][0]["verify"][0],
            "setup": lambda a: a["cases"][3]["actual"]["setup"][0]["verify"][0],
            "execute": lambda a: a["cases"][3]["actual"]["execute"][0]["verify"][0],
            "post_verify": lambda a: a["cases"][3]["actual"]["post_verify"][0],
            "structure": lambda a: a["cases"][3]["actual"]["structure"][0],
            "teardown": lambda a: a["cases"][3]["actual"]["teardown"][0]["verify"][0],
        }
        for site, pick in site_records.items():
            for marker in ("timeout", "error"):
                a = gap_artifact()
                rec = pick(a)
                rec[marker] = True
                if marker == "timeout":
                    rec["attempts"] = 3
                results.append(check(
                    f"r19 {marker}+matching-output forged at {site} rejected",
                    a, marker, manifest=mg))

        # R19 B2: expect_stdout is an exact-stdout oracle on execute steps —
        # the validator independently re-checks the recorded stdout, so a
        # miscounted or fabricated result row fails even when rc=0 and the
        # stdout happens to contain an expected-looking token.
        mg2 = copy.deepcopy(mg)
        mg2["metadata_cases"][0]["execute"][0]["sql"] = "SELECT COUNT(*) AS n FROM t"
        mg2["metadata_cases"][0]["execute"][0]["expect_stdout"] = "n\n1"
        a = gap_artifact()
        ex = a["cases"][3]["actual"]["execute"][0]
        ex["sql"] = "SELECT COUNT(*) AS n FROM t"
        ex["stdout"] = "n\n1"
        results.append(check("r19 expect_stdout exact pass", a, "", manifest=mg2))
        a = gap_artifact()
        ex = a["cases"][3]["actual"]["execute"][0]
        ex["sql"] = "SELECT COUNT(*) AS n FROM t"
        ex["stdout"] = "n\n10"
        results.append(check("r19 expect_stdout wrong count rejected", a, "stdout", manifest=mg2))

        a = gap_artifact()
        a["cases"][3]["command"].append("root")
        results.append(check("t04 password in command rejected", a, "password", manifest=mg))

        a = gap_artifact()
        a["cases"][4]["actual"]["exit"] = 0
        results.append(check("t04 error-case exit mismatch rejected", a, "exit", manifest=mg))

        a = gap_artifact()
        a["cases"][4]["actual"]["stderr"] = "i/o timeout"
        results.append(check("t04 error-case missing stderr marker rejected", a, "marker", manifest=mg))

        a = gap_artifact()
        a["policies"][0]["sha256"] = "0" * 64
        results.append(check("t04 policy sha mismatch rejected", a, "sha256", manifest=mg))

        a = gap_artifact()
        a["cases"][2]["policy_profile"] = "nonexistent-profile"
        results.append(check("t04 unknown policy profile rejected", a, "policy", manifest=mg))

        a = gap_artifact()
        a["policies"][0]["enabled_rules"] = {}
        results.append(check("t04 tampered enabled_rules rejected", a, "enabled_rules", manifest=mg))

        # Policy semantics: the YAML on disk is re-derived, so re-hashing a
        # tampered file must not help — emptied/all-off, re-leveled, and
        # re-paramed policies all differ from the manifest-declared profile.
        a = gap_artifact()
        iso_policy.write_text(render_policy({}), encoding="utf-8")
        a["policies"][0]["sha256"] = hashlib.sha256(iso_policy.read_bytes()).hexdigest()
        results.append(check("t04 emptied policy rejected", a, "enabled rule set", manifest=mg))

        a = gap_artifact()
        iso_policy.write_text(render_policy({RID: {"enabled": True, "level": "warning",
                                                   "params": {"required": True, "requires_metadata": True}}}), encoding="utf-8")
        a["policies"][0]["sha256"] = hashlib.sha256(iso_policy.read_bytes()).hexdigest()
        results.append(check("t04 re-leveled policy rejected", a, "level", manifest=mg))

        a = gap_artifact()
        iso_policy.write_text(render_policy({RID: {"enabled": True, "level": "blocker",
                                                   "params": {"required": False, "requires_metadata": True}}}), encoding="utf-8")
        a["policies"][0]["sha256"] = hashlib.sha256(iso_policy.read_bytes()).hexdigest()
        results.append(check("t04 re-paramed policy rejected", a, "params", manifest=mg))
        iso_policy.write_text(render_policy(mg["policy"]["enable"]), encoding="utf-8")

        # Command binding: --config must point at the declared profile's file,
        # not another generated profile.
        a = gap_artifact()
        a["cases"][2]["command"][a["cases"][2]["command"].index("--config") + 1] = str(off_policy)
        results.append(check("t04 wrong --config profile rejected", a, "command", manifest=mg))

        a = gap_artifact()
        del a["policies"][0]["sha256"]
        a["policies"][0]["path"] = str(tmp / "missing-policy.yaml")
        results.append(check("t04 policy without sha256 rejected", a, "sha256", manifest=mg))

        a = gap_artifact()
        a["cases"][3]["command"][a["cases"][3]["command"].index("--port") + 1] = "9999"
        results.append(check("t04 mismatched metadata port rejected", a, "command", manifest=mg))

        a = gap_artifact()
        a["cases"][3]["command"][a["cases"][3]["command"].index("--host") + 1] = "10.0.0.9"
        results.append(check("t04 mismatched metadata host rejected", a, "command", manifest=mg))

        # Structural deviations in the restricted policy grammar must be
        # rejected by the full validator even when the policy sha256 is
        # honestly recomputed — grammar violations, not hash drift.
        valid_iso = render_policy(mg["policy"]["enable"])

        def tampered_structure(name, text):
            iso_policy.write_text(text, encoding="utf-8")
            a = gap_artifact()
            a["policies"][0]["sha256"] = hashlib.sha256(iso_policy.read_bytes()).hexdigest()
            results.append(check(name, a, "invalid policy YAML", manifest=mg))

        tampered_structure("t04 duplicate enabled rejected",
                           valid_iso.replace("enabled: true", "enabled: true\n    enabled: true", 1))
        tampered_structure("t04 duplicate level rejected",
                           valid_iso.replace("level: blocker", "level: blocker\n    level: blocker", 1))
        tampered_structure("t04 duplicate params block rejected",
                           valid_iso.replace("    params:", "    params:\n    params:", 1))
        tampered_structure("t04 duplicate param key rejected",
                           valid_iso.replace("      required: true", "      required: true\n      required: true", 1))
        tampered_structure("t04 rule before rules header rejected",
                           '  "ddl.fake.one":\n    enabled: false\n' + valid_iso)
        tampered_structure("t04 duplicate rules header rejected",
                           "rules:\n" + valid_iso)
        iso_policy.write_text(valid_iso, encoding="utf-8")

        # ------------------------------------------------------------------
        # T04-B (#83): version evidence contract. A second isolated profile
        # proves `policy.profiles` generation; target raw/canonical, observed
        # raw/canonical, emitted identity, and range state are all re-derived
        # from the manifest + raw stdout, never from artifact-recorded blobs.
        mvg = copy.deepcopy(mg)
        mvg["anchors"]["tidbX"] = {
            "service": "tidbX",
            "container": "golden-test-tidbX",
            "image": "tidb:v8.5.0",
            "product": "tidb",
            "version_contains": "TiDB-v8.5.0",
            "database": "golden",
            "exec_client": ["mysql", "-uroot"],
        }
        mvg["policy"]["profiles"] = {
            "t04b-keylen": {"enable": {"ddl.fake.two": {"enabled": True, "level": "blocker",
                                                      "params": {"required": True}}}}
        }
        keylen_policy = tmp / "keylen-policy.yaml"
        keylen_policy.write_text(render_policy(mvg["policy"]["profiles"]["t04b-keylen"]["enable"]), encoding="utf-8")
        keylen_record = {"profile": "t04b-keylen", "path": str(keylen_policy),
                         "sha256": hashlib.sha256(keylen_policy.read_bytes()).hexdigest(),
                         "catalog_rules": 3,
                         "enabled_rules": mvg["policy"]["profiles"]["t04b-keylen"]["enable"],
                         "disabled_rules": 2}

        VSQL = "CREATE TABLE t (c VARCHAR(255), KEY idx_c (c)) ENGINE=InnoDB ROW_FORMAT=DYNAMIC;"
        mvg["cli_cases"] = [{
            "id": "ver-ok", "dialect": "mysql", "sql": VSQL, "policy": "t04b-keylen",
            "args": ["--target-version", "v8.0.46"],
            "expect": {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0,
                       "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                       "statement_coverage": ["complete"],
                       "version": {"product": "mysql", "version": "8.0.46",
                                   "source": "target", "validated_range": True}},
        }]
        mvg["metadata_cases"] = [{
            "id": "ver-tidb", "anchor": "tidbX", "dialect": "tidb",
            "sql": VSQL, "policy": "t04b-keylen",
            "connect": {"host": "127.0.0.1", "port": 24000, "user": "root", "schema": "golden"},
            "expect": {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0,
                       "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                       "statement_coverage": ["complete"],
                       "version": {"product": "tidb", "version": "8.5.0",
                                   "source": "observed", "validated_range": True},
                       "instance_facts": {"tidb_max_index_length": 3072}},
        }]
        mvg["error_cases"] = [
            {
                "id": "ver-bad", "dialect": "mysql", "sql": VSQL, "policy": "t04b-keylen",
                "args": ["--target-version", "8.4"],
                "expect": {"exit": 2, "stderr_contains": ["target_version"]},
            },
            {
                "id": "ver-mismatch", "anchor": "tidbX", "dialect": "mysql",
                "sql": VSQL, "policy": "t04b-keylen",
                "args": ["--host", "127.0.0.1", "--port", "24000", "--user", "root",
                         "--schema", "golden", "--target-version", "8.5.0"],
                "expect": {"exit": 2, "stderr_contains": ["does not match requested dialect"]},
            },
        ]
        mvg["required_case_ids"] = ["TX.cli.ver-ok", "TX.meta.ver-tidb", "TX.clierr.ver-bad",
                                  "TX.clierr.ver-mismatch"]

        TIDB_BANNER = "8.0.11-TiDB-v8.5.0"
        RESOLVED_TARGET = {"product": "mysql", "version": "8.0.46", "major": 8, "minor": 0,
                           "patch": 46, "source": "target", "validated_range": True}
        RESOLVED_TIDB = {"product": "tidb", "version": "8.5.0", "major": 8, "minor": 5,
                         "patch": 0, "source": "observed", "validated_range": True}

        def version_artifact():
            a = copy.deepcopy(base)
            a["policy_profile"] = copy.deepcopy(iso_record)
            a["policies"] = [copy.deepcopy(iso_record), copy.deepcopy(off_record), copy.deepcopy(keylen_record)]
            ver_parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                          "version": dict(RESOLVED_TARGET),
                          "statements": [{"index": 0, "raw_sql": VSQL, "findings": [],
                                          "coverage": {"status": "complete"}}],
                          "global_findings": [], "diagnostics": [], "unsupported": []}
            cli = {
                "case_id": "TX.cli.ver-ok", "kind": "cli_audit", "cli_case": "ver-ok",
                "dialect": "mysql", "input_sql": VSQL,
                "policy_profile": "t04b-keylen", "policy_path": str(keylen_policy),
                "command": [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql", VSQL,
                            "--config", str(keylen_policy), "--format", "json",
                            "--target-version", "v8.0.46"],
                "expected": copy.deepcopy(mvg["cli_cases"][0]["expect"]),
                "actual": {"exit": 0, "stdout": json.dumps(ver_parsed), "stderr": "",
                           "parsed": copy.deepcopy(ver_parsed),
                           "version_evidence": {"target_raw": "v8.0.46", "target_canonical": "8.0.46",
                                                "observed_raw": None, "observed_canonical": None,
                                                "resolved": dict(RESOLVED_TARGET)}},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            tidb_parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                           "version": dict(RESOLVED_TIDB),
                           "statements": [{"index": 0, "raw_sql": VSQL, "findings": [],
                                           "coverage": {"status": "complete"}}],
                           "global_findings": [], "diagnostics": [], "unsupported": []}
            meta = {
                "case_id": "TX.meta.ver-tidb", "kind": "cli_metadata", "cli_case": "ver-tidb",
                "anchor": "tidbX", "dialect": "tidb", "input_sql": VSQL,
                "policy_profile": "t04b-keylen", "policy_path": str(keylen_policy),
                "connect": {"host": "127.0.0.1", "port": 24000, "user": "root", "schema": "golden"},
                "command": [a["cli"]["path"], "audit", "--dialect", "tidb", "--sql", VSQL,
                            "--config", str(keylen_policy), "--format", "json",
                            "--host", "127.0.0.1", "--port", "24000", "--user", "root",
                            "--schema", "golden"],
                "expected": copy.deepcopy(mvg["metadata_cases"][0]["expect"]),
                "actual": {
                    "database": fixture_database({"product": "tidb", "image": "tidb:v8.5.0",
                                                  "container": "c", "version_contains": TIDB_BANNER,
                                                  "database": "golden"}, "tidbX", BASELINE),
                    "setup": [], "exit": 0, "stdout": json.dumps(tidb_parsed), "stderr": "",
                    "parsed": copy.deepcopy(tidb_parsed),
                    "version_evidence": {"target_raw": None, "target_canonical": None,
                                         "observed_raw": TIDB_BANNER,
                                         "observed_canonical": {"product": "tidb", "version": "8.5.0"},
                                         "resolved": dict(RESOLVED_TIDB)},
                    "instance_facts": {"tidb_max_index_length": 3072},
                    "post_verify": [], "teardown": [],
                },
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            err = {
                "case_id": "TX.clierr.ver-bad", "kind": "cli_error", "cli_case": "ver-bad",
                "dialect": "mysql", "input_sql": VSQL,
                "policy_profile": "t04b-keylen", "policy_path": str(keylen_policy),
                "command": [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql", VSQL,
                            "--config", str(keylen_policy), "--format", "json",
                            "--target-version", "8.4"],
                "expected": copy.deepcopy(mvg["error_cases"][0]["expect"]),
                "actual": {"exit": 2, "stdout": "", "stderr": "target_version must match",
                           "version_evidence": {"target_raw": "8.4", "target_canonical": None,
                                                "observed_raw": None, "observed_canonical": None,
                                                "resolved": None}},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            # Anchored product-mismatch error: dialect=mysql against the TiDB
            # anchor must carry observed banner + canonical evidence.
            errm = {
                "case_id": "TX.clierr.ver-mismatch", "kind": "cli_error", "cli_case": "ver-mismatch",
                "anchor": "tidbX",
                "dialect": "mysql", "input_sql": VSQL,
                "policy_profile": "t04b-keylen", "policy_path": str(keylen_policy),
                "command": [a["cli"]["path"], "audit", "--dialect", "mysql", "--sql", VSQL,
                            "--config", str(keylen_policy), "--format", "json",
                            "--host", "127.0.0.1", "--port", "24000", "--user", "root",
                            "--schema", "golden", "--target-version", "8.5.0"],
                "expected": copy.deepcopy(mvg["error_cases"][1]["expect"]),
                "actual": {"exit": 2, "stdout": "", "stderr": 'detected dialect "tidb" does not match requested dialect "mysql"',
                           "observed_banner": TIDB_BANNER,
                           "version_evidence": {"target_raw": "8.5.0", "target_canonical": "8.5.0",
                                                "observed_raw": TIDB_BANNER,
                                                "observed_canonical": {"product": "tidb", "version": "8.5.0"},
                                                "resolved": None}},
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }
            a["cases"] = [c for c in a["cases"] if c["kind"].startswith("db_")] + [cli, meta, err, errm]
            a["required_case_ids"] = list(mvg["required_case_ids"]) + [c["case_id"] for c in a["cases"] if c["kind"].startswith("db_")]
            a["required_case_ids"] = list(dict.fromkeys(a["required_case_ids"]))
            mvg["required_case_ids"] = list(a["required_case_ids"])
            a["executed_count"] = len(a["cases"])
            return a

        results.append(check("t04b version artifact passes", version_artifact(), "", manifest=mvg))

        a = version_artifact()
        a["cases"][2]["actual"]["version_evidence"]["target_raw"] = "9.9.9"
        results.append(check("t04b tampered target_raw rejected", a, "target_raw", manifest=mvg))

        a = version_artifact()
        a["cases"][2]["actual"]["version_evidence"]["target_canonical"] = "8.0.47"
        results.append(check("t04b tampered target_canonical rejected", a, "target_canonical", manifest=mvg))

        a = version_artifact()
        parsed = a["cases"][2]["actual"]["parsed"]
        parsed["version"]["version"] = "8.0.47"
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b canonical inconsistent with raw rejected", a, "version", manifest=mvg))

        a = version_artifact()
        parsed = a["cases"][3]["actual"]["parsed"]
        parsed["version"] = dict(parsed["version"], version="8.0.11", product="mysql")
        a["cases"][3]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b tidb compat prefix 8.0.11 rejected", a, "observed", manifest=mvg))

        a = version_artifact()
        cmd = a["cases"][3]["command"]
        cmd += ["--target-version", "9.9.9"]
        mvg2 = copy.deepcopy(mvg)
        mvg2["metadata_cases"][0]["args"] = ["--target-version", "9.9.9"]
        a["cases"][3]["actual"]["version_evidence"]["target_raw"] = "9.9.9"
        a["cases"][3]["actual"]["version_evidence"]["target_canonical"] = "9.9.9"
        results.append(check("t04b request/observed conflict as success rejected", a, "conflicts with observed", manifest=mvg2))

        a = version_artifact()
        parsed = a["cases"][2]["actual"]["parsed"]
        parsed["version"]["validated_range"] = False
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b out-of-range recorded complete rejected", a, "out-of-range", manifest=mvg))

        a = version_artifact()
        del a["cases"][2]["actual"]["version_evidence"]
        results.append(check("t04b missing version_evidence rejected", a, "version_evidence", manifest=mvg))

        a = version_artifact()
        cmd = a["cases"][2]["command"]
        del cmd[cmd.index("--target-version"):cmd.index("--target-version") + 2]
        results.append(check("t04b removed --target-version argv rejected", a, "command", manifest=mvg))

        a = version_artifact()
        a["cases"][4]["actual"]["stdout"] = json.dumps({"verdict": "review", "statements": [{"evidence_gaps": [{"reason_code": "x"}]}]})
        results.append(check("t04b provider error laundered as gap result rejected", a, "audit result", manifest=mvg))

        # ------------------------------------------------------------------
        # T04-B-R1: instance-fact evidence, observed-product evidence on error
        # cases, and zero-valued numeric components are all integrity-checked.
        a = version_artifact()
        del a["cases"][3]["actual"]["instance_facts"]
        results.append(check("t04b-r1 deleted instance_facts rejected", a, "instance_facts", manifest=mvg))

        a = version_artifact()
        a["cases"][3]["actual"]["instance_facts"] = {"tidb_max_index_length": 12288}
        results.append(check("t04b-r1 tampered max-index-length rejected", a, "instance_facts", manifest=mvg))

        a = version_artifact()
        a["cases"][3]["actual"]["instance_facts"] = {}
        results.append(check("t04b-r1 emptied instance_facts rejected", a, "instance_facts", manifest=mvg))

        a = version_artifact()
        del a["cases"][5]["actual"]["observed_banner"]
        results.append(check("t04b-r1 mismatch without observed banner rejected", a, "observed", manifest=mvg))

        a = version_artifact()
        a["cases"][5]["actual"]["version_evidence"]["observed_canonical"] = {"product": "mysql", "version": "8.0.11"}
        results.append(check("t04b-r1 mismatch canonical prefix-taken rejected", a, "observed_canonical", manifest=mvg))

        a = version_artifact()
        a["cases"][5]["actual"]["exit"] = 0
        a["cases"][5]["actual"]["stdout"] = json.dumps({"verdict": "pass", "coverage": {"status": "complete"}})
        results.append(check("t04b-r1 product mismatch as success rejected", a, "exit", manifest=mvg))

        a = version_artifact()
        a["cases"][4]["actual"]["exit"] = 3
        a["cases"][4]["actual"]["stderr"] = "dial tcp 127.0.0.1:1: connect: connection refused"
        results.append(check("t04b-r1 malformed target as connection failure rejected", a, "exit", manifest=mvg))

        a = version_artifact()
        parsed = a["cases"][2]["actual"]["parsed"]
        parsed["version"] = {k: v for k, v in parsed["version"].items() if k != "minor"}
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b-r1 8.0.46 missing minor=0 rejected", a, "minor", manifest=mvg))

        a = version_artifact()
        parsed = a["cases"][3]["actual"]["parsed"]
        parsed["version"] = {k: v for k, v in parsed["version"].items() if k != "patch"}
        a["cases"][3]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b-r1 8.5.0 missing patch rejected", a, "patch", manifest=mvg))

        a = version_artifact()
        parsed = a["cases"][2]["actual"]["parsed"]
        parsed["version"]["minor"] = 9
        a["cases"][2]["actual"]["stdout"] = json.dumps(parsed)
        results.append(check("t04b-r1 component/canonical drift rejected", a, "components", manifest=mvg))

        # ------------------------------------------------------------------
        # T05 (#84): ordered-state metadata cases carry a six-phase oracle —
        # setup (absent confirmed) → audit → post_verify (no mutation) →
        # execute (driver applies the audited SQL) → structure (c/idx_c/PK) →
        # teardown (residual absent). Every phase is manifest-derived and
        # recomputed; nothing is trusted from artifact.expected/.parsed/.ok.
        T05SQL = "CREATE TABLE t (id INT PRIMARY KEY); ALTER TABLE t ADD COLUMN c INT; CREATE INDEX idx_c ON t (c);"
        T05_MISS = "CREATE TABLE t (id INT PRIMARY KEY); CREATE INDEX idx_c ON t (missing_c);"
        T05_EXEC = "CREATE TABLE t (id INT PRIMARY KEY); EXECUTE stmt; CREATE INDEX ix ON t (id);"
        # T05-A2: the single-pair RENAME path carries two oracle families on
        # top of the first-path oracle — per-statement raw SQL pins keep the
        # rename bound to its position, and structure answers pin which
        # schema owns the destination.
        T05_RENAME = ("CREATE TABLE src.t (id INT PRIMARY KEY); RENAME TABLE src.t TO dst.t2;"
                      " ALTER TABLE dst.t2 ADD COLUMN c INT; CREATE INDEX idx_c ON dst.t2(c);")
        T05_RENAME_UNQ = ("CREATE TABLE src.t (id INT PRIMARY KEY); RENAME TABLE src.t TO t2;"
                          " ALTER TABLE t2 ADD COLUMN c INT; CREATE INDEX idx_c ON t2(c);")
        RID5 = "ddl.fake.one"

        mt5 = copy.deepcopy(MANIFEST)
        mt5["policy"] = {"enable": {},
                         "profiles": {"t05-first-path": {"enable": {RID5: {"enabled": True, "level": "blocker",
                                                                          "params": {"required": True}}}}}}
        mt5["metadata_cases"] = [
            {
                "id": "t05-first", "anchor": "mysqlX", "dialect": "mysql",
                "sql": T05SQL, "policy": "t05-first-path",
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
                "setup": [{"name": "ensure t absent", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t",
                           "verify": [{"assert": "t absent before audit",
                                       "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                       "expect": "0"}]}],
                "expect": {"exit": 0, "verdict": "pass", "statements": 3, "findings": 0,
                           "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                           "statement_coverage": ["complete", "complete", "complete"],
                           "evidence_gaps": 0, "fail_on_triggered": False},
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "expect": "0"}],
                "execute": [
                    {"name": "driver applies create", "expect_rc": 0, "sql": "CREATE TABLE t (id INT PRIMARY KEY)"},
                    {"name": "driver applies add column", "expect_rc": 0, "sql": "ALTER TABLE t ADD COLUMN c INT"},
                    {"name": "driver applies create index", "expect_rc": 0, "sql": "CREATE INDEX idx_c ON t (c)"},
                ],
                "structure": [
                    {"assert": "column c has type int", "expect": "int",
                     "sql": "SELECT DATA_TYPE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"},
                    {"assert": "idx_c contains exactly c", "expect": "c",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='idx_c'"},
                    {"assert": "primary key contains exactly id", "expect": "id",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'"},
                ],
                "teardown": [{"name": "drop fixture", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t",
                              "verify": [{"assert": "no residual t",
                                          "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                          "expect": "0"}]}],
            },
            {
                "id": "t05-missing-col", "anchor": "mysqlX", "dialect": "mysql",
                "sql": T05_MISS, "policy": "t05-first-path",
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
                "setup": [{"name": "ensure t absent", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t"}],
                "expect": {"exit": 1, "verdict": "reject", "statements": 2, "findings": 1,
                           "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                           "statement_coverage": ["complete", "complete"],
                           "evidence_gaps": 0, "fail_on_triggered": True,
                           "finding_entries": [{"index": 1, "rule_id": RID5, "level": "blocker"}],
                           "finding_metadata": [{"index": 1, "rule_id": RID5,
                                                 "metadata": {"schema": "golden", "table": "t",
                                                              "index": "idx_c", "column": "missing_c",
                                                              "exists": False}}]},
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "expect": "0"}],
                "teardown": [{"name": "drop fixture", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t"}],
            },
            {
                "id": "t05-exec", "anchor": "mysqlX", "dialect": "mysql",
                "sql": T05_EXEC, "policy": "t05-first-path",
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
                "setup": [{"name": "ensure t absent", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t"}],
                "expect": {"exit": 1, "verdict": "review", "statements": 3, "findings": 0,
                           "diagnostics": 1, "unsupported": 1, "coverage": "incomplete",
                           "statement_coverage": ["complete", "incomplete", "unverified"],
                           "unsupported_features": ["execute_prepared"],
                           "evidence_gaps": 1,
                           "evidence_gap_entries": [{"index": 2, "rule_id": RID5,
                                                     "reason_code": "unknown_table_state",
                                                     "required_facts": ["target_table.columns",
                                                                        "target_table.existence"]}],
                           "fail_on_triggered": False},
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "expect": "0"}],
                "teardown": [{"name": "drop fixture", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS t"}],
            },
            {
                "id": "t05-rename", "anchor": "mysqlX", "dialect": "mysql",
                "sql": T05_RENAME, "policy": "t05-first-path",
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
                "setup": [
                    {"name": "create src schema", "expect_rc": 0, "sql": "CREATE DATABASE IF NOT EXISTS src"},
                    {"name": "create dst schema", "expect_rc": 0, "sql": "CREATE DATABASE IF NOT EXISTS dst"},
                    {"name": "drop stale destination", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS dst.t2",
                     "verify": [{"assert": "dst.t2 absent before audit",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                                 "expect": "0"}]},
                ],
                "expect": {"exit": 0, "verdict": "pass", "statements": 4, "findings": 0,
                           "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                           "statement_coverage": ["complete"] * 4,
                           "statement_sql": [s.strip() + ";" for s in T05_RENAME.split(";") if s.strip()],
                           "evidence_gaps": 0, "fail_on_triggered": False},
                "post_verify": [
                    {"assert": "audit did not create src.t",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t'",
                     "expect": "0"},
                    {"assert": "audit did not create dst.t2",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                     "expect": "0"}],
                "execute": [
                    {"name": "driver applies create", "expect_rc": 0, "sql": "CREATE TABLE src.t (id INT PRIMARY KEY)"},
                    {"name": "driver applies rename", "expect_rc": 0, "sql": "RENAME TABLE src.t TO dst.t2"},
                    {"name": "driver applies add column", "expect_rc": 0, "sql": "ALTER TABLE dst.t2 ADD COLUMN c INT"},
                    {"name": "driver applies create index", "expect_rc": 0, "sql": "CREATE INDEX idx_c ON dst.t2(c)"},
                ],
                "structure": [
                    {"assert": "src.t gone after rename", "expect": "0",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t'"},
                    {"assert": "dst.t2 exists after rename", "expect": "1",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'"},
                    {"assert": "idx_c contains exactly c", "expect": "c",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2' AND INDEX_NAME='idx_c'"},
                ],
                "teardown": [{"name": "drop fixture", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS dst.t2",
                              "verify": [{"assert": "no residual dst.t2",
                                          "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                                          "expect": "0"}]}],
            },
            {
                "id": "t05-rename-unqualified", "anchor": "mysqlX", "dialect": "mysql",
                "sql": T05_RENAME_UNQ, "policy": "t05-first-path",
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "password_source": "ephemeral-run-secret", "schema": "golden"},
                "setup": [{"name": "ensure endpoints absent", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS src.t",
                           "verify": [{"assert": "golden.t2 absent before audit",
                                       "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'",
                                       "expect": "0"}]}],
                "expect": {"exit": 0, "verdict": "pass", "statements": 4, "findings": 0,
                           "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                           "statement_coverage": ["complete"] * 4,
                           "statement_sql": [s.strip() + ";" for s in T05_RENAME_UNQ.split(";") if s.strip()],
                           "evidence_gaps": 0, "fail_on_triggered": False},
                "post_verify": [
                    {"assert": "audit session database is golden", "use_database": True,
                     "sql": "SELECT DATABASE()", "expect": "golden"},
                    {"assert": "audit did not create golden.t2",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'",
                     "expect": "0"}],
                "execute": [
                    {"name": "driver applies create", "expect_rc": 0, "sql": "CREATE TABLE src.t (id INT PRIMARY KEY)"},
                    {"name": "driver applies rename", "expect_rc": 0, "sql": "RENAME TABLE src.t TO t2"},
                    {"name": "driver applies add column", "expect_rc": 0, "sql": "ALTER TABLE t2 ADD COLUMN c INT"},
                    {"name": "driver applies create index", "expect_rc": 0, "sql": "CREATE INDEX idx_c ON t2(c)"},
                ],
                "structure": [
                    {"assert": "unqualified destination did not land in src", "expect": "0",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t2'"},
                    {"assert": "golden.t2 exists after rename", "expect": "1",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'"},
                ],
                "teardown": [{"name": "drop fixture", "expect_rc": 0, "sql": "DROP TABLE IF EXISTS golden.t2"}],
            },
        ]
        mt5["required_case_ids"] = list(mt5["required_case_ids"]) + [
            "TX.meta.t05-first", "TX.meta.t05-missing-col", "TX.meta.t05-exec",
            "TX.meta.t05-rename", "TX.meta.t05-rename-unqualified"]

        t05_enable = {RID5: {"enabled": True, "level": "blocker", "params": {"required": True}}}
        t05_policy = tmp / "t05-policy.yaml"
        t05_policy.write_text(render_policy(t05_enable), encoding="utf-8")
        t05_record = {"profile": "t05-first-path", "path": str(t05_policy),
                      "sha256": hashlib.sha256(t05_policy.read_bytes()).hexdigest(),
                      "catalog_rules": 3,
                      "enabled_rules": t05_enable,
                      "disabled_rules": 2}
        t05_default_policy = tmp / "t05-default-policy.yaml"
        t05_default_policy.write_text(render_policy({}), encoding="utf-8")
        t05_default_record = {"profile": "all-rules-disabled", "path": str(t05_default_policy),
                              "sha256": hashlib.sha256(t05_default_policy.read_bytes()).hexdigest(),
                              "catalog_rules": 3,
                              "enabled_rules": {},
                              "disabled_rules": 3}

        def t05_meta_record(case_id, spec_id, sql, expect, parsed, extra_actual=None):
            actual = {
                "database": fixture_database(MANIFEST["anchors"]["mysqlX"], "mysqlX", BASELINE),
                "setup": [], "exit": expect["exit"], "stdout": json.dumps(parsed), "stderr": "",
                "parsed": copy.deepcopy(parsed),
                "post_verify": [], "execute": [], "structure": [], "teardown": [],
            }
            if extra_actual:
                actual.update(copy.deepcopy(extra_actual))
            return {
                "case_id": case_id, "kind": "cli_metadata", "cli_case": spec_id,
                "anchor": "mysqlX", "dialect": "mysql", "input_sql": sql,
                "policy_profile": "t05-first-path", "policy_path": str(t05_policy),
                "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                            "password_env": "DS_PW", "schema": "golden"},
                "command": [str(tmp / "deltascope"), "audit", "--dialect", "mysql", "--sql",
                            sql, "--config", str(t05_policy),
                            "--format", "json", "--host", "127.0.0.1", "--port", "23384",
                            "--user", "root", "--password-env", "DS_PW", "--schema", "golden"],
                "expected": copy.deepcopy(expect),
                "actual": actual,
                "assertions": [{"name": "a", "ok": True, "detail": "d"}], "status": "pass",
            }

        def t05_artifact():
            a = copy.deepcopy(base)
            a["policy_profile"] = copy.deepcopy(t05_default_record)
            a["policies"] = [copy.deepcopy(t05_default_record), copy.deepcopy(t05_record)]
            # The baseline cli case records its --config path verbatim; rebind
            # it to the regenerated default policy record.
            cli = next(c for c in a["cases"] if c["case_id"] == "TX.cli.mysql")
            cmd = cli["command"]
            cmd[cmd.index("--config") + 1] = str(t05_default_policy)
            first_spec = mt5["metadata_cases"][0]
            first_parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                            "statements": [
                                {"index": 0, "raw_sql": "CREATE TABLE t (id INT PRIMARY KEY);",
                                 "findings": [], "coverage": {"status": "complete"}},
                                {"index": 1, "raw_sql": "ALTER TABLE t ADD COLUMN c INT;",
                                 "findings": [], "coverage": {"status": "complete"}},
                                {"index": 2, "raw_sql": "CREATE INDEX idx_c ON t (c);",
                                 "findings": [], "coverage": {"status": "complete"}}],
                            "global_findings": [], "diagnostics": [], "unsupported": [],
                            "fail_on_triggered": False}
            first_actual = {
                "setup": [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "rc": 0,
                           "stdout": "", "stderr": "",
                           "verify": [{"assert": "t absent before audit",
                                       "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                       "rc": 0, "output": "0", "stderr": ""}]}],
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "rc": 0, "output": "0", "stderr": ""}],
                "execute": [{"name": "driver applies create", "sql": "CREATE TABLE t (id INT PRIMARY KEY)",
                             "rc": 0, "stdout": "", "stderr": ""},
                            {"name": "driver applies add column", "sql": "ALTER TABLE t ADD COLUMN c INT",
                             "rc": 0, "stdout": "", "stderr": ""},
                            {"name": "driver applies create index", "sql": "CREATE INDEX idx_c ON t (c)",
                             "rc": 0, "stdout": "", "stderr": ""}],
                "structure": [
                    {"assert": "column c has type int", "rc": 0, "output": "int", "stderr": "",
                     "sql": "SELECT DATA_TYPE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"},
                    {"assert": "idx_c contains exactly c", "rc": 0, "output": "c", "stderr": "",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='idx_c'"},
                    {"assert": "primary key contains exactly id", "rc": 0, "output": "id", "stderr": "",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'"}],
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "rc": 0, "stderr": "",
                              "verify": [{"assert": "no residual t",
                                          "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                          "rc": 0, "output": "0", "stderr": ""}]}],
            }
            miss_spec = mt5["metadata_cases"][1]
            miss_parsed = {"verdict": "reject", "coverage": {"status": "complete"},
                           "statements": [
                               {"index": 0, "raw_sql": "CREATE TABLE t (id INT PRIMARY KEY);",
                                "findings": [], "coverage": {"status": "complete"}},
                               {"index": 1, "raw_sql": "CREATE INDEX idx_c ON t (missing_c);",
                                "findings": [{"rule_id": RID5, "level": "blocker",
                                              "statement_index": 1,
                                              "metadata": {"schema": "golden", "table": "t",
                                                           "index": "idx_c", "column": "missing_c",
                                                           "exists": False}}],
                                "coverage": {"status": "complete"}}],
                           "global_findings": [], "diagnostics": [], "unsupported": [],
                           "fail_on_triggered": True}
            miss_actual = {
                "setup": [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "rc": 0,
                           "stdout": "", "stderr": ""}],
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "rc": 0, "output": "0", "stderr": ""}],
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "rc": 0, "stderr": ""}],
            }
            exec_spec = mt5["metadata_cases"][2]
            exec_parsed = {"verdict": "review", "coverage": {"status": "incomplete"},
                           "statements": [
                               {"index": 0, "raw_sql": "CREATE TABLE t (id INT PRIMARY KEY);",
                                "findings": [], "coverage": {"status": "complete"}},
                               {"index": 1, "raw_sql": "EXECUTE stmt;", "findings": [],
                                "coverage": {"status": "incomplete"}},
                               {"index": 2, "raw_sql": "CREATE INDEX ix ON t (id);", "findings": [],
                                "coverage": {"status": "unverified"},
                                "evidence_gaps": [{"rule_id": RID5,
                                                   "reason_code": "unknown_table_state",
                                                   "required_facts": ["target_table.columns",
                                                                      "target_table.existence"]}]}],
                           "global_findings": [], "unsupported": [
                               {"index": 1, "feature": "execute_prepared",
                                "sql": "EXECUTE stmt;",
                                "reason": "parsed by the shared parser but not covered by audited semantics"}],
                           "diagnostics": [{"classification": "unsupported_statement"}],
                           "fail_on_triggered": False}
            exec_actual = {
                "setup": [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "rc": 0,
                           "stdout": "", "stderr": ""}],
                "post_verify": [{"assert": "audit did not create t",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                                 "rc": 0, "output": "0", "stderr": ""}],
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "rc": 0, "stderr": ""}],
            }
            rename_spec = mt5["metadata_cases"][3]
            rename_parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                             "statements": [
                                 {"index": 0, "raw_sql": "CREATE TABLE src.t (id INT PRIMARY KEY);",
                                  "findings": [], "coverage": {"status": "complete"}},
                                 {"index": 1, "raw_sql": "RENAME TABLE src.t TO dst.t2;",
                                  "findings": [], "coverage": {"status": "complete"}},
                                 {"index": 2, "raw_sql": "ALTER TABLE dst.t2 ADD COLUMN c INT;",
                                  "findings": [], "coverage": {"status": "complete"}},
                                 {"index": 3, "raw_sql": "CREATE INDEX idx_c ON dst.t2(c);",
                                  "findings": [], "coverage": {"status": "complete"}}],
                             "global_findings": [], "diagnostics": [], "unsupported": [],
                             "fail_on_triggered": False}
            rename_actual = {
                "setup": [
                    {"name": "create src schema", "sql": "CREATE DATABASE IF NOT EXISTS src",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "create dst schema", "sql": "CREATE DATABASE IF NOT EXISTS dst",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "drop stale destination", "sql": "DROP TABLE IF EXISTS dst.t2",
                     "rc": 0, "stdout": "", "stderr": "",
                     "verify": [{"assert": "dst.t2 absent before audit",
                                 "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                                 "rc": 0, "output": "0", "stderr": ""}]}],
                "post_verify": [
                    {"assert": "audit did not create src.t",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t'",
                     "rc": 0, "output": "0", "stderr": ""},
                    {"assert": "audit did not create dst.t2",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                     "rc": 0, "output": "0", "stderr": ""}],
                "execute": [
                    {"name": "driver applies create", "sql": "CREATE TABLE src.t (id INT PRIMARY KEY)",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies rename", "sql": "RENAME TABLE src.t TO dst.t2",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies add column", "sql": "ALTER TABLE dst.t2 ADD COLUMN c INT",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies create index", "sql": "CREATE INDEX idx_c ON dst.t2(c)",
                     "rc": 0, "stdout": "", "stderr": ""}],
                "structure": [
                    {"assert": "src.t gone after rename", "rc": 0, "output": "0", "stderr": "",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t'"},
                    {"assert": "dst.t2 exists after rename", "rc": 0, "output": "1", "stderr": "",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'"},
                    {"assert": "idx_c contains exactly c", "rc": 0, "output": "c", "stderr": "",
                     "sql": "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2' AND INDEX_NAME='idx_c'"}],
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS dst.t2", "rc": 0, "stderr": "",
                              "verify": [{"assert": "no residual dst.t2",
                                          "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='dst' AND TABLE_NAME='t2'",
                                          "rc": 0, "output": "0", "stderr": ""}]}],
            }
            unq_spec = mt5["metadata_cases"][4]
            unq_parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                          "statements": [
                              {"index": 0, "raw_sql": "CREATE TABLE src.t (id INT PRIMARY KEY);",
                               "findings": [], "coverage": {"status": "complete"}},
                              {"index": 1, "raw_sql": "RENAME TABLE src.t TO t2;",
                               "findings": [], "coverage": {"status": "complete"}},
                              {"index": 2, "raw_sql": "ALTER TABLE t2 ADD COLUMN c INT;",
                               "findings": [], "coverage": {"status": "complete"}},
                              {"index": 3, "raw_sql": "CREATE INDEX idx_c ON t2(c);",
                               "findings": [], "coverage": {"status": "complete"}}],
                          "global_findings": [], "diagnostics": [], "unsupported": [],
                          "fail_on_triggered": False}
            unq_actual = {
                "setup": [{"name": "ensure endpoints absent", "sql": "DROP TABLE IF EXISTS src.t",
                           "rc": 0, "stdout": "", "stderr": "",
                           "verify": [{"assert": "golden.t2 absent before audit",
                                       "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'",
                                       "rc": 0, "output": "0", "stderr": ""}]}],
                "post_verify": [
                    {"assert": "audit session database is golden",
                     "sql": "SELECT DATABASE()", "rc": 0, "output": "golden", "stderr": ""},
                    {"assert": "audit did not create golden.t2",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'",
                     "rc": 0, "output": "0", "stderr": ""}],
                "execute": [
                    {"name": "driver applies create", "sql": "CREATE TABLE src.t (id INT PRIMARY KEY)",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies rename", "sql": "RENAME TABLE src.t TO t2",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies add column", "sql": "ALTER TABLE t2 ADD COLUMN c INT",
                     "rc": 0, "stdout": "", "stderr": ""},
                    {"name": "driver applies create index", "sql": "CREATE INDEX idx_c ON t2(c)",
                     "rc": 0, "stdout": "", "stderr": ""}],
                "structure": [
                    {"assert": "unqualified destination did not land in src", "rc": 0, "output": "0", "stderr": "",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='src' AND TABLE_NAME='t2'"},
                    {"assert": "golden.t2 exists after rename", "rc": 0, "output": "1", "stderr": "",
                     "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t2'"}],
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS golden.t2", "rc": 0, "stderr": ""}],
            }
            a["cases"] = list(a["cases"]) + [
                t05_meta_record("TX.meta.t05-first", "t05-first", T05SQL, first_spec["expect"],
                                first_parsed, first_actual),
                t05_meta_record("TX.meta.t05-missing-col", "t05-missing-col", T05_MISS,
                                miss_spec["expect"], miss_parsed, miss_actual),
                t05_meta_record("TX.meta.t05-exec", "t05-exec", T05_EXEC, exec_spec["expect"],
                                exec_parsed, exec_actual),
                t05_meta_record("TX.meta.t05-rename", "t05-rename", T05_RENAME, rename_spec["expect"],
                                rename_parsed, rename_actual),
                t05_meta_record("TX.meta.t05-rename-unqualified", "t05-rename-unqualified", T05_RENAME_UNQ,
                                unq_spec["expect"], unq_parsed, unq_actual),
            ]
            a["required_case_ids"] = list(dict.fromkeys(
                list(a["required_case_ids"]) + ["TX.meta.t05-first", "TX.meta.t05-missing-col",
                                                "TX.meta.t05-exec", "TX.meta.t05-rename",
                                                "TX.meta.t05-rename-unqualified"]))
            a["executed_count"] = len(a["cases"])
            return a

        def t05_case(a, case_id):
            return next(c for c in a["cases"] if c["case_id"] == case_id)

        results.append(check("t05 ordered-state artifact passes", t05_artifact(), "", manifest=mt5))

        # Mutation: a dropped middle statement cannot hide behind the recorded
        # parsed blob — raw stdout recomputation sees the count shrink.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-first")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        del parsed["statements"][1]
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 deleted middle statement rejected", a, "statements", manifest=mt5))

        # Mutation: the missing-column negative rewritten to pass — exit,
        # verdict, findings, and fail_on_triggered all disagree with the
        # manifest-derived expectation.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-missing-col")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        parsed["verdict"] = "pass"
        parsed["statements"][1]["findings"] = []
        parsed["fail_on_triggered"] = False
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 missing-column negative as pass rejected", a, "verdict", manifest=mt5))

        # Mutation: the contaminated dependent statement promoted to complete.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-exec")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        del parsed["statements"][2]["evidence_gaps"]
        parsed["statements"][2]["coverage"]["status"] = "complete"
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 dependent-after-unsupported as complete rejected", a, "coverage", manifest=mt5))

        # Mutation: a finding moved to the wrong statement — the recorded
        # statement_index no longer matches the manifest's pinned index.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-missing-col")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        finding = parsed["statements"][1]["findings"].pop(0)
        finding["statement_index"] = 0
        parsed["statements"][0]["findings"] = [finding]
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 finding moved to wrong statement rejected", a, "finding entries", manifest=mt5))

        # Mutation: the finding's bound column rewritten — metadata pins must
        # consume the exact (index, rule_id, metadata subset) tuple.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-missing-col")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        parsed["statements"][1]["findings"][0]["metadata"]["column"] = "other_c"
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 finding metadata column changed rejected", a, "finding metadata", manifest=mt5))

        # Mutation: the audit-before verify (t absent confirmation) removed.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-first")["actual"]["setup"][0]["verify"] = []
        results.append(check("t05 audit-before query removed rejected", a, "verify count", manifest=mt5))

        # Mutation: the audit-after query output rewritten.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-first")["actual"]["post_verify"][0]["output"] = "1"
        results.append(check("t05 audit-after query altered rejected", a, "post_verify", manifest=mt5))

        # Mutation: a structure-oracle query removed outright.
        a = t05_artifact()
        del t05_case(a, "TX.meta.t05-first")["actual"]["structure"][1]
        results.append(check("t05 structure query removed rejected", a, "structure", manifest=mt5))

        # Mutation: a structure-oracle answer rewritten (PK reports wrong
        # column order/content but the record claims pass).
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-first")["actual"]["structure"][2]["output"] = "c,id"
        results.append(check("t05 structure answer altered rejected", a, "structure", manifest=mt5))

        # Mutation: a fixture execution failed while the record claims pass —
        # rc must equal the manifest's expect_rc regardless of status fields.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-first")["actual"]["execute"][1]["rc"] = 1
        results.append(check("t05 failed fixture execute as success rejected", a, "execute", manifest=mt5))

        # Mutation: the residual check under teardown removed.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-first")["actual"]["teardown"][0]["verify"] = []
        results.append(check("t05 teardown residual verify removed rejected", a, "verify count", manifest=mt5))

        # Mutation: a new policy.profiles entry collides with the default
        # profile name — the validator must fail closed at manifest level.
        m_collision = copy.deepcopy(mt5)
        m_collision["policy"]["profiles"]["all-rules-disabled"] = {
            "enable": {"ddl.fake.two": {"enabled": True, "level": "blocker", "params": {}}}}
        results.append(check("t05 profile name colliding with default rejected",
                             t05_artifact(), "collides", manifest=m_collision))

        # ------------------------------------------------------------------
        # T05-A2 rename-path mutations. The artifact must prove the audited
        # rename moved identity — source emptied, destination owned, members
        # intact — through manifest-derived raw SQL pins and structure
        # answers, never through self-reported expected/parsed/ok fields.
        #
        # Mutation: the rename statement deleted outright — statement count
        # and per-position raw SQL pins both break.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-rename")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        del parsed["statements"][1]
        parsed["statements"][1]["index"] = 1
        parsed["statements"][2]["index"] = 2
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 rename statement dropped rejected", a, "statements", manifest=mt5))

        # Mutation: the rename replaced by a different statement at the same
        # index — statement_sql pins the identity, not the position.
        a = t05_artifact()
        case = t05_case(a, "TX.meta.t05-rename")
        parsed = copy.deepcopy(case["actual"]["parsed"])
        parsed["statements"][1]["raw_sql"] = "ALTER TABLE src.t ADD COLUMN c INT;"
        case["actual"]["stdout"] = json.dumps(parsed)
        case["actual"]["parsed"] = parsed
        results.append(check("t05 rename rebound at index rejected", a, "raw SQL", manifest=mt5))

        # Mutation: the old source still reported as present after execution —
        # the structure oracle must catch a rename that never happened.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename")["actual"]["structure"][0]["output"] = "1"
        results.append(check("t05 rename old source still present rejected", a, "structure", manifest=mt5))

        # Mutation: destination/schema answers swapped — dst.t2 existence
        # rewritten to absent while the record claims pass.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename")["actual"]["structure"][1]["output"] = "0"
        results.append(check("t05 rename destination existence flipped rejected", a, "structure", manifest=mt5))

        # Mutation: the destination's member check rewritten — idx_c claims
        # to contain the wrong columns after migration.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename")["actual"]["structure"][2]["output"] = "id"
        results.append(check("t05 rename destination members wrong rejected", a, "structure", manifest=mt5))

        # Mutation: the destination's pre-audit absence precondition dropped —
        # without it a present+present rename cannot be told from migration.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename")["actual"]["setup"][2]["verify"] = []
        results.append(check("t05 rename destination precondition dropped rejected", a, "verify count", manifest=mt5))

        # Mutation: the driver rename step failed while the record claims
        # pass — execute rc is pinned against manifest expect_rc.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename")["actual"]["execute"][1]["rc"] = 1
        results.append(check("t05 rename execute failure as pass rejected", a, "execute", manifest=mt5))

        # Mutation: the unqualified destination claimed to land in the source
        # schema — the src.t2 absence oracle must catch it.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename-unqualified")["actual"]["structure"][0]["output"] = "1"
        results.append(check("t05 unqualified destination in src rejected", a, "structure", manifest=mt5))

        # Mutation: the recorded session database rewritten — DATABASE() must
        # equal the request schema the unqualified destination resolved into.
        a = t05_artifact()
        t05_case(a, "TX.meta.t05-rename-unqualified")["actual"]["post_verify"][0]["output"] = "src"
        results.append(check("t05 unqualified session database flipped rejected", a, "post_verify", manifest=mt5))

        # Mutation: the required rename case removed entirely — required ids
        # must match the executed denominator exactly.
        a = t05_artifact()
        a["cases"] = [c for c in a["cases"] if c["case_id"] != "TX.meta.t05-rename"]
        a["executed_count"] = len(a["cases"])
        results.append(check("t05 required rename case removed rejected", a, "not executed", manifest=mt5))

        results.extend(a3_contract_tests(tmp))
        results.extend(t06_contract_tests(tmp))
        results.extend(t08_oracle_migration_tests(tmp))
        results.extend(t23_instance_fact_tests(tmp))
        results.extend(t23n_verify_primitive_tests(tmp))
        results.extend(t23s_manifest_tests(tmp))
        results.extend(ordered_diagnostic_tests())
        results.extend(t31_all_mode_tests())
        results.extend(t24_evidence_tests(tmp))

    failures = results.count(False)
    print(f"contract cases={len(results)} failures={failures}")
    return 1 if failures else 0


def t08_oracle_migration_tests(tmp):
    """Sensitivity for the eleven T08-migrated oracle cells. The nine
    column-position cli cells across T03/T04/T05 and the two T05-A4
    omit-integer metadata cells are validated through the full
    validate_artifact entry: the migrated legal fixture must pass, while
    reverting to the pre-T08 unsupported/incomplete shape, deleting a
    preserved gap or finding, duplicating or cross-pairing findings,
    rebinding identity/policy/SQL, and shrinking manifest+artifact together
    must all still fail."""
    baseline = ddl_golden.load_baseline()
    results = []

    def run(label, artifact, manifest, needle=""):
        failures = ddl_golden.validate_artifact(artifact, manifest, baseline=baseline)
        ok = any(needle in f for f in failures) if needle else not failures
        print(("PASS " if ok else "FAIL ") + label)
        if not ok:
            print(f"  expected={needle!r} actual={failures}")
        results.append(ok)

    def query_records(queries):
        return [{"assert": q["assert"], "sql": q["sql"], "rc": 0,
                 "output": q["expect"], "stderr": ""} for q in queries]

    def step_records(steps):
        return [{"name": s["name"], "sql": s["sql"], "rc": s.get("expect_rc", 0),
                 "stdout": " ".join(s.get("stdout_contains", [])),
                 "stderr": " ".join(s.get("stderr_contains", [])),
                 "verify": query_records(s.get("verify", []))} for s in steps]

    def parsed_from_expect(expected):
        statements = []
        for i, sql in enumerate(expected["statement_sql"]):
            statements.append({"index": i, "raw_sql": sql,
                               "coverage": {"status": expected["statement_coverage"][i]},
                               "findings": [], "evidence_gaps": [], "unsupported": []})
        finding_metadata = collections.defaultdict(collections.deque)
        for e in expected.get("finding_metadata", []):
            finding_metadata[(e["index"], e["rule_id"])].append(e["metadata"])
        for entry in expected.get("finding_entries", []):
            key = (entry["index"], entry["rule_id"])
            metadata = finding_metadata[key].popleft() if finding_metadata[key] else {}
            statements[entry["index"]]["findings"].append({
                "statement_index": entry["index"], "rule_id": entry["rule_id"],
                "level": entry["level"],
                "metadata": copy.deepcopy(metadata)})
        for entry in expected.get("evidence_gap_entries", []):
            statements[entry["index"]]["evidence_gaps"].append(
                {k: v for k, v in entry.items() if k != "index"})
        return {"verdict": expected["verdict"],
                "coverage": {"status": expected["coverage"]},
                "statements": statements, "global_findings": [],
                "diagnostics": [], "unsupported": [],
                "fail_on_triggered": expected.get("fail_on_triggered", False),
                "rule_summary": {"loaded": expected.get("rule_summary_loaded", 4),
                                 "applicable": expected.get("rule_summary_loaded", 4),
                                 "skipped": []}}

    def stub_binary(directory, rule_ids):
        binary = directory / "deltascope"
        catalog = json.dumps({"rules": [{"rule_id": rid} for rid in
                                        sorted(rule_ids or {"ddl.stub.none"})]})
        binary.write_text("#!/bin/sh\nprintf '%s' '" + catalog + "'\n")
        binary.chmod(0o755)
        return binary

    def enabled_rule_ids(manifest):
        ids = set()
        policy = manifest.get("policy") or {}
        ids.update((policy.get("enable") or {}).keys())
        for spec in (policy.get("profiles") or {}).values():
            ids.update((spec.get("enable") or {}).keys())
        return ids

    def db_baseline_cases(task, manifest, templates):
        cases = []
        for key, anchor in manifest["anchors"].items():
            database = fixture_database(anchor, key, baseline)
            for suffix, template in zip(("ddl", "syntax_negative"), templates):
                case = copy.deepcopy(template)
                case.update(case_id=f"{task}.db.{key}.{suffix}", anchor=key)
                if suffix == "ddl":
                    case["actual"]["database"] = database
                cases.append(case)
        return cases

    def cli_audit_case(task, spec, manifest, binary, policies):
        expected = spec["expect"]
        parsed = parsed_from_expect(expected)
        profile = spec.get("policy") or manifest.get("policy_profile", "all-rules-disabled")
        command = ddl_golden.expected_cli_argv(str(binary), spec, policies[profile]["path"])
        if ddl_golden.spec_target_version_raw(spec):
            target_raw = ddl_golden.spec_target_version_raw(spec)
            canonical = ddl_golden.canonical_target_version(target_raw)
            product = "tidb" if spec["dialect"] == "tidb" else "mysql"
            major, minor, patch = (int(p) for p in canonical.split("."))
            validated = (product == "mysql" and (major, minor) in {(5, 7), (8, 0), (8, 4)}) or (product == "tidb" and (major, minor) == (8, 5))
            parsed["version"] = {"product": product, "version": canonical, "major": major, "minor": minor,
                                 "patch": patch, "source": "target", "validated_range": validated}
        actual = {"exit": expected["exit"], "stdout": json.dumps(parsed),
                  "stderr": "", "parsed": parsed}
        if parsed.get("version"):
            actual["version_evidence"] = ddl_golden.version_evidence_record(spec, parsed)
        return {"case_id": f"{task}.cli.{spec['id']}", "kind": "cli_audit",
                "cli_case": spec["id"], "dialect": spec["dialect"],
                "input_sql": spec["sql"], "policy_profile": profile,
                "policy_path": policies[profile]["path"], "command": command,
                "expected": copy.deepcopy(expected),
                "actual": actual,
                "assertions": [{"name": "synthetic control", "ok": True,
                                "detail": "offline validator fixture"}],
                "status": "pass"}

    def cli_metadata_case(task, spec, manifest, binary, policies):
        expected = spec["expect"]
        parsed = parsed_from_expect(expected)
        profile = spec.get("policy") or manifest.get("policy_profile", "all-rules-disabled")
        conn = spec.get("connect") or {}
        command = ddl_golden.expected_cli_argv(str(binary), spec, policies[profile]["path"],
                                               connect=conn)
        anchor = manifest["anchors"][spec["anchor"]]
        if ddl_golden.spec_target_version_raw(spec):
            target_raw = ddl_golden.spec_target_version_raw(spec)
            canonical = ddl_golden.canonical_target_version(target_raw)
            product = "tidb" if spec["dialect"] == "tidb" else "mysql"
            major, minor, patch = (int(p) for p in canonical.split("."))
            validated = (product == "mysql" and (major, minor) in {(5, 7), (8, 0), (8, 4)}) or (product == "tidb" and (major, minor) == (8, 5))
            parsed["version"] = {"product": product, "version": canonical, "major": major, "minor": minor,
                                 "patch": patch, "source": "target", "validated_range": validated}
        actual = {"exit": expected["exit"], "stdout": json.dumps(parsed),
                  "stderr": "", "parsed": parsed,
                  "database": fixture_database(anchor, spec["anchor"], baseline),
                  "setup": step_records(spec.get("setup", [])),
                  "execute": step_records(spec.get("execute", [])),
                  "teardown": step_records(spec.get("teardown", [])),
                  "post_verify": query_records(spec.get("post_verify", [])),
                  "structure": query_records(spec.get("structure", []))}
        target_raw = ddl_golden.spec_target_version_raw(spec)
        if target_raw:
            actual["version_evidence"] = ddl_golden.version_evidence_record(spec, parsed)
        return {"case_id": f"{task}.meta.{spec['id']}", "kind": "cli_metadata",
                "cli_case": spec["id"], "dialect": spec["dialect"], "anchor": spec["anchor"],
                "input_sql": spec["sql"], "policy_profile": profile,
                "policy_path": policies[profile]["path"],
                "connect": {k: v for k, v in conn.items() if k != "password"},
                "command": command, "expected": copy.deepcopy(expected),
                "actual": actual,
                "assertions": [{"name": "synthetic control", "ok": True,
                                "detail": "offline validator fixture"}],
                "status": "pass"}

    def position_subset_artifact(task):
        """Manifest + artifact covering the task's three migrated position cli
        cells plus the locked baseline anchors/dialects."""
        source = json.loads((ddl_golden.MANIFEST_DIR / f"{task}.json").read_text())
        manifest = copy.deepcopy(MANIFEST)
        manifest.update(task_id=task,
                        anchors=copy.deepcopy(source["anchors"]),
                        policy=copy.deepcopy(source.get("policy") or {}),
                        policy_profile=source["policy_profile"],
                        cli_cases=[copy.deepcopy(s) for s in source["cli_cases"]
                                   if s["id"] in {"mysql-alter-add-column-position",
                                                  "tidb-alter-add-column-position",
                                                  "mysql-alter-modify-column-position"}])
        directory = tmp / task.lower()
        directory.mkdir()
        artifact = make_artifact(directory)
        binary = stub_binary(directory, enabled_rule_ids(manifest))
        artifact["cli"]["sha256"] = ddl_golden.sha256_file(binary)
        policies = ddl_golden.make_policies(str(binary), directory, manifest)
        artifact.update(task_id=task, policies=list(policies.values()),
                        policy_profile=policies[manifest["policy_profile"]])
        templates = copy.deepcopy(artifact["cases"][:2])
        artifact["cases"] = db_baseline_cases(task, manifest, templates)
        artifact["cases"] += [cli_audit_case(task, spec, manifest, binary, policies)
                              for spec in manifest["cli_cases"]]
        manifest["required_case_ids"] = [c["case_id"] for c in artifact["cases"]]
        artifact["required_case_ids"] = list(manifest["required_case_ids"])
        artifact["executed_count"] = len(artifact["cases"])
        return artifact, manifest

    def update_stdout(case):
        case["actual"]["stdout"] = json.dumps(case["actual"]["parsed"])

    # --- T03/T04 position cells ------------------------------------------------
    for task in ("T03", "T04"):
        artifact, manifest = position_subset_artifact(task)
        tag = task.lower()
        run(f"{tag} migrated position control passes", artifact, manifest)

        def fresh():
            return copy.deepcopy(artifact)

        # Reverting to the pre-T08 unsupported/incomplete shape must fail.
        a = fresh()
        case = next(c for c in a["cases"] if c.get("cli_case") == "mysql-alter-add-column-position")
        case["actual"]["exit"] = 1
        case["actual"]["parsed"] = {
            "verdict": "review", "coverage": {"status": "incomplete"},
            "statements": [{"index": 0, "raw_sql": "ALTER TABLE t ADD COLUMN c INT FIRST;",
                            "coverage": {"status": "incomplete"}, "findings": [],
                            "evidence_gaps": [], "unsupported": []}],
            "global_findings": [],
            "diagnostics": [{"level": "notice", "message": "column position unsupported"}],
            "unsupported": [{"index": 0, "feature": "alter_table.add_columns.column_position",
                             "reason": "parsed by the shared parser but not covered by audited semantics"}],
            "fail_on_triggered": False}
        update_stdout(case)
        run(f"{tag} reverted pre-T08 unsupported shape rejected", a, manifest, "unsupported")

        # Unverified state must stay unverified: complete coverage on the
        # compat-gapped MODIFY cell is a fabrication.
        if task != "T03":
            a = fresh()
            case = next(c for c in a["cases"] if c.get("cli_case") == "mysql-alter-modify-column-position")
            case["actual"]["parsed"]["statements"][0]["evidence_gaps"] = []
            case["actual"]["parsed"]["statements"][0]["coverage"]["status"] = "complete"
            case["actual"]["parsed"]["coverage"]["status"] = "complete"
            case["actual"]["parsed"]["verdict"] = "pass"
            update_stdout(case)
            run(f"{tag} deleted preserved gap laundered to complete rejected", a, manifest, "gap")

        # Identity rebinding must fail on every axis.
        a = fresh()
        case = next(c for c in a["cases"] if c.get("cli_case") == "mysql-alter-add-column-position")
        case["actual"]["parsed"]["statements"][0]["raw_sql"] = "ALTER TABLE t ADD COLUMN c INT AFTER id;"
        update_stdout(case)
        run(f"{tag} rebound statement SQL rejected", a, manifest, "raw SQL")
        a = fresh()
        case = next(c for c in a["cases"] if c.get("cli_case") == "mysql-alter-add-column-position")
        case["policy_profile"] = "nonexistent-profile"
        run(f"{tag} rebound policy profile rejected", a, manifest, "policy")
        a = fresh()
        case = next(c for c in a["cases"] if c.get("cli_case") == "mysql-alter-add-column-position")
        case["cli_case"] = "mysql-alter-modify-column-position"
        run(f"{tag} rebound case identity rejected", a, manifest, "differs")

        # Deleting a migrated cell from manifest and artifact together must
        # still fail on the independent oracle.
        a = fresh()
        m = copy.deepcopy(manifest)
        victim = f"{task}.cli.mysql-alter-add-column-position"
        a["cases"] = [c for c in a["cases"] if c["case_id"] != victim]
        a["executed_count"] = len(a["cases"])
        a["required_case_ids"].remove(victim)
        m["cli_cases"] = [s for s in m["cli_cases"]
                          if s["id"] != "mysql-alter-add-column-position"]
        m["required_case_ids"].remove(victim)
        run(f"{tag} migrated cell deleted on both sides rejected", a, m, "position migration")

        # Weakening the authorized expect on the manifest side alone must fail.
        m = copy.deepcopy(manifest)
        spec = next(s for s in m["cli_cases"] if s["id"] == "mysql-alter-add-column-position")
        spec["expect"]["coverage"] = "incomplete"
        run(f"{tag} weakened manifest expect rejected", artifact, m, "position migration")

    # --- T05: position cells + omit-integer metadata cells ---------------------
    source = json.loads((ddl_golden.MANIFEST_DIR / "T05.json").read_text())
    manifest = copy.deepcopy(MANIFEST)
    manifest.update(task_id="T05", anchors=copy.deepcopy(source["anchors"]),
                    policy=copy.deepcopy(source["policy"]),
                    policy_profile=source["policy_profile"],
                    metadata_cases=[copy.deepcopy(s) for s in source["metadata_cases"]
                                    if s["id"].startswith(("t05-a3-", "t05-a4-", "t05-a5-", "t05-a6-"))],
                    cli_cases=[copy.deepcopy(s) for s in source["cli_cases"]
                               if s["id"].startswith(("t05-a3-", "t05-a4-", "t05-a5-", "t05-a6-"))
                               or s["id"] in {"mysql-alter-add-column-position",
                                              "tidb-alter-add-column-position",
                                              "mysql-alter-modify-column-position"}])
    directory = tmp / "t05"
    directory.mkdir()
    artifact = make_artifact(directory)
    binary = stub_binary(directory, enabled_rule_ids(manifest))
    artifact["cli"]["sha256"] = ddl_golden.sha256_file(binary)
    policies = ddl_golden.make_policies(str(binary), directory, manifest)
    artifact.update(task_id="T05", policies=list(policies.values()),
                    policy_profile=policies[manifest["policy_profile"]])
    templates = copy.deepcopy(artifact["cases"][:2])
    artifact["cases"] = db_baseline_cases("T05", manifest, templates)
    artifact["cases"] += [cli_metadata_case("T05", spec, manifest, binary, policies)
                          for spec in manifest["metadata_cases"]]
    artifact["cases"] += [cli_audit_case("T05", spec, manifest, binary, policies)
                          for spec in manifest["cli_cases"]]
    manifest["required_case_ids"] = [c["case_id"] for c in artifact["cases"]]
    artifact["required_case_ids"] = list(manifest["required_case_ids"])
    artifact["executed_count"] = len(artifact["cases"])

    run("t05 migration control passes", artifact, manifest)

    def fresh_omit():
        candidate = copy.deepcopy(artifact)
        case = next(c for c in candidate["cases"]
                    if c.get("cli_case") == "t05-a4-mysql84-omit-integer")
        return candidate, case

    # The migrated default finding is load-bearing in both directions: deleting
    # it, or deleting one of the original two, fails the full entry.
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][1]["findings"].pop(1)
    update_stdout(c)
    run("t05 migrated default finding deleted rejected", a, manifest, "finding")
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][1]["findings"].pop(0)
    update_stdout(c)
    run("t05 original unsigned finding deleted rejected", a, manifest, "finding")
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][2]["findings"].pop()
    update_stdout(c)
    run("t05 original nullability finding deleted rejected", a, manifest, "finding")

    # Duplication or substitution cannot launder the three-finding set.
    a, c = fresh_omit()
    f = copy.deepcopy(c["actual"]["parsed"]["statements"][1]["findings"][1])
    c["actual"]["parsed"]["statements"][1]["findings"].append(f)
    update_stdout(c)
    run("t05 duplicated default finding rejected", a, manifest, "finding")
    a, c = fresh_omit()
    findings = c["actual"]["parsed"]["statements"][1]["findings"]
    findings[0]["metadata"] = copy.deepcopy(findings[1]["metadata"])
    update_stdout(c)
    run("t05 default metadata substituted for unsigned rejected", a, manifest, "finding metadata")

    # Wrong attribution axes on the default finding all fail.
    a, c = fresh_omit()
    f = c["actual"]["parsed"]["statements"][1]["findings"].pop(1)
    f["statement_index"] = 2
    c["actual"]["parsed"]["statements"][2]["findings"].append(f)
    update_stdout(c)
    run("t05 default finding moved to statement 2 rejected", a, manifest, "finding")
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][1]["findings"][1]["metadata"]["column_name"] = "id"
    c["actual"]["parsed"]["statements"][1]["findings"][1]["metadata"]["name"] = "id"
    update_stdout(c)
    run("t05 default finding wrong column rejected", a, manifest, "finding metadata")
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][1]["findings"][1]["metadata"]["source_default"] = "null"
    update_stdout(c)
    run("t05 default finding wrong transition class rejected", a, manifest, "finding metadata")

    # Policy, case identity, and SQL rebinding all fail.
    a, c = fresh_omit()
    c["policy_profile"] = "t05-a6-drop-column-isolated"
    run("t05 omit-integer rebound policy rejected", a, manifest, "policy")
    a, c = fresh_omit()
    c["cli_case"] = "t05-a4-mysql84-pk-not-null"
    run("t05 omit-integer rebound case rejected", a, manifest, "differs")
    a, c = fresh_omit()
    c["actual"]["parsed"]["statements"][1]["raw_sql"] = "ALTER TABLE t MODIFY COLUMN c BIGINT;"
    update_stdout(c)
    run("t05 omit-integer rebound statement SQL rejected", a, manifest, "raw SQL")

    # Shrinking or weakening the migrated oracle on both sides still fails on
    # the independent a4 contract and the position migration contract.
    a, c = fresh_omit()
    m = copy.deepcopy(manifest)
    victim = "T05.meta.t05-a4-mysql84-omit-integer"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(victim)
    run("t05 omit-integer deleted on both sides rejected", a, m, "T05-A4")
    m = copy.deepcopy(manifest)
    spec = next(s for s in m["metadata_cases"] if s["id"] == "t05-a4-mysql84-omit-integer")
    spec["expect"]["finding_metadata"].pop(1)
    spec["expect"]["finding_entries"].pop(1)
    spec["expect"]["findings"] = 2
    run("t05 omit-integer default finding un-declared rejected", artifact, m, "T05-A4")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T05.cli.mysql-alter-add-column-position"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["cli_cases"] = [s for s in m["cli_cases"] if s["id"] != "mysql-alter-add-column-position"]
    m["required_case_ids"].remove(victim)
    run("t05 position cell deleted on both sides rejected", a, m, "position migration")

    return results


def a3_contract_tests(tmp):
    source = json.loads((ddl_golden.MANIFEST_DIR / "T05.json").read_text())
    profile = "t05-drop-recreate-isolated"
    a4_profile = "t05-a4-modify-isolated"
    a5_profile = "t05-a5-column-identity-isolated"
    a6_profile = "t05-a6-drop-column-isolated"
    manifest = copy.deepcopy(MANIFEST)
    manifest.update(task_id="T05", anchors=copy.deepcopy(source["anchors"]),
                    policy={"profiles": {
                        profile: copy.deepcopy(source["policy"]["profiles"][profile]),
                        a4_profile: copy.deepcopy(source["policy"]["profiles"][a4_profile]),
                        a5_profile: copy.deepcopy(source["policy"]["profiles"][a5_profile]),
                        a6_profile: copy.deepcopy(source["policy"]["profiles"][a6_profile]),
                    }},
                    metadata_cases=[copy.deepcopy(s) for s in source["metadata_cases"] if s["id"].startswith(("t05-a3-", "t05-a4-", "t05-a5-", "t05-a6-"))],
                    cli_cases=[copy.deepcopy(s) for s in source["cli_cases"]
                               if s["id"].startswith(("t05-a3-", "t05-a4-", "t05-a5-", "t05-a6-"))
                               or s["id"] in {"mysql-alter-add-column-position",
                                              "tidb-alter-add-column-position",
                                              "mysql-alter-modify-column-position"}])
    baseline = ddl_golden.load_baseline()
    directory = tmp / "a3"
    directory.mkdir()
    artifact = make_artifact(directory)
    binary = directory / "deltascope"
    ids = sorted({rid for spec in manifest["policy"]["profiles"].values() for rid in spec["enable"]})
    catalog = json.dumps({"rules": [{"rule_id": rid} for rid in ids]})
    binary.write_text("#!/bin/sh\nprintf '%s' '" + catalog + "'\n")
    artifact["cli"]["sha256"] = ddl_golden.sha256_file(binary)
    policies = ddl_golden.make_policies(str(binary), directory, manifest)
    artifact.update(task_id="T05", policies=list(policies.values()), policy_profile=policies["all-rules-disabled"])
    templates = copy.deepcopy(artifact["cases"][:2])
    artifact["cases"] = []
    for key, anchor in manifest["anchors"].items():
        database = fixture_database(anchor, key, baseline)
        for suffix, template in zip(("ddl", "syntax_negative"), templates):
            case = copy.deepcopy(template)
            case.update(case_id=f"T05.db.{key}.{suffix}", anchor=key)
            if suffix == "ddl":
                case["actual"]["database"] = database
            artifact["cases"].append(case)

    def query_records(queries):
        return [{"assert": q["assert"], "sql": q["sql"], "rc": 0, "output": q["expect"], "stderr": ""} for q in queries]

    def step_records(steps):
        return [{"name": s["name"], "sql": s["sql"], "rc": s.get("expect_rc", 0),
                 "stdout": " ".join(s.get("stdout_contains", [])), "stderr": " ".join(s.get("stderr_contains", [])),
                 "verify": query_records(s.get("verify", []))} for s in steps]

    for kind, specs in (("meta", manifest["metadata_cases"]), ("cli", manifest["cli_cases"])):
        for spec in specs:
            expected = spec["expect"]
            statements = [{"index": i, "raw_sql": sql, "coverage": {"status": expected["statement_coverage"][i]},
                           "findings": [], "evidence_gaps": []} for i, sql in enumerate(expected["statement_sql"])]
            finding_metadata = collections.defaultdict(collections.deque)
            for entry in expected.get("finding_metadata", []):
                finding_metadata[(entry["index"], entry["rule_id"])].append(entry["metadata"])
            for entry in expected.get("finding_entries", []):
                key = (entry["index"], entry["rule_id"])
                metadata = finding_metadata[key].popleft() if finding_metadata[key] else {}
                statements[entry["index"]]["findings"].append({
                    "statement_index": entry["index"], "rule_id": entry["rule_id"], "level": entry["level"],
                    "metadata": copy.deepcopy(metadata)})
            for entry in expected.get("evidence_gap_entries", []):
                statements[entry["index"]]["evidence_gaps"].append({k: v for k, v in entry.items() if k != "index"})
            parsed = {"verdict": expected["verdict"], "coverage": {"status": expected["coverage"]},
                      "statements": statements, "global_findings": [], "diagnostics": [], "unsupported": [],
                      "fail_on_triggered": expected.get("fail_on_triggered", False),
                      "rule_summary": {"loaded": expected.get("rule_summary_loaded", 5)}}
            target_raw = ddl_golden.spec_target_version_raw(spec)
            if target_raw:
                canonical = ddl_golden.canonical_target_version(target_raw)
                major, minor, patch = (int(part) for part in canonical.split("."))
                product = "tidb" if spec["dialect"] == "tidb" else "mysql"
                validated = (product == "mysql" and (major, minor) in {(5, 7), (8, 0), (8, 4)}) or (product == "tidb" and (major, minor) == (8, 5))
                parsed["version"] = {"product": product, "version": canonical, "major": major, "minor": minor,
                                     "patch": patch, "source": "target", "validated_range": validated}
            case_profile = spec.get("policy") or manifest.get("policy_profile") or "all-rules-disabled"
            command = [str(binary), "audit", "--dialect", spec["dialect"], "--sql", spec["sql"],
                       "--config", policies[case_profile]["path"], "--format", "json"]
            case = {"case_id": f"T05.{kind}.{spec['id']}", "kind": "cli_metadata" if kind == "meta" else "cli_audit",
                    "cli_case": spec["id"], "dialect": spec["dialect"], "input_sql": spec["sql"],
                    "policy_profile": case_profile, "policy_path": policies[case_profile]["path"], "command": command,
                    "expected": copy.deepcopy(expected),
                    "actual": {"exit": expected["exit"], "stdout": json.dumps(parsed), "stderr": "", "parsed": parsed},
                    "assertions": [{"name": "synthetic control", "ok": True, "detail": "offline validator fixture"}], "status": "pass"}
            if kind == "meta":
                anchor = manifest["anchors"][spec["anchor"]]
                case["anchor"] = spec["anchor"]
                case["connect"] = {k: v for k, v in spec["connect"].items() if k != "password"}
                for field in ("host", "port", "user", "password_env", "schema"):
                    if field in spec["connect"]:
                        command += ["--" + field.replace("_", "-"), str(spec["connect"][field])]
                case["actual"]["database"] = fixture_database(anchor, spec["anchor"], baseline)
                for field in ("setup", "execute", "teardown"):
                    case["actual"][field] = step_records(spec[field])
                for field in ("post_verify", "structure"):
                    case["actual"][field] = query_records(spec[field])
            command += spec["args"]
            if ddl_golden.spec_target_version_raw(spec):
                case["actual"]["version_evidence"] = ddl_golden.version_evidence_record(spec, parsed)
            artifact["cases"].append(case)
    manifest["required_case_ids"] = [c["case_id"] for c in artifact["cases"]]
    artifact["required_case_ids"] = list(manifest["required_case_ids"])
    artifact["executed_count"] = len(artifact["cases"])
    results = []

    def run(name, modified, needle="", changed_manifest=None):
        failures = ddl_golden.validate_artifact(modified, changed_manifest or manifest, baseline=baseline)
        ok = any(needle in f for f in failures) if needle else not failures
        print(("PASS " if ok else "FAIL ") + name)
        if not ok:
            print(f"  expected={needle!r} actual={failures}")
        results.append(ok)

    def fresh(suffix="mysql84-drop-recreate"):
        candidate = copy.deepcopy(artifact)
        case = next(c for c in candidate["cases"] if c.get("cli_case") == "t05-a3-" + suffix)
        return candidate, case

    def update_stdout(case):
        case["actual"]["stdout"] = json.dumps(case["actual"]["parsed"])

    run("a3 valid synthetic control", artifact)
    a, c = fresh()
    del c["actual"]["parsed"]["statements"][1]
    update_stdout(c)
    run("a3 missing DROP statement rejected", a, "statements")
    a, c = fresh()
    c["actual"]["parsed"]["statements"][1]["raw_sql"] = "SELECT 1;"
    update_stdout(c)
    run("a3 same-length DROP replacement rejected", a, "raw SQL")
    a, c = fresh()
    del c["actual"]["execute"][1]
    run("a3 missing DROP execute rejected", a, "execute")
    a, c = fresh()
    c["actual"]["execute"][1]["rc"] = 1
    run("a3 failed DROP claiming pass rejected", a, "execute")
    a, c = fresh()
    c["actual"]["execute"][1]["verify"] = []
    run("a3 missing intermediate verify rejected", a, "verify count")
    for field, value, needle in (("output", "1", "output mismatch"), ("rc", 1, "output mismatch"),
                                  ("sql", "SELECT 0", "identity mismatch"), ("assert", "other", "identity mismatch")):
        a, c = fresh()
        c["actual"]["execute"][1]["verify"][0][field] = value
        run("a3 intermediate verify " + field + " mutation rejected", a, needle)
    a, c = fresh()
    c["actual"]["execute"][2]["verify"] = c["actual"]["execute"][1].pop("verify")
    run("a3 intermediate verify moved after recreate rejected", a, "verify count")
    for index in (1, 2, 3, 4, 5):
        a, c = fresh()
        c["actual"]["structure"][index]["output"] = "old_c"
        run(f"a3 stale structure oracle {index} rejected", a, "structure")
    a, c = fresh("mysql84-drop-recreate-old-column")
    c["actual"]["parsed"]["statements"][5]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    update_stdout(c)
    run("a3 missing old-column blocker rejected", a, "findings")
    a, c = fresh("mysql84-drop-recreate-old-column")
    c["actual"]["parsed"]["statements"][5]["findings"][0]["metadata"]["column"] = "id"
    update_stdout(c)
    run("a3 old-column blocker identity rejected", a, "finding metadata")
    a, c = fresh("mysql84-drop-recreate-old-column")
    finding = c["actual"]["parsed"]["statements"][5]["findings"].pop()
    finding["statement_index"] = 2
    c["actual"]["parsed"]["statements"][2]["findings"].append(finding)
    update_stdout(c)
    run("a3 old-column blocker wrong statement rejected", a, "finding entries")
    a, c = fresh("mysql84-drop-recreate-old-column")
    finding = c["actual"]["parsed"]["statements"][5]["findings"].pop()
    c["actual"]["parsed"]["statements"][2]["findings"].append(finding)
    update_stdout(c)
    run("a3 nested finding owner mismatch rejected", a, "finding statement ownership")
    a, c = fresh("mysql84-drop-recreate-old-column")
    finding = c["actual"]["parsed"]["statements"][5]["findings"].pop()
    c["actual"]["parsed"]["global_findings"].append(finding)
    update_stdout(c)
    run("a3 statement finding moved to global rejected", a, "finding statement ownership")
    a, c = fresh("mysql-drop-unknown")
    c["actual"]["parsed"]["statements"][0]["evidence_gaps"] = []
    c["actual"]["parsed"]["statements"][0]["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    update_stdout(c)
    run("a3 unknown DROP gap deleted rejected", a, "gap")
    a, c = fresh("mysql84-drop-absent")
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("a3 driver success cannot erase policy blocker", a, "findings")
    a, c = fresh("mysql84-drop-absent")
    c["actual"]["execute"][0]["stderr"] = "ERROR 1045 Access denied"
    run("a3 permission error cannot replace unknown-table error", a, "stderr marker")
    a, c = fresh("tidb85-drop-if-exists-absent")
    c["actual"]["execute"][0]["stdout"] = ""
    run("a3 missing same-call IF EXISTS note rejected", a, "stdout marker")
    a, c = fresh()
    artifact_id = c["case_id"]
    a["cases"] = [item for item in a["cases"] if item["case_id"] != artifact_id]
    a["executed_count"] -= 1
    run("a3 required case missing rejected", a, "not executed")
    m = copy.deepcopy(manifest)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(artifact_id)
    a["required_case_ids"].remove(artifact_id)
    run("a3 manifest and artifact shrunk together rejected", a, "T05-A3", m)
    a, c = fresh()
    m = copy.deepcopy(manifest)
    next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])["execute"][1]["verify"] = []
    c["actual"]["execute"][1]["verify"] = []
    run("a3 intermediate oracle removed on both sides rejected", a, "T05-A3", m)
    a, c = fresh()
    m = copy.deepcopy(manifest)
    next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("a3 wrong profile cannot substitute five-rule policy", a, "T05-A3", m)
    a, c = fresh()
    m = copy.deepcopy(manifest)
    del m["policy"]["profiles"][profile]["enable"]["ddl.table.drop.exists.require"]
    run("a3 DROP rule missing from profile rejected", a, "T05-A3", m)
    a, c = fresh()
    c["actual"]["parsed"]["rule_summary"]["loaded"] = 4
    update_stdout(c)
    run("a3 four loaded rules rejected", a, "loaded rule count")
    a, c = fresh()
    spec = next(s for s in manifest["metadata_cases"] if s["id"] == c["cli_case"])
    calls = []
    present = False
    table_query = spec["execute"][1]["verify"][0]["sql"]
    answers = {q["sql"]: q["expect"] for q in spec["structure"]}

    def database_call(anchor, sql, database=None, silent=True, via_stdin=False):
        nonlocal present
        calls.append(sql)
        if sql == "SELECT VERSION()":
            return 0, "8.4.10", ""
        if sql.startswith("DROP TABLE"):
            present = False
        elif sql.startswith("CREATE TABLE"):
            present = True
        if sql == table_query:
            return 0, "1" if present else "0", ""
        return 0, answers.get(sql, ""), ""

    with mock.patch.object(ddl_golden, "db_exec", side_effect=database_call), \
            mock.patch.object(ddl_golden, "image_digest", return_value="mysql@sha256:stub"), \
            mock.patch.object(ddl_golden, "run_cmd", return_value=(0, c["actual"]["stdout"], "")):
        recorded = ddl_golden.execute_metadata_case(manifest, "mysql84", str(binary), policies, spec)
    # cmd_run merges run-level identity facts into each case db record; mirror
    # that merge here so the runner-produced record validates standalone.
    recorded["actual"]["database"].update(fixture_database(manifest["anchors"]["mysql84"], "mysql84", baseline))
    drop_position = calls.index("DROP TABLE t")
    immediate = calls[drop_position + 1:drop_position + 3] == [table_query, "CREATE TABLE t (id INT PRIMARY KEY)"]
    print(("PASS " if immediate else "FAIL ") + "a3 runner queries absence before recreating")
    results.append(immediate)
    a["cases"][a["cases"].index(c)] = recorded
    run("a3 runner-produced synthetic case validates", a)

    def a4(suffix="mysql84-narrow"):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"] if item.get("cli_case") == "t05-a4-" + suffix)
        return candidate, case

    run("a4 valid synthetic control", artifact)
    a, c = a4()
    del c["actual"]["parsed"]["statements"][1]
    update_stdout(c)
    run("a4 intermediate VARCHAR(20) statement deleted rejected", a, "statements")
    a, c = a4()
    c["actual"]["parsed"]["statements"][1]["raw_sql"] = c["actual"]["parsed"]["statements"][1]["raw_sql"].replace("VARCHAR(20)", "VARCHAR(10)")
    update_stdout(c)
    run("a4 intermediate 20 rewritten as 10 rejected", a, "raw SQL")
    a, c = a4()
    c["actual"]["execute"][1]["verify"][0]["output"] = c["actual"]["execute"][1]["verify"][0]["output"].replace(":20:", ":10:", 1)
    run("a4 intermediate 20 column probe rewritten as 10 rejected", a, "output mismatch")
    a, c = a4("mysql84-narrow-then-18")
    c["actual"]["execute"][2]["verify"][0]["output"] = c["actual"]["execute"][2]["verify"][0]["output"].replace(":15:", ":10:", 1)
    run("a4 fourth statement disagrees with the 15 post-state rejected", a, "output mismatch")
    a, c = a4("mysql84-narrow-then-18")
    c["actual"]["parsed"]["statements"][2]["findings"][0]["metadata"]["source_length"] = 10
    update_stdout(c)
    run("a4 fourth-path shrink source no longer 20 rejected", a, "finding metadata")
    a, c = a4("mysql84-wide-then-25")
    c["actual"]["parsed"]["statements"][3]["findings"][0]["metadata"]["source_length"] = 20
    update_stdout(c)
    run("a4 widen-then-25 uses the old 20 instead of 30 rejected", a, "finding metadata")
    a, c = a4()
    finding = c["actual"]["parsed"]["statements"][2]["findings"].pop()
    finding["statement_index"] = 1
    c["actual"]["parsed"]["statements"][1]["findings"].append(finding)
    update_stdout(c)
    run("a4 shrink finding on the wrong statement rejected", a, "finding entries")
    a, c = a4()
    metadata = c["actual"]["parsed"]["statements"][2]["findings"][0]["metadata"]
    metadata["name"] = "id"
    metadata["column_name"] = "id"
    update_stdout(c)
    run("a4 shrink finding on the wrong column rejected", a, "finding metadata")
    a, c = a4()
    metadata = c["actual"]["parsed"]["statements"][2]["findings"][0]["metadata"]
    metadata["source_length"], metadata["target_length"] = metadata["target_length"], metadata["source_length"]
    update_stdout(c)
    run("a4 source and target lengths swapped rejected", a, "finding metadata")
    a, c = a4()
    c["actual"]["execute"][2]["rc"] = 1
    c["actual"]["execute"][2]["stderr"] = "ERROR 1265 Data truncated"
    run("a4 policy reject recorded as a native driver error rejected", a, "execute")
    a, c = a4("mysql-narrow-offline")
    c["actual"]["parsed"]["statements"][0]["evidence_gaps"] = []
    c["actual"]["parsed"]["statements"][0]["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    update_stdout(c)
    run("a4 offline create gap deleted rejected", a, "gap")
    a, c = a4("mysql-narrow-offline")
    c["actual"]["parsed"]["statements"][0]["evidence_gaps"][0]["reason_code"] = "missing_source_column"
    update_stdout(c)
    run("a4 offline create gap forged rejected", a, "gap")
    a, c = a4()
    c["actual"]["execute"][1]["verify"] = []
    run("a4 per-step verify deleted rejected", a, "verify count")
    a, c = a4()
    c["actual"]["execute"][2]["verify"] = c["actual"]["execute"][1].pop("verify")
    run("a4 per-step verify shifted rejected", a, "verify count")
    a, c = a4("mysql84-omit-integer")
    c["actual"]["execute"][1]["verify"][0]["output"] = "int:signed:YES:1:old"
    run("a4 omitted default and comment left behind rejected", a, "output mismatch")
    a, c = a4("mysql84-pk-not-null")
    c["actual"]["execute"][1]["verify"][0]["output"] = "bigint:YES"
    run("a4 primary key not-null oracle lost rejected", a, "output mismatch")
    a, c = a4("tidb85-pk-unsigned")
    c["actual"]["execute"][1]["stderr"] = ""
    run("a4 tidb primary-key signedness marker dropped rejected", a, "missing stderr marker")
    a, c = a4("tidb85-pk-unsigned")
    c["actual"]["execute"][1]["rc"] = 0
    run("a4 tidb primary-key signedness recorded as success rejected", a, "rc ")
    a, c = a4("tidb85-pk-unsigned")
    c["actual"]["parsed"]["statements"][2]["evidence_gaps"] = []
    c["actual"]["parsed"]["statements"][2]["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    update_stdout(c)
    run("a4 tidb primary-key signedness successor gap deleted rejected", a, "gap")
    a, c = a4()
    artifact_id = c["case_id"]
    a["cases"] = [item for item in a["cases"] if item["case_id"] != artifact_id]
    a["executed_count"] -= 1
    m = copy.deepcopy(manifest)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(artifact_id)
    a["required_case_ids"].remove(artifact_id)
    run("a4 manifest and artifact shrunk together rejected", a, "T05-A4", m)
    a, c = a4()
    m = copy.deepcopy(manifest)
    next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("a4 wrong profile cannot substitute four-rule policy", a, "T05-A4", m)
    a, c = a4()
    m = copy.deepcopy(manifest)
    del m["policy"]["profiles"]["t05-a4-modify-isolated"]["enable"]["ddl.alter.modify_column.compatibility.require"]
    run("a4 compatibility rule removed from profile rejected", a, "T05-A4", m)
    a, c = a4()
    c["actual"]["parsed"]["rule_summary"]["loaded"] = 5
    update_stdout(c)
    run("a4 loaded rule count other than 4 rejected", a, "loaded rule count")

    def a5(suffix="mysql84-change"):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"] if item.get("cli_case") == "t05-a5-" + suffix)
        return candidate, case

    run("a5 valid synthetic control", artifact)
    a, c = a5()
    del c["actual"]["parsed"]["statements"][1]
    update_stdout(c)
    run("a5 rename statement deleted rejected", a, "statements")
    a, c = a5()
    c["actual"]["execute"][1]["sql"] = c["actual"]["execute"][0]["sql"]
    run("a5 rename statement shifted rejected", a, "identity mismatch")
    a, c = a5()
    c["actual"]["execute"][1]["verify"][0]["output"] = "id,c"
    run("a5 old column still present rejected", a, "output mismatch")
    a, c = a5()
    c["actual"]["execute"][1]["verify"][1]["output"] = c["actual"]["execute"][1]["verify"][1]["output"].replace(":10:", ":20:", 1)
    run("a5 length after rename is not 10 rejected", a, "output mismatch")
    a, c = a5()
    c["actual"]["execute"][2]["verify"][0]["output"] = c["actual"]["execute"][2]["verify"][0]["output"].replace(":20:", ":10:", 1)
    run("a5 length after modify is not 20 rejected", a, "output mismatch")
    a, c = a5("mysql84-change-rebind")
    c["actual"]["structure"][3]["output"] = "idx_c2"
    run("a5 idx_c renamed instead of its columns rejected", a, "output 'idx_c2'")
    a, c = a5("mysql84-change-rebind")
    c["actual"]["execute"][1]["verify"][3]["output"] = "k,c2"
    run("a5 composite key order reversed rejected", a, "output mismatch")
    a, c = a5("mysql84-change-rebind")
    c["actual"]["execute"][1]["verify"][4]["output"] = "int:YES"
    run("a5 primary key not-null lost rejected", a, "output mismatch")
    a, c = a5("mysql84-change-old-index")
    c["actual"]["execute"][3]["stderr"] = "ERROR 1045 Access denied"
    run("a5 old-name negative disguised as a permission error rejected", a, "missing stderr marker")
    a, c = a5("mysql84-change-conflict")
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("a5 conflict finding missing rejected", a, "findings")
    a, c = a5("mysql84-change-conflict")
    finding = c["actual"]["parsed"]["statements"][0]["findings"].pop()
    c["actual"]["parsed"]["global_findings"].append(finding)
    update_stdout(c)
    run("a5 conflict finding on the wrong statement rejected", a, "finding statement ownership")
    a, c = a5("mysql-rename-offline")
    c["actual"]["parsed"]["statements"][1]["evidence_gaps"] = []
    c["actual"]["parsed"]["statements"][1]["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    update_stdout(c)
    run("a5 missing version recorded as complete rejected", a, "gap")
    a, c = a5("mysql-rename-offline-900")
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    for statement in c["actual"]["parsed"]["statements"]:
        statement["coverage"]["status"] = "complete"
        statement["evidence_gaps"] = []
    update_stdout(c)
    run("a5 out-of-range version recorded as complete rejected", a, "out-of-range version recorded as complete")
    a, c = a5("mysql57-rename-version")
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("a5 known 5.7 recorded as supported rejected", a, "findings")
    a, c = a5("mysql57-rename-version")
    c["actual"]["execute"][0]["stderr"] = c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"]
    run("a5 version blocker mixed into the native channel rejected", a, "missing stderr marker")
    a, c = a5()
    m = copy.deepcopy(manifest)
    del m["policy"]["profiles"][a5_profile]["enable"]["ddl.alter.rename_column.version.require"]
    run("a5 profile dropped the version rule rejected", a, "T05-A5", m)
    a, c = a5()
    m = copy.deepcopy(manifest)
    del m["policy"]["profiles"][a5_profile]["enable"]["ddl.alter.change_column.target.exists.forbid"]
    run("a5 profile dropped the change target rule rejected", a, "T05-A5", m)
    a, c = a5()
    m = copy.deepcopy(manifest)
    del m["policy"]["profiles"][a5_profile]["enable"]["ddl.alter.rename_column.target.exists.forbid"]
    run("a5 profile dropped the rename target rule rejected", a, "T05-A5", m)
    a, c = a5()
    artifact_id = c["case_id"]
    a["cases"] = [item for item in a["cases"] if item["case_id"] != artifact_id]
    a["executed_count"] -= 1
    m = copy.deepcopy(manifest)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(artifact_id)
    a["required_case_ids"].remove(artifact_id)
    run("a5 manifest and artifact shrunk together rejected", a, "T05-A5", m)
    a, c = a5()
    c["actual"]["parsed"]["rule_summary"]["loaded"] = 8
    update_stdout(c)
    run("a5 loaded rule count other than 11 rejected", a, "loaded rule count")

    def a6(suffix="mysql84-drop"):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"] if item.get("cli_case") == "t05-a6-" + suffix)
        return candidate, case

    run("a6 valid synthetic control", artifact)
    a, c = a6()
    del c["actual"]["parsed"]["statements"][1]
    update_stdout(c)
    run("a6 DROP statement deleted rejected", a, "statements")
    a, c = a6()
    c["actual"]["parsed"]["statements"][1]["raw_sql"] = "SELECT 1;"
    update_stdout(c)
    run("a6 DROP statement replaced rejected", a, "raw SQL")
    a, c = a6()
    c["actual"]["execute"][1]["sql"] = c["actual"]["execute"][0]["sql"]
    run("a6 DROP statement shifted rejected", a, "identity mismatch")
    a, c = a6()
    del c["actual"]["execute"][1]
    run("a6 DROP execute step deleted rejected", a, "execute")
    a, c = a6()
    c["actual"]["execute"][1]["rc"] = 1
    run("a6 failed DROP claiming pass rejected", a, "execute")
    a, c = a6()
    c["actual"]["execute"][1]["verify"] = []
    run("a6 missing immediate DROP verify rejected", a, "verify count")
    a, c = a6()
    c["actual"]["execute"][2]["verify"] = c["actual"]["execute"][1].pop("verify")
    run("a6 DROP verify moved after MODIFY rejected", a, "verify count")
    a, c = a6()
    c["actual"]["execute"][1]["verify"][0]["output"] = "id,obsolete,keep_c"
    run("a6 obsolete still present rejected", a, "output mismatch")
    a, c = a6()
    c["actual"]["execute"][1]["verify"][0]["output"] = "id"
    run("a6 keep_c lost rejected", a, "output mismatch")
    a, c = a6()
    c["actual"]["execute"][1]["verify"][0]["output"] = "keep_c,id"
    run("a6 column order reversed rejected", a, "output mismatch")
    a, c = a6()
    c["actual"]["execute"][1]["verify"][2]["output"] = c["actual"]["execute"][1]["verify"][2]["output"].replace(":10:", ":20:", 1)
    run("a6 length 10 recorded as 20 rejected", a, "output mismatch")
    a, c = a6()
    c["actual"]["execute"][2]["verify"][0]["output"] = c["actual"]["execute"][2]["verify"][0]["output"].replace(":20:", ":10:", 1)
    run("a6 length 20 recorded as 10 rejected", a, "output mismatch")
    a, c = a6()
    c["actual"]["execute"][1]["verify"][3]["output"] = "keep_c"
    run("a6 primary key lost rejected", a, "output mismatch")
    a, c = a6("mysql84-unrelated-index")
    c["actual"]["execute"][1]["verify"][4]["output"] = ""
    run("a6 unrelated index lost rejected", a, "output mismatch")
    a, c = a6("mysql84-unrelated-index")
    c["actual"]["execute"][1]["verify"][5]["output"] = "keep_c,id"
    run("a6 unrelated key order reversed rejected", a, "output mismatch")
    a, c = a6("mysql84-readd")
    c["actual"]["execute"][2]["verify"][1]["output"] = "int:1:7:retired"
    run("a6 readd reused the old definition rejected", a, "output mismatch")
    a, c = a6("mysql84-drop-old-index")
    c["actual"]["parsed"]["statements"][3]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("a6 old-column finding missing rejected", a, "findings")
    a, c = a6("mysql84-drop-old-index")
    finding = c["actual"]["parsed"]["statements"][3]["findings"].pop()
    finding["statement_index"] = 0
    c["actual"]["parsed"]["statements"][0]["findings"].append(finding)
    update_stdout(c)
    run("a6 old-column finding on the wrong statement rejected", a, "finding entries")
    a, c = a6("mysql84-drop-old-index")
    c["actual"]["parsed"]["statements"][3]["findings"][0]["metadata"]["column"] = "keep_c"
    update_stdout(c)
    run("a6 old-column finding names the wrong column rejected", a, "finding metadata")
    a, c = a6("mysql84-drop-old-index")
    c["actual"]["execute"][3]["stderr"] = "ERROR 1045 Access denied"
    run("a6 old-column negative disguised as a permission error rejected", a, "missing stderr marker")
    a, c = a6("mysql-drop-offline")
    c["actual"]["parsed"]["statements"][0]["evidence_gaps"] = []
    c["actual"]["parsed"]["statements"][0]["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    update_stdout(c)
    run("a6 offline CREATE gap deleted rejected", a, "gap")
    for rule_id, label in (
        ("ddl.alter.drop_column.exists.require", "drop existence"),
        ("ddl.alter.modify_column.compatibility.require", "compatibility"),
        ("ddl.create_index.columns.exists.require", "index column"),
    ):
        a, c = a6()
        m = copy.deepcopy(manifest)
        del m["policy"]["profiles"][a6_profile]["enable"][rule_id]
        run(f"a6 profile dropped the {label} rule rejected", a, "T05-A6", m)
    a, c = a6()
    artifact_id = c["case_id"]
    a["cases"] = [item for item in a["cases"] if item["case_id"] != artifact_id]
    a["executed_count"] -= 1
    m = copy.deepcopy(manifest)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(artifact_id)
    a["required_case_ids"].remove(artifact_id)
    run("a6 manifest and artifact shrunk together rejected", a, "T05-A6", m)
    a, c = a6()
    m = copy.deepcopy(manifest)
    spec = next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])
    spec["execute"][1]["verify"] = [item for item in spec["execute"][1]["verify"] if item["assert"] != "obsolete absent after drop"]
    c["actual"]["execute"][1]["verify"] = [item for item in c["actual"]["execute"][1]["verify"] if item["assert"] != "obsolete absent after drop"]
    run("a6 manifest and artifact dropped the intermediate oracle rejected", a, "T05-A6", m)
    a, c = a6()
    c["actual"]["parsed"]["rule_summary"]["loaded"] = 5
    update_stdout(c)
    run("a6 loaded rule count other than 6 rejected", a, "loaded rule count")
    return results


def t06_contract_tests(tmp):
    """T06-A1 (#85) contract mutations: the frozen 32-case CREATE TABLE
    primary-key-presence oracle must survive shrink/rewrite/forge attempts on
    the manifest, the artifact, or both sides together."""
    source = json.loads((ddl_golden.MANIFEST_DIR / "T06.json").read_text())
    manifest = copy.deepcopy(source)
    baseline = ddl_golden.load_baseline()
    directory = tmp / "t06"
    directory.mkdir()
    artifact = make_artifact(directory)
    binary = directory / "deltascope"
    catalog = json.dumps({"rules": [{"rule_id": rid} for rid in (
        ddl_golden.T06_PK_RULE, ddl_golden.T06_PK_NN_RULE, ddl_golden.T06_DEFAULT_RULE,
        ddl_golden.T06_A5_CHAR_RULE, ddl_golden.T06_A5_VARCHAR_RULE,
        ddl_golden.T06_A7_CS_RULE, ddl_golden.T06_A7_CC_RULE,
        ddl_golden.T06_A7_CM_RULE, ddl_golden.T06_A7_TC_RULE,
        ddl_golden.T06_A8_TABLE_RULE, ddl_golden.T06_A8_COLUMN_RULE,
        ddl_golden.T06_A8_LENGTH_RULE, ddl_golden.T06_A9_RULE,
        ddl_golden.T06_A10_PK_RULE, ddl_golden.T06_A10_INIT_RULE,
        ddl_golden.T06_A11_BIGINT_RULE, ddl_golden.T06_A11_UNSIGNED_RULE,
        ddl_golden.T06_A12_RULE,
        *[pair[0] for pair in ddl_golden.T06_A13_RULES.values()],
        *[pair[0] for pair in ddl_golden.T06_A14_RULES.values()],
        ddl_golden.T06_A15_RULE,
        "ddl.table.exists.create.forbid", "ddl.table.exists.alter.require",
        "ddl.alter.drop_column.exists.require", "ddl.create_index.columns.exists.require")]})
    binary.write_text("#!/bin/sh\nprintf '%s' '" + catalog + "'\n")
    artifact["cli"]["sha256"] = ddl_golden.sha256_file(binary)
    policies = ddl_golden.make_policies(str(binary), directory, manifest)
    artifact.update(task_id="T06", policies=list(policies.values()),
                    policy_profile=policies[manifest["policy_profile"]])
    artifact["cases"] = []

    def query_records(queries):
        return [{"assert": q["assert"], "sql": q["sql"], "rc": 0,
                 "output": q["expect"], "stderr": ""} for q in queries]

    def step_records(steps, spec=None):
        records = [{"name": s["name"], "sql": s["sql"], "rc": s.get("expect_rc", 0),
                    "stdout": " ".join(s.get("stdout_contains") or []),
                    "stderr": " ".join(s.get("stderr_contains") or []),
                    "verify": query_records(s.get("verify", []))} for s in steps]
        if spec is not None:
            # T06-A10 record-only observation steps carry no equality oracle;
            # seed shaped samples so the dedicated validator sees the real
            # contract (bound target, member shape, legal null|value form).
            for step in records:
                # Samples mirror the real batch-client shape exactly: the
                # step's fixed header line, then exactly one data record.
                if step["name"] == ddl_golden.T06_A10_EXTRA_RAW_NAME:
                    cols = ("id", "tenant_id") if spec["id"].endswith("-composite") else ("id",)
                    auto = "6175746F5F696E6372656D656E74" if "-no-auto" not in spec["id"] and "-composite" not in spec["id"] else ""
                    step["stdout"] = ddl_golden.T06_A10_EXTRA_RAW_HEADER + "\n" + "|".join(
                        f"{c}:{auto}:utf8mb4:utf8mb4_0900_ai_ci" for c in cols)
                elif step["name"] == ddl_golden.T06_A10_ALLOCATOR_OBS_NAME:
                    step["stdout"] = "observation\nallocator|golden|t|value:42"
                elif step["name"] == ddl_golden.T06_A10_SHOW_CREATE_OBS_NAME:
                    step["stdout"] = ("Table\tCreate Table\nt\tCREATE TABLE `t` "
                                      "(`id` bigint(20)) ENGINE=InnoDB")
                elif step["name"] == ddl_golden.T06_A11_TYPE_OBS_NAME:
                    # T06-A11 record-only observation: fixed header, then one
                    # nine-field record bound to golden.t's id column. The
                    # COLUMN_TYPE sample picks one legal complete form per
                    # role; real anchors may render the other whitelisted
                    # form. EXTRA hex stays byte-empty for every role.
                    anchor_key = spec["id"].split("-")[2]
                    role = spec["id"][len(f"t06-a11-{anchor_key}-"):]
                    column_type = {
                        "bigint-pass": "bigint(20)",
                        "bigint-reject": "int(11)",
                        "unsigned-pass": "bigint(20) unsigned",
                        "unsigned-reject": "bigint(20)",
                    }[role]
                    data_type = "int" if role == "bigint-reject" else "bigint"
                    step["stdout"] = (ddl_golden.T06_A11_TYPE_OBS_HEADER + "\n" +
                                      f"type|golden|t|id|{data_type}|1|NO|"
                                      f"{column_type.encode().hex()}|")
        return records

    for key, anchor in manifest["anchors"].items():
        banner = anchor["version_contains"]
        if anchor["product"] == "tidb":
            banner = "5.7.25-TiDB-v8.5.0"
        database = fixture_database(anchor, key, baseline, version=banner)
        artifact["cases"].append({
            "case_id": f"T06.db.{key}.ddl", "kind": "db_ddl", "anchor": key,
            "input_sql": [s["sql"] for s in manifest["ddl_steps"]],
            "expected": {"steps": [{"name": s["name"], "rc": s["expect_rc"], "verify": s["verify"]} for s in manifest["ddl_steps"]]},
            "actual": {"database": database, "steps": step_records(manifest["ddl_steps"])},
            "assertions": [{"name": "synthetic", "ok": True, "detail": "fixture"}],
            "status": "pass"})
        artifact["cases"].append({
            "case_id": f"T06.db.{key}.syntax_negative", "kind": "db_syntax_negative", "anchor": key,
            "input_sql": manifest["syntax_negative"]["sql"],
            "expected": manifest["syntax_negative"]["expect"],
            "actual": {"rc": 1, "stdout": "", "stderr": "ERROR 1064 (42000): syntax error near ''", "error_class": "1064"},
            "assertions": [{"name": "synthetic", "ok": True, "detail": "fixture"}],
            "status": "pass"})

    def parsed_for(spec):
        expected = spec["expect"]
        statements = []
        for i, sql in enumerate(expected["statement_sql"]):
            statements.append({
                "index": i, "kind": "ddl", "raw_sql": sql,
                "normalized_sql": sql[:-1] if sql.endswith(";") else sql,
                "coverage": {"status": expected["statement_coverage"][i]},
                "findings": [], "evidence_gaps": []})
        finding_metadata = collections.defaultdict(collections.deque)
        for e in expected.get("finding_metadata", []):
            finding_metadata[(e["index"], e["rule_id"])].append(e["metadata"])
        finding_locations = {e["index"]: e for e in expected.get("finding_locations", [])}
        entries_full = expected.get("finding_entries_full")
        if entries_full is not None:
            # Multi-finding contract: each entry carries its own message,
            # metadata map, and location, so same-rule findings with
            # different roles stay distinct (finding_metadata keyed by
            # (index, rule_id) would collapse them).
            for entry in entries_full:
                finding = {
                    "rule_id": entry["rule_id"], "level": entry["level"],
                    "message": entry["message"],
                    "statement_kind": entry.get("statement_kind", "ddl"),
                    "location": {"line": entry["line"], "column": entry["column"]},
                    "metadata": copy.deepcopy(entry["metadata"])}
                statements[entry["index"]]["findings"].append(finding)
        else:
            for entry in expected.get("finding_entries", []):
                location = finding_locations.get(entry["index"])
                key = (entry["index"], entry["rule_id"])
                metadata = finding_metadata[key].popleft() if finding_metadata[key] else {}
                finding = {
                    "rule_id": entry["rule_id"], "level": entry["level"],
                    "message": expected.get("finding_message", "primary key is required"),
                    "statement_kind": "ddl",
                    "metadata": copy.deepcopy(metadata)}
                if location is not None:
                    finding["location"] = {"line": location["line"], "column": location["column"]}
                statements[entry["index"]]["findings"].append(finding)
        for entry in expected.get("evidence_gap_entries", []):
            gap = {"rule_id": entry["rule_id"], "reason_code": entry["reason_code"]}
            if "required_facts" in entry:
                gap["required_facts"] = list(entry["required_facts"])
            statements[entry["index"]]["evidence_gaps"].append(gap)
        blockers = sum(len(s["findings"]) for s in statements)
        parsed = {"verdict": expected["verdict"], "coverage": {"status": expected["coverage"]},
                  "statements": statements,
                  "summary": {"statements": len(statements), "blockers": blockers,
                              "warnings": 0, "notices": 0},
                  "global_findings": [], "diagnostics": [], "unsupported": [],
                  "fail_on_triggered": expected["fail_on_triggered"]}
        if "rule_summary_loaded" in expected:
            parsed["rule_summary"] = {"loaded": expected["rule_summary_loaded"],
                                      "applicable": expected.get(
                                          "rule_summary_applicable",
                                          expected["rule_summary_loaded"]),
                                      "skipped": []}
        return parsed

    def connect_argv(connect):
        argv = ["--host", connect["host"], "--port", str(connect["port"]),
                "--user", connect["user"]]
        if connect.get("password_env"):
            argv += ["--password-env", connect["password_env"]]
        if connect.get("password_file"):
            argv += ["--password-file", connect["password_file"]]
        if connect.get("schema"):
            argv += ["--schema", connect["schema"]]
        return argv

    for kind, specs in (("cli", manifest["cli_cases"]), ("meta", manifest["metadata_cases"])):
        for spec in specs:
            expected = spec["expect"]
            parsed = parsed_for(spec)
            profile = spec.get("policy") or manifest["policy_profile"]
            command = [str(binary), "audit", "--dialect", spec["dialect"], "--sql", spec["sql"],
                       "--config", policies[profile]["path"], "--format", "json"]
            case = {"case_id": f"T06.{kind}.{spec['id']}",
                    "kind": "cli_metadata" if kind == "meta" else "cli_audit",
                    "cli_case": spec["id"], "dialect": spec["dialect"], "input_sql": spec["sql"],
                    "policy_profile": profile, "policy_path": policies[profile]["path"],
                    "expected": copy.deepcopy(expected),
                    "actual": {"exit": expected["exit"], "stdout": json.dumps(parsed),
                               "stderr": "", "parsed": parsed},
                    "assertions": [{"name": "synthetic", "ok": True, "detail": "offline validator fixture"}],
                    "status": "pass"}
            if kind == "meta":
                anchor = manifest["anchors"][spec["anchor"]]
                banner = anchor["version_contains"]
                if anchor["product"] == "tidb":
                    banner = "5.7.25-TiDB-v8.5.0"
                case["anchor"] = spec["anchor"]
                case["connect"] = {k: v for k, v in spec["connect"].items() if k != "password"}
                command += connect_argv(spec["connect"])
                case["actual"]["database"] = fixture_database(anchor, spec["anchor"], baseline, version=banner)
                canonical = ddl_golden.canonical_observed_version(anchor["product"], banner)
                major, minor, patch = (int(part) for part in canonical["version"].split("."))
                parsed["version"] = {"product": canonical["product"], "version": canonical["version"],
                                     "major": major, "minor": minor, "patch": patch,
                                     "source": "observed", "validated_range": True}
                case["actual"]["stdout"] = json.dumps(parsed)
                case["actual"]["parsed"] = parsed
                case["actual"]["version_evidence"] = ddl_golden.version_evidence_record(
                    spec, parsed, observed_banner=banner, observed_product=anchor["product"])
                declared_facts = expected.get("instance_facts")
                if declared_facts is not None:
                    case["actual"]["instance_facts"] = dict(declared_facts)
                for field in ("setup", "execute", "teardown"):
                    case["actual"][field] = step_records(spec.get(field) or [], spec)
                for field in ("post_verify", "structure"):
                    case["actual"][field] = query_records(spec.get(field) or [])
            else:
                case["actual"]["version_evidence"] = ddl_golden.version_evidence_record(spec, parsed)
            command += spec.get("args") or []
            case["command"] = command
            artifact["cases"].append(case)
    artifact["required_case_ids"] = list(manifest["required_case_ids"])
    artifact["executed_count"] = len(artifact["cases"])
    results = []

    def run(name, modified, needle="", changed_manifest=None):
        failures = ddl_golden.validate_artifact(modified, changed_manifest or manifest, baseline=baseline)
        ok = any(needle in f for f in failures) if needle else not failures
        print(("PASS " if ok else "FAIL ") + name)
        if not ok:
            print(f"  expected={needle!r} actual={failures}")
        results.append(ok)

    def t06(suffix="mysql84-no-pk"):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"] if item.get("cli_case") == "t06-" + suffix)
        return candidate, case

    def update_stdout(case):
        case["actual"]["stdout"] = json.dumps(case["actual"]["parsed"])

    run("t06 valid synthetic control", artifact)

    # Denominator: a required case or anchor removed on both sides still fails —
    # the frozen contract and the locked baseline hold the 32-case set.
    a, c = t06()
    case_id = c["case_id"]
    a["cases"] = [item for item in a["cases"] if item["case_id"] != case_id]
    a["executed_count"] -= 1
    m = copy.deepcopy(manifest)
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["id"] != c["cli_case"]]
    m["required_case_ids"].remove(case_id)
    a["required_case_ids"].remove(case_id)
    run("t06 metadata case deleted on both sides rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    del m["anchors"]["tidb85"]
    m["metadata_cases"] = [s for s in m["metadata_cases"] if s["anchor"] != "tidb85"]
    m["required_case_ids"] = [i for i in m["required_case_ids"] if "tidb85" not in i]
    a["cases"] = [x for x in a["cases"] if x.get("anchor") != "tidb85"]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"] = list(m["required_case_ids"])
    run("t06 anchor deleted on both sides rejected", a, "T06-A1", m)

    # Frozen input SQL: rewriting inline/table-level PK on the manifest while
    # keeping the artifact consistent still fails the frozen contract.
    a, c = t06("mysql84-inline-pk")
    m = copy.deepcopy(manifest)
    spec = next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])
    spec["sql"] = ddl_golden.T06_NO_PK_SQL
    spec["expect"]["statement_sql"] = [ddl_golden.T06_NO_PK_SQL]
    c["input_sql"] = ddl_golden.T06_NO_PK_SQL
    run("t06 inline PK rewritten as no-PK on both sides rejected", a, "T06-A1", m)
    a, c = t06("tidb-table-pk")
    m = copy.deepcopy(manifest)
    spec = next(s for s in m["cli_cases"] if s["id"] == c["cli_case"])
    spec["sql"] = "CREATE TABLE t (id INT UNIQUE);"
    spec["expect"]["statement_sql"] = ["CREATE TABLE t (id INT UNIQUE);"]
    run("t06 table-level PK rewritten as UNIQUE on manifest rejected", a, "T06-A1", m)

    # Result-side forgery: verdict flips, wrong rule/level/metadata/table,
    # misattributed statement_index, normalized/raw mismatch, wrong message.
    a, c = t06()
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["statements"][0]["findings"] = []
    parsed["summary"]["blockers"] = 0
    update_stdout(c)
    run("t06 no-PK recorded as pass rejected", a, "verdict")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = "ddl.table.engine.allowlist"
    update_stdout(c)
    run("t06 wrong finding rule_id rejected", a, "finding entries")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["findings"][0]["level"] = "warning"
    update_stdout(c)
    run("t06 blocker downgraded to warning rejected", a, "finding entries")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["table"] = "u"
    update_stdout(c)
    run("t06 finding metadata table swapped rejected", a, "finding metadata")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_index"] = 1
    update_stdout(c)
    run("t06 finding attributed to another statement rejected", a, "finding entries")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["findings"][0]["message"] = "syntax not supported"
    update_stdout(c)
    run("t06 finding message rewritten rejected", a, "T06-A1")
    a, c = t06()
    c["actual"]["parsed"]["statements"][0]["normalized_sql"] = "CREATE TABLE t (id INT) ENGINE=InnoDB"
    update_stdout(c)
    run("t06 normalized SQL drifted rejected", a, "T06-A1")
    a, c = t06()
    parsed = copy.deepcopy(c["actual"]["parsed"])
    parsed["statements"][0]["findings"][0]["metadata"]["table"] = "u"
    c["actual"]["parsed"] = parsed
    run("t06 parsed disagreeing with raw stdout rejected", a, "parsed")

    # Policy-side forgery: profile swap on both sides, profile content drift,
    # required=true/false swap between the two frozen profiles.
    a, c = t06("mysql-no-pk")
    m = copy.deepcopy(manifest)
    next(s for s in m["cli_cases"] if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("t06 isolated profile swapped for all-off rejected", a, "T06-A1", m)
    a, c = t06()
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_ISOLATED_PROFILE]["enable"][ddl_golden.T06_PK_RULE]["params"]["required"] = False
    run("t06 isolated profile weakened to required=false rejected", a, "T06-A1", m)
    a, c = t06("tidb-required-false")
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_REQUIRED_FALSE_PROFILE]["enable"][ddl_golden.T06_PK_RULE]["params"]["required"] = True
    run("t06 required-false profile strengthened to true rejected", a, "T06-A1", m)
    a, c = t06()
    command = c["command"]
    idx = command.index("--config")
    command[idx + 1] = str(directory / "golden-policy-all-off.yaml")
    run("t06 tampered policy path in command rejected", a, "command")

    # post_verify forgery: claiming the product created t, or deleting the
    # absence re-check, must fail.
    a, c = t06()
    c["actual"]["post_verify"][0]["output"] = "1"
    run("t06 product-side create claimed rejected", a, "post_verify")
    a, c = t06()
    c["actual"]["post_verify"] = []
    run("t06 absence re-check deleted rejected", a, "post_verify count")

    # Native execution and structure forgery: driver failure reported as
    # legal, wrong counts, wrong member, deleted query on both sides.
    a, c = t06()
    c["actual"]["execute"][0]["rc"] = 1
    c["actual"]["execute"][0]["stderr"] = "ERROR 1064 syntax"
    run("t06 native CREATE failure reported as legal rejected", a, "execute")
    a, c = t06("mysql84-inline-pk")
    c["actual"]["structure"][3]["output"] = "0"
    run("t06 primary key constraint count erased rejected", a, "structure")
    a, c = t06("mysql84-inline-pk")
    c["actual"]["structure"][5]["output"] = "other:1"
    run("t06 primary key member renamed rejected", a, "structure")
    a, c = t06("mysql80-table-pk")
    m = copy.deepcopy(manifest)
    spec = next(s for s in m["metadata_cases"] if s["id"] == c["cli_case"])
    spec["structure"] = [q for q in spec["structure"] if q["assert"] != "primary key member"]
    c["actual"]["structure"] = [q for q in c["actual"]["structure"] if q["assert"] != "primary key member"]
    run("t06 member query deleted on both sides rejected", a, "T06-A1", m)
    a, c = t06()
    c["actual"]["structure"][2]["output"] = "id:int:1:NO"
    run("t06 no-PK column recorded as NOT NULL rejected", a, "structure")

    # Cleanup/ordering forgery: teardown dropped, driver step skipped, and a
    # connectivity stderr must not pass as a semantic result.
    a, c = t06()
    c["actual"]["teardown"] = []
    run("t06 teardown deleted rejected", a, "teardown count")
    a, c = t06()
    c["actual"]["execute"] = []
    run("t06 driver create step skipped rejected", a, "execute step count")
    a, c = t06()
    c["actual"]["stderr"] = "ERROR 2003 (HY000): Can't connect to MySQL server"
    run("t06 connectivity stderr recorded as result rejected", a, "T06-A1")
    a = copy.deepcopy(artifact)
    a["cleanup"]["compose_down_rc"] = 1
    run("t06 failed cleanup accepted rejected", a, "cleanup")

    # The runner itself must emit records the validator accepts — including
    # live instance-fact reads for the MySQL 8.0/8.4 GIPK variables.
    spec = next(s for s in manifest["metadata_cases"] if s["id"] == "t06-mysql84-no-pk")
    answers = {}
    for group in (spec["structure"], spec["post_verify"]):
        for q in group:
            if q["sql"] != ddl_golden.T06_TABLE_COUNT:
                answers[q["sql"]] = q["expect"]
    answers.update({f"show variables like '{name}'": f"{name}\t{value}"
                    for name, value in ddl_golden.T06_GIPK_FACTS.items()})
    reject_stdout = None
    for item in artifact["cases"]:
        if item.get("cli_case") == "t06-mysql84-no-pk":
            reject_stdout = item["actual"]["stdout"]
    calls = []
    created = False

    def database_call(anchor, sql, database=None, silent=True, via_stdin=False):
        nonlocal created
        calls.append(sql)
        if sql == "SELECT VERSION()":
            return 0, "8.4.10", ""
        if sql.startswith("DROP TABLE"):
            created = False
        elif sql.startswith("CREATE TABLE"):
            created = True
        if sql == ddl_golden.T06_TABLE_COUNT:
            return 0, "1" if created else "0", ""
        return 0, answers.get(sql, ""), ""

    with mock.patch.object(ddl_golden, "db_exec", side_effect=database_call), \
            mock.patch.object(ddl_golden, "image_digest", return_value="mysql@sha256:stub"), \
            mock.patch.object(ddl_golden, "run_cmd", return_value=(1, reject_stdout, "")):
        recorded = ddl_golden.execute_metadata_case(manifest, "mysql84", str(binary), policies, spec)
    # Mirror cmd_run's merge of run-level image identity facts (issue #81 R2).
    recorded["actual"]["database"].update(fixture_database(manifest["anchors"]["mysql84"], "mysql84", baseline))
    observed = [sql for sql in calls if sql.startswith("show variables like 'sql_")]
    fact_check = len(observed) == 2 and recorded["status"] == "pass"
    print(("PASS " if fact_check else "FAIL ") + "t06 runner reads GIPK facts on the no-PK reject path")
    results.append(fact_check)
    a = copy.deepcopy(artifact)
    a["cases"][a["cases"].index(next(x for x in a["cases"] if x["case_id"] == recorded["case_id"]))] = recorded
    run("t06 runner-produced no-PK case validates", a)

    # Identity binding (T06-A1-R1): a required case_id only counts when the
    # record's self-declared kind/local id/dialect/anchor/policy profile
    # equal the frozen role — the required set staying full is not proof the
    # right anchor or branch ran.
    def by_id(a, cid):
        return next(item for item in a["cases"] if item["case_id"] == cid)

    def slot(a, cid, donor):
        forged = copy.deepcopy(donor)
        forged["case_id"] = cid
        a["cases"][a["cases"].index(by_id(a, cid))] = forged

    # Same-variant cross-anchor donor reuse: single slot and all twelve.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-mysql57-no-pk", by_id(a, "T06.meta.t06-mysql84-no-pk"))
    run("t06 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-tidb85-no-pk", by_id(a, "T06.meta.t06-mysql84-no-pk"))
    run("t06 mysql84 record re-keyed as tidb85 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    donors = {v: copy.deepcopy(by_id(a, f"T06.meta.t06-mysql84-{v}"))
              for v in ("no-pk", "inline-pk", "table-pk")}
    for item in list(a["cases"]):
        if item["kind"] == "cli_metadata" and not item["cli_case"].startswith(("t06-a2-", "t06-a3-", "t06-a4-", "t06-a5-", "t06-a7-", "t06-a8-", "t06-a9-", "t06-a10-", "t06-a11-", "t06-a12-", "t06-a13-", "t06-a14-")):
            slot(a, item["case_id"], donors[item["cli_case"].split("-", 2)[2]])
    run("t06 all metadata slots refilled variant-wise rejected", a, "identity")

    # Metadata slots demoted to offline cli_audit records (kind itself is a
    # self-declared field and cannot re-pick the proof role).
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-mysql57-no-pk", by_id(a, "T06.cli.t06-mysql-no-pk"))
    run("t06 metadata slot filled by offline record rejected", a, "identity")
    a = copy.deepcopy(artifact)
    for item in list(a["cases"]):
        if item["kind"] == "cli_metadata" and not item["cli_case"].startswith(("t06-a2-", "t06-a3-", "t06-a4-", "t06-a5-", "t06-a7-", "t06-a8-", "t06-a9-", "t06-a10-", "t06-a11-", "t06-a12-", "t06-a13-", "t06-a14-")):
            variant = item["cli_case"].split("-", 2)[2]
            dialect = "tidb" if item["anchor"] == "tidb85" else "mysql"
            slot(a, item["case_id"], by_id(a, f"T06.cli.t06-{dialect}-{variant}"))
    run("t06 all metadata slots demoted to offline records rejected", a, "identity")

    # Same SQL, different policy role: required:false cannot stand in for
    # the all-rules-disabled slot and vice versa.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-mysql-rule-off", by_id(a, "T06.cli.t06-mysql-required-false"))
    run("t06 required-false record in rule-off slot rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-mysql-required-false", by_id(a, "T06.cli.t06-mysql-rule-off"))
    run("t06 rule-off record in required-false slot rejected", a, "identity")

    # Duplicate executed records and duplicated/extra manifest declarations.
    a = copy.deepcopy(artifact)
    a["cases"].append(copy.deepcopy(by_id(a, "T06.cli.t06-mysql-no-pk")))
    a["executed_count"] = len(a["cases"])
    run("t06 duplicate executed case rejected", a, "duplicate")
    m = copy.deepcopy(manifest)
    m["metadata_cases"].append(copy.deepcopy(m["metadata_cases"][0]))
    run("t06 manifest duplicate declared case id rejected", artifact, "T06-A1", m)
    m = copy.deepcopy(manifest)
    forged = copy.deepcopy(m["cli_cases"][-1])
    forged["id"] = "t06-mysql-extra"
    m["cli_cases"].append(forged)
    run("t06 manifest extra declared case rejected", artifact, "T06-A1", m)

    # --- T06-A2 additions: nullability/default roles on the 56-case set ---

    def t06a2(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a2-" + suffix)
        return candidate, case

    # A table-level/composite proof cannot be masked by an inline-PK record:
    # the case_id binds the frozen input SQL, not just the variant family.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a2-mysql84-table-single",
         by_id(a, "T06.meta.t06-mysql84-inline-pk"))
    run("t06a2 table-level slot refilled by inline record rejected", a, "identity")

    # Member nullability and key order are bound to the frozen structure oracle.
    a, c = t06a2("mysql84-table-composite")
    for record in c["actual"]["structure"]:
        if record["assert"] == "composite column order and nullability":
            record["output"] = "a:int:1:YES,spare:int:2:YES,b:int:3:YES"
    run("t06a2 composite members recorded still-nullable rejected", a, "structure")
    a, c = t06a2("mysql84-table-composite")
    for record in c["actual"]["structure"]:
        if record["assert"] == "composite column order and nullability":
            record["output"] = "a:int:1:NO,spare:int:2:NO,b:int:3:NO"
    run("t06a2 spare recorded not-null rejected", a, "structure")
    a, c = t06a2("mysql84-table-composite")
    for record in c["actual"]["structure"]:
        if record["assert"] == "primary key members in key order":
            record["output"] = "a:1,b:2"
    run("t06a2 primary key member order reversed rejected", a, "structure")

    # An explicit-NULL conflict recorded as pass fails the frozen product side.
    a, c = t06a2("mysql84-explicit-null-table")
    c["actual"]["exit"] = 0
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["summary"]["blockers"] = 0
    c["actual"]["parsed"]["fail_on_triggered"] = False
    update_stdout(c)
    run("t06a2 explicit-null conflict recorded as pass rejected", a, "verdict")

    # A driver success or a permission error can never masquerade as the
    # ERROR 1171 native negative.
    a, c = t06a2("mysql84-explicit-null-inline")
    c["actual"]["execute"][0]["rc"] = 0
    c["actual"]["execute"][0]["stderr"] = ""
    run("t06a2 driver success recorded for explicit-null negative rejected", a, "rc")
    a, c = t06a2("mysql84-explicit-null-inline")
    c["actual"]["execute"][0]["stderr"] = "ERROR 1045 (28000): Access denied for user"
    run("t06a2 permission error masquerading as 1171 rejected", a, "marker")

    # DEFAULT presence keeps its exact contract in both directions.
    a, c = t06a2("mysql-default-null")
    c["actual"]["parsed"]["statements"][0]["findings"].append(
        {"rule_id": ddl_golden.T06_DEFAULT_RULE, "level": "blocker",
         "message": 'column "c" should define a default value',
         "statement_kind": "ddl", "metadata": {"table": "t", "column": "c"},
         "location": {"line": 1, "column": 1}})
    c["actual"]["parsed"]["summary"]["blockers"] = 1
    update_stdout(c)
    run("t06a2 DEFAULT NULL recorded as missing default rejected", a, "pass case carries findings")
    a, c = t06a2("mysql-no-default")
    c["actual"]["exit"] = 0
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["summary"]["blockers"] = 0
    c["actual"]["parsed"]["fail_on_triggered"] = False
    update_stdout(c)
    run("t06a2 absent DEFAULT recorded as pass rejected", a, "verdict")

    # Deleting a new case on both sides still fails the frozen contract.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a2-tidb85-table-composite"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a2-tidb85-table-composite"]
    m["required_case_ids"].remove(victim)
    run("t06a2 case deleted on both sides rejected", a, "T06-A1", m)

    # The same rebind/demote/profile-swap defenses cover the new roles.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a2-mysql57-table-single",
         by_id(a, "T06.meta.t06-a2-mysql84-table-single"))
    run("t06a2 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a2-mysql57-table-single",
         by_id(a, "T06.cli.t06-a2-mysql-table-single"))
    run("t06a2 metadata slot demoted to offline record rejected", a, "identity")
    a, c = t06a2("mysql84-table-single")
    c["policy_profile"] = ddl_golden.T06_A2_DEFAULT_PROFILE
    run("t06a2 isolated policy profile swapped rejected", a, "identity")

    # --- T06-A3 additions: typed DEFAULT NULL roles on the 72-case set ---

    def t06a3(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a3-" + suffix)
        return candidate, case

    # The CLI spelling matrix is identity-bound: a DEFAULT NULL record can
    # never stand in for the missing-default slot, and vice versa.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a3-mysql-no-default", by_id(a, "T06.cli.t06-a3-mysql-sql-null"))
    run("t06a3 sql-null record in no-default slot rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a3-tidb-sql-null", by_id(a, "T06.cli.t06-a3-tidb-text-null"))
    run("t06a3 text-null record in sql-null slot rejected", a, "identity")

    # The representation oracle distinguishes the SQL NULL datum from the
    # string literals byte-for-byte: flipping a flag or the HEX output must
    # fail, whether the lie claims a literal was NULL or NULL was a literal.
    a, c = t06a3("mysql84-default-representation")
    for record in c["actual"]["structure"]:
        if record["assert"] == "default null flags and raw bytes":
            record["output"] = "a:1:-,b:0:4E554C4C,c:0:4E554C4C,d:0:3C6E696C3E"
    run("t06a3 SQL NULL recorded as literal rejected", a, "structure")
    a, c = t06a3("mysql84-default-representation")
    for record in c["actual"]["structure"]:
        if record["assert"] == "default null flags and raw bytes":
            record["output"] = "a:1:-,b:1:-,c:1:-,d:0:3C6E696C3E"
    run("t06a3 literal NULL recorded as SQL NULL rejected", a, "structure")
    a, c = t06a3("mysql84-default-representation")
    for record in c["actual"]["structure"]:
        if record["assert"] == "default null flags and raw bytes":
            record["output"] = "a:1:-,b:1:-,c:0:3C6E696C3E,d:0:4E554C4C"
    run("t06a3 string literal hex swapped rejected", a, "structure")
    a, c = t06a3("mysql84-default-representation")
    for record in c["actual"]["structure"]:
        if record["assert"] == "default null flags and raw bytes":
            record["output"] = "a:1:-,b:1:-,c:0:DEADBEEF,d:0:3C6E696C3E"
    run("t06a3 literal bytes corrupted rejected", a, "structure")

    # Dropping a default-probe verify or the mid-DROP check on both sides
    # still violates the frozen oracle.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a3-mysql84-default-representation":
            item["actual"]["structure"] = [
                r for r in item["actual"]["structure"]
                if r["assert"] != "default null flags and raw bytes"]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a3-mysql84-default-representation":
            spec["structure"] = [q for q in spec["structure"]
                                 if q["assert"] != "default null flags and raw bytes"]
    run("t06a3 default-probe query deleted on both sides rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a3-mysql84-null-drop-state":
            for step in item["actual"]["execute"]:
                if step["name"] == "driver drops obsolete":
                    step["verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a3-mysql84-null-drop-state":
            for step in spec["execute"]:
                if step["name"] == "driver drops obsolete":
                    step["verify"] = []
    run("t06a3 mid-drop column check deleted on both sides rejected", a, "T06-A1", m)

    # The three-statement path may not collapse to one statement or lose the
    # DROP/INDEX legs while still reporting pass.
    a, c = t06a3("mysql84-null-drop-state")
    c["actual"]["parsed"]["statements"] = c["actual"]["parsed"]["statements"][:1]
    update_stdout(c)
    run("t06a3 drop-state collapsed to single statement rejected", a, "T06-A1")
    a, c = t06a3("mysql84-null-drop-state")
    c["actual"]["parsed"]["statements"].pop(1)
    update_stdout(c)
    run("t06a3 drop statement lost but pass rejected", a, "T06-A1")

    # A revived unknown-state gap on statement 2 may not be reported while
    # the aggregate claims complete.
    a, c = t06a3("mysql84-null-drop-state")
    c["actual"]["parsed"]["statements"][2]["evidence_gaps"].append(
        {"rule_id": "ddl.create_index.columns.exists.require",
         "reason_code": "unknown_table_state",
         "required_facts": ["target_table.columns", "target_table.existence"]})
    update_stdout(c)
    run("t06a3 revived gap hidden under complete rejected", a, "gap")

    # The new roles share the rebind/demote/profile-swap defenses.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a3-mysql57-null-drop-state",
         by_id(a, "T06.meta.t06-a3-mysql84-null-drop-state"))
    run("t06a3 mysql84 drop-state re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a3-tidb85-default-representation",
         by_id(a, "T06.cli.t06-a3-tidb-sql-null"))
    run("t06a3 metadata slot demoted to offline record rejected", a, "identity")
    a, c = t06a3("mysql84-null-drop-state")
    c["policy_profile"] = ddl_golden.T06_A2_DEFAULT_PROFILE
    run("t06a3 drop-state profile swapped rejected", a, "identity")

    # Deleting a new case on both sides still fails the frozen contract.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a3-tidb85-null-drop-state"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a3-tidb85-null-drop-state"]
    m["required_case_ids"].remove(victim)
    run("t06a3 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A4 additions: provider default-identity on live snapshots ---

    def t06a4(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a4-" + suffix)
        return candidate, case

    # The pre-fix outcome may never come back: restoring A to the old
    # pass/complete with no gap is precisely the defect this slice removes.
    a, c = t06a4("mysql84-drop-d-text-null")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["coverage"]["status"] = "complete"
    for statement in parsed["statements"]:
        statement["coverage"]["status"] = "complete"
        statement["evidence_gaps"] = []
    update_stdout(c)
    run("t06a4 A restored to old pass/complete rejected", a, "evidence gap")

    # The review gap is not decorative: deleting it while keeping the honest
    # review/unverified verdict still violates the frozen entry oracle.
    a, c = t06a4("mysql84-drop-c-text-nil")
    c["actual"]["parsed"]["statements"][1]["evidence_gaps"] = []
    update_stdout(c)
    run("t06a4 B gap deleted but review kept rejected", a, "evidence gap")

    # Gap attribution and required_facts order are part of the contract.
    a, c = t06a4("mysql84-drop-d-text-null")
    c["actual"]["parsed"]["statements"][1]["evidence_gaps"][0]["required_facts"] = [
        "target_table.existence", "target_table.columns"]
    update_stdout(c)
    run("t06a4 required_facts order swapped rejected", a, "required_facts")
    a, c = t06a4("mysql84-drop-d-text-null")
    parsed = c["actual"]["parsed"]
    gap = parsed["statements"][1]["evidence_gaps"].pop()
    parsed["statements"][0]["evidence_gaps"].append(gap)
    update_stdout(c)
    run("t06a4 gap misattributed to statement 0 rejected", a, "evidence gap")

    # A/B vs C roles are identity-bound: the C control record can never stand
    # in for a conservative slot, nor the reverse.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a4-mysql84-drop-d-text-null",
         by_id(a, "T06.meta.t06-a4-mysql84-drop-d-null-control"))
    run("t06a4 null-control record in text-null slot rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a4-mysql84-drop-d-null-control",
         by_id(a, "T06.meta.t06-a4-mysql84-drop-d-text-null"))
    run("t06a4 text-null record in null-control slot rejected", a, "identity")

    # The frozen catalog oracle distinguishes stored bytes byte-for-byte:
    # recording c's literal 'NULL' as a SQL NULL datum is the provider bug
    # this slice removes — it may never appear in setup or post_verify rows.
    a, c = t06a4("mysql84-drop-d-text-null")
    for step in c["actual"]["setup"]:
        for record in step.get("verify") or []:
            if record["assert"] == "default null flags and raw bytes":
                record["output"] = "a:1:-,b:1:-,c:1:-,d:0:3C6E696C3E"
    run("t06a4 literal bytes recorded as SQL NULL rejected", a, "setup")
    a, c = t06a4("mysql84-drop-d-null-control")
    for record in c["actual"]["post_verify"]:
        if record["assert"] == "audit did not change defaults":
            record["output"] = "a:1:-,b:1:-,c:0:4E554C4C,d:0:3C6E696C3E"
    run("t06a4 SQL NULL recorded as literal bytes rejected", a, "post_verify")

    # The physical CREATE must live in setup — dropping that step or moving it
    # into the audited input degrades the case to the already-accepted
    # AST-derived path and proves nothing about the provider.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a4-mysql84-drop-d-text-null":
            item["actual"]["setup"] = item["actual"]["setup"][:1]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a4-mysql84-drop-d-text-null":
            spec["setup"] = spec["setup"][:1]
    run("t06a4 setup CREATE step missing on both sides rejected", a, "T06-A1", m)
    a, c = t06a4("mysql84-drop-d-text-null")
    c["input_sql"] = ddl_golden.T06_A4_SETUP_AB_SQL + " " + c["input_sql"]
    c["actual"]["parsed"]["statements"].insert(0, {
        "index": 0, "kind": "ddl", "raw_sql": ddl_golden.T06_A4_SETUP_AB_SQL,
        "normalized_sql": ddl_golden.T06_A4_SETUP_AB_SQL[:-1],
        "coverage": {"status": "complete"}, "findings": [], "evidence_gaps": []})
    update_stdout(c)
    run("t06a4 setup CREATE moved into audited input rejected", a, "statement")

    # The post-audit unchanged queries prove the product never executed the
    # audited DROP/INDEX: removing them on both sides leaves that unproven.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a4-mysql84-drop-d-text-null":
            item["actual"]["post_verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a4-mysql84-drop-d-text-null":
            spec["post_verify"] = []
    run("t06a4 post-audit unchanged queries deleted rejected", a, "T06-A1", m)

    # The mid-state check between the driver DROP and the driver CREATE INDEX
    # pins the remaining column set before the index lands.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a4-mysql84-drop-c-text-nil":
            for step in item["actual"]["execute"]:
                if step["name"] == "driver drops c":
                    step["verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a4-mysql84-drop-c-text-nil":
            for step in spec["execute"]:
                if step["name"] == "driver drops c":
                    step["verify"] = []
    run("t06a4 mid-drop structure check deleted on both sides rejected", a, "T06-A1", m)

    # The new roles share the rebind/demote/profile-swap/both-sides-delete
    # defenses.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a4-mysql57-drop-d-text-null",
         by_id(a, "T06.meta.t06-a4-mysql84-drop-d-text-null"))
    run("t06a4 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a4-tidb85-drop-c-text-nil",
         by_id(a, "T06.cli.t06-mysql-no-pk"))
    run("t06a4 metadata slot demoted to offline record rejected", a, "identity")
    a, c = t06a4("mysql84-drop-d-text-null")
    c["policy_profile"] = ddl_golden.T06_A3_DROP_PROFILE
    run("t06a4 provider profile swapped rejected", a, "identity")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a4-tidb85-drop-d-null-control"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a4-tidb85-drop-d-null-control"]
    m["required_case_ids"].remove(victim)
    run("t06a4 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A5 additions: declared CHAR/VARCHAR length roles on the 124-case set ---

    def t06a5(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a5-" + suffix)
        return candidate, case

    # Threshold boundary: an at-limit declaration may never be reported as
    # over-limit, and an over-limit declaration may never be reported safe.
    a, c = t06a5("mysql-varchar-at")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "reject"
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    parsed["statements"][0]["findings"].append({
        "rule_id": ddl_golden.T06_A5_VARCHAR_RULE, "level": "blocker",
        "message": ddl_golden.T06_A5_VARCHAR_MESSAGE, "statement_kind": "ddl",
        "location": {"line": 1, "column": 1},
        "metadata": {"table": "t", "column": "c", "limit": 8, "actual": 8}})
    parsed["summary"]["blockers"] = 1
    update_stdout(c)
    run("t06a5 at-limit recorded as over-limit rejected", a, "T06-A1")
    a, c = t06a5("mysql-varchar-above")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    parsed["statements"][0]["findings"] = []
    parsed["summary"]["blockers"] = 0
    update_stdout(c)
    run("t06a5 over-limit recorded as safe rejected", a, "T06-A1")

    # Finding identity is exact: limit/actual are not interchangeable, the
    # char/varchar rules do not trade places, and the column/statement
    # attribution may not drift.
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"] = {
        "table": "t", "column": "c", "limit": 9, "actual": 8}
    update_stdout(c)
    run("t06a5 limit/actual swapped rejected", a, "finding identity mismatch")
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"] = {}
    update_stdout(c)
    run("t06a5 finding metadata removed rejected", a, "finding identity mismatch")
    a, c = t06a5("mysql84-char-above")
    finding = c["actual"]["parsed"]["statements"][0]["findings"][0]
    finding["rule_id"] = ddl_golden.T06_A5_VARCHAR_RULE
    finding["message"] = ddl_golden.T06_A5_VARCHAR_MESSAGE
    update_stdout(c)
    run("t06a5 char slot carrying varchar rule rejected", a, "finding identity mismatch")
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["column"] = "c2"
    update_stdout(c)
    run("t06a5 finding column misattributed rejected", a, "finding identity mismatch")
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_index"] = 1
    update_stdout(c)
    run("t06a5 finding statement misattributed rejected", a, "finding identity mismatch")

    # The off slot is a distinct role from the on slot, and char records can
    # never stand in for varchar records.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a5-mysql-varchar-off", by_id(a, "T06.cli.t06-a5-mysql-varchar-above"))
    run("t06a5 above record in off slot rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a5-mysql-varchar-above", by_id(a, "T06.cli.t06-a5-mysql-varchar-off"))
    run("t06a5 off record in above slot rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a5-tidb-varchar-above", by_id(a, "T06.cli.t06-a5-tidb-char-above"))
    run("t06a5 char record in varchar slot rejected", a, "identity")

    # The isolated profiles' rule identity, limit, and level are frozen.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_A5_VARCHAR_PROFILE]["enable"][
        ddl_golden.T06_A5_VARCHAR_RULE]["params"]["limit"] = 9
    run("t06a5 isolated profile limit weakened rejected", artifact, "T06-A1", m)
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_A5_CHAR_PROFILE]["enable"][
        ddl_golden.T06_A5_CHAR_RULE]["level"] = "warning"
    run("t06a5 isolated profile level weakened rejected", artifact, "T06-A1", m)
    m = copy.deepcopy(manifest)
    profile = m["policy"]["profiles"][ddl_golden.T06_A5_CHAR_PROFILE]
    profile["enable"] = {ddl_golden.T06_A5_VARCHAR_RULE:
                         profile["enable"].pop(ddl_golden.T06_A5_CHAR_RULE)}
    run("t06a5 char profile bound to varchar rule rejected", artifact, "T06-A1", m)

    # The structure oracle binds characters and octets as independent fields:
    # recording the octet count as the character count, a wrong collation,
    # or a wrong DATA_TYPE is not the declared proof.
    a, c = t06a5("mysql84-varchar-at")
    for record in c["actual"]["structure"]:
        if record["assert"] == "declared chars and octets are independent fields":
            record["output"] = "32:32"
    run("t06a5 characters recorded as octets rejected", a, "structure")
    a, c = t06a5("mysql84-varchar-at")
    for record in c["actual"]["structure"]:
        if record["assert"] == "utf8mb4 charset and binary collation":
            record["output"] = "utf8mb4:utf8mb4_general_ci"
    run("t06a5 collation recorded as general_ci rejected", a, "structure")
    a, c = t06a5("mysql84-char-above")
    for record in c["actual"]["structure"]:
        if record["assert"] == "column c identity":
            record["output"] = "c:varchar:1:YES"
    run("t06a5 char recorded as varchar data type rejected", a, "structure")

    # A policy rejection never excuses skipping the native replay, and a
    # driver failure may not be reported as success.
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["execute"] = []
    run("t06a5 rejected product skipped native replay rejected", a, "execute")
    a, c = t06a5("mysql84-varchar-above")
    c["actual"]["execute"][0]["rc"] = 1
    run("t06a5 driver failure disguised as success rejected", a, "execute")

    # Removing the oracle legs on both sides still violates the frozen
    # contract: the chars/octets query, the post-audit absence check, the
    # pre-audit absence verify, and the teardown residue check all stay.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a5-mysql84-varchar-above":
            item["actual"]["structure"] = [
                r for r in item["actual"]["structure"]
                if r["assert"] != "declared chars and octets are independent fields"]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a5-mysql84-varchar-above":
            spec["structure"] = [q for q in spec["structure"]
                                 if q["assert"] != "declared chars and octets are independent fields"]
    run("t06a5 chars/octets query deleted on both sides rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a5-mysql84-varchar-above":
            item["actual"]["post_verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a5-mysql84-varchar-above":
            spec["post_verify"] = []
    run("t06a5 post-audit absence check deleted rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a5-mysql84-varchar-above":
            item["actual"]["setup"][0]["verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a5-mysql84-varchar-above":
            spec["setup"][0]["verify"] = []
    run("t06a5 pre-audit absence verify deleted rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a5-mysql84-varchar-above":
            item["actual"]["teardown"][0]["verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a5-mysql84-varchar-above":
            spec["teardown"][0]["verify"] = []
    run("t06a5 teardown residue check deleted rejected", a, "T06-A1", m)

    # The new roles share the rebind/demote/profile-swap/both-sides-delete
    # defenses.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a5-mysql57-varchar-above",
         by_id(a, "T06.meta.t06-a5-mysql84-varchar-above"))
    run("t06a5 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a5-tidb85-varchar-above",
         by_id(a, "T06.cli.t06-a5-tidb-varchar-above"))
    run("t06a5 metadata slot demoted to offline record rejected", a, "identity")
    a, c = t06a5("mysql84-char-above")
    c["policy_profile"] = ddl_golden.T06_A5_VARCHAR_PROFILE
    run("t06a5 char case under varchar profile rejected", a, "identity")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a5-tidb85-varchar-above"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a5-tidb85-varchar-above"]
    m["required_case_ids"].remove(victim)
    run("t06a5 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A7 additions: column charset/collation isolation plus the new
    # table collation allowlist on the 188-case set. Every mutation names a
    # real failure mode from the implementation contract: finding identity
    # swaps, capability-vs-policy confusion, oracle column/table swap,
    # declared-vs-inherited conflation, and the usual identity defenses.

    def t06a7(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a7-" + suffix)
        return candidate, case

    # The two column allowlists are independent roles: a charset-denied
    # record may not carry the collation rule's finding and vice versa.
    a, c = t06a7("mysql-cs-denied")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = ddl_golden.T06_A7_CC_RULE
    update_stdout(c)
    run("t06a7 charset finding reported as collation rule rejected", a, "finding identity")
    a, c = t06a7("mysql-cc-denied")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = ddl_golden.T06_A7_CS_RULE
    update_stdout(c)
    run("t06a7 collation finding reported as charset rule rejected", a, "finding identity")

    # A single-declaration reject may not be recorded as a pass.
    a, c = t06a7("mysql-match-single")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["fail_on_triggered"] = False
    parsed["summary"]["blockers"] = 0
    parsed["statements"][0]["findings"] = []
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a7 single-declaration reject recorded as pass rejected", a, "T06-A1")

    # A native success may not be recorded as a driver failure.
    a, c = t06a7("mysql84-table-allowed")
    c["actual"]["execute"][0]["rc"] = 1
    run("t06a7 native success recorded as failure rejected", a, "execute")

    # The mismatch negative binds ERROR 1253 — an unknown-collation or
    # permission error is not the mismatch oracle.
    a, c = t06a7("mysql84-column-mismatch")
    c["actual"]["execute"][0]["stderr"] = "ERROR 1273 (HY000): Unknown collation: 'latin1_bin'"
    run("t06a7 unknown-collation error substituted for mismatch rejected", a, "execute")
    a, c = t06a7("tidb85-column-mismatch")
    c["actual"]["execute"][0]["stderr"] = "ERROR 1044 (42000): Access denied for user"
    run("t06a7 permission error substituted for mismatch rejected", a, "execute")

    # TABLE_COLLATION and COLUMN_COLLATION are different fields.
    a, c = t06a7("mysql84-column-pair")
    for record in c["actual"]["structure"]:
        if record["assert"] == "resolved table collation":
            record["output"] = "utf8mb4_bin"
    run("t06a7 column collation recorded as table collation rejected", a, "structure")
    a, c = t06a7("mysql84-column-pair")
    for record in c["actual"]["structure"]:
        if record["assert"] == "resolved column charset and collation":
            record["output"] = "utf8mb4:utf8mb4_general_ci"
    run("t06a7 table collation recorded as column collation rejected", a, "structure")

    # A resolved inherited value is not the declared source field: the
    # table-inheritance case declares no column options, so refilling its
    # slot with the explicitly declared column-pair record conflates the
    # two proof roles.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a7-mysql57-table-inheritance",
         by_id(a, "T06.meta.t06-a7-mysql57-column-pair"))
    run("t06a7 inherited record replaced by explicit declaration rejected", a, "identity")

    # The table rule reads the table option, never a column collation:
    # carrying the column collation allowlist's rule_id in the table slot
    # is a different rule, and a column-shaped metadata map is a different
    # finding.
    a, c = t06a7("mysql-table-denied")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = ddl_golden.T06_A7_CC_RULE
    update_stdout(c)
    run("t06a7 table rule reported as column collation rule rejected", a, "finding identity")
    a, c = t06a7("mysql-table-denied")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"] = {
        "table": "t", "column": "c", "field": "collation",
        "value": "utf8mb4_general_ci", "allowed": ["utf8mb4_bin"]}
    update_stdout(c)
    run("t06a7 table finding carrying column metadata rejected", a, "finding identity")

    # The declared table COLLATE is audited semantics now: smuggling the
    # retired unaudited-option evidence back into a passing record, or
    # restoring incomplete coverage under the all-off control, is the old
    # boundary, not the new contract.
    a, c = t06a7("mysql-table-ok")
    c["actual"]["parsed"]["unsupported"].append({
        "feature": "create_table.option.collate", "index": 0,
        "reason": "parsed by the shared parser but not covered by audited semantics",
        "sql": c["actual"]["parsed"]["statements"][0]["raw_sql"]})
    update_stdout(c)
    run("t06a7 retired unsupported evidence reappearing rejected", a, "unsupported")
    a, c = t06a7("mysql-table-off")
    parsed = c["actual"]["parsed"]
    parsed["coverage"]["status"] = "incomplete"
    parsed["statements"][0]["coverage"]["status"] = "incomplete"
    parsed["verdict"] = "review"
    parsed["unsupported"].append({
        "feature": "create_table.option.collate", "index": 0,
        "reason": "parsed by the shared parser but not covered by audited semantics",
        "sql": parsed["statements"][0]["raw_sql"]})
    update_stdout(c)
    run("t06a7 disabled rule restoring incomplete coverage rejected", a, "coverage")

    # Schema-level boundaries are untouched: a CREATE DATABASE record may
    # not be laundered through a CREATE TABLE slot.
    a, c = t06a7("mysql-table-ok")
    original_sql = c["input_sql"]
    c["input_sql"] = "CREATE DATABASE t COLLATE=utf8mb4_bin;"
    c["command"][c["command"].index(original_sql)] = c["input_sql"]
    c["actual"]["parsed"]["statements"][0]["raw_sql"] = c["input_sql"]
    c["actual"]["parsed"]["statements"][0]["normalized_sql"] = c["input_sql"][:-1]
    c["actual"]["parsed"]["unsupported"].append({
        "feature": "create_schema.option.collate", "index": 0,
        "reason": "parsed by the shared parser but not covered by audited semantics",
        "sql": c["input_sql"]})
    update_stdout(c)
    run("t06a7 schema-boundary statement smuggled into table slot rejected", a, "sql")

    # The frozen profiles bind exact rule ids, params, and require_explicit.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_A7_TC_PROFILE]["enable"][
        ddl_golden.T06_A7_TC_RULE]["params"]["require_explicit"] = True
    run("t06a7 optional profile carrying require_explicit rejected", artifact, "T06-A1", m)
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"][ddl_golden.T06_A7_CS_PROFILE]["enable"][
        ddl_golden.T06_A7_CS_RULE]["params"]["values"] = ["latin1"]
    run("t06a7 charset profile allowlist weakened rejected", artifact, "T06-A1", m)
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a7-mysql-table-ok",
         by_id(a, "T06.cli.t06-a7-mysql-table-empty"))
    run("t06a7 same-profile pass record swapped rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a7-mysql-table-empty",
         by_id(a, "T06.cli.t06-a7-mysql-table-required"))
    run("t06a7 optional slot filled by required record rejected", a, "identity")

    # Same-variant defenses: cross-anchor donor reuse, metadata slots
    # demoted to offline records, and case deletion on both sides.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a7-mysql57-table-allowed",
         by_id(a, "T06.meta.t06-a7-mysql84-table-allowed"))
    run("t06a7 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a7-tidb85-table-allowed",
         by_id(a, "T06.cli.t06-a7-tidb-table-ok"))
    run("t06a7 metadata slot demoted to offline record rejected", a, "identity")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a7-tidb85-table-allowed"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a7-tidb85-table-allowed"]
    m["required_case_ids"].remove(victim)
    run("t06a7 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A8 additions: comment content, code-point length, and the
    # anchored raw/CHAR_LENGTH/OCTET_LENGTH/HEX oracle on the 228-case set.
    # Every mutation names a real regression mode from the contract: the
    # old quoted-column/byte-count behavior resurging, require findings
    # swapped between scopes, comment content forged, or the driver replay
    # skipped after a product reject.

    def t06a8(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a8-" + suffix)
        return candidate, case

    # An explicit empty or whitespace-only column comment must stay a
    # require blocker: recording the old pass behavior fails.
    for victim in ("mysql-column-empty", "mysql-column-blank"):
        a, c = t06a8(victim)
        parsed = c["actual"]["parsed"]
        parsed["verdict"] = "pass"
        parsed["fail_on_triggered"] = False
        parsed["summary"]["blockers"] = 0
        parsed["statements"][0]["findings"] = []
        c["actual"]["exit"] = 0
        update_stdout(c)
        run(f"t06a8 {victim} recorded as old pass rejected", a, "verdict")

    # The length rule counts code points: reporting three runes as nine
    # bytes over the limit, rejecting the at-limit 8, or letting the
    # nine-rune comment through are all the old boundary resurfacing.
    a, c = t06a8("mysql-length-multibyte")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "reject"
    parsed["fail_on_triggered"] = True
    parsed["summary"]["blockers"] = 1
    parsed["statements"][0]["findings"].append({
        "rule_id": ddl_golden.T06_A8_LENGTH_RULE, "level": "blocker",
        "message": ddl_golden.T06_A8_LENGTH_MESSAGE, "statement_kind": "ddl",
        "metadata": {"table": "t", "limit": 8, "actual": 9},
        "location": {"line": 1, "column": 1}})
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a8 three runes reported as nine bytes rejected", a, "verdict")
    a, c = t06a8("mysql-length-at")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "reject"
    parsed["fail_on_triggered"] = True
    parsed["summary"]["blockers"] = 1
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a8 at-limit length recorded as reject rejected", a, "verdict")
    a, c = t06a8("mysql-length-above")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["fail_on_triggered"] = False
    parsed["summary"]["blockers"] = 0
    parsed["statements"][0]["findings"] = []
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a8 above-limit length recorded as pass rejected", a, "verdict")
    a, c = t06a8("mysql84-table-rune-above")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["actual"] = 21
    update_stdout(c)
    run("t06a8 rune count recorded as byte count rejected", a, "finding identity")

    # Table and column require are different rules with different metadata:
    # swapping them is not a comment finding, just a wrong rule.
    a, c = t06a8("mysql-table-missing")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = ddl_golden.T06_A8_COLUMN_RULE
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"] = {
        "table": "t", "column": "c"}
    update_stdout(c)
    run("t06a8 table finding reported as column rule rejected", a, "finding")
    a, c = t06a8("mysql-column-missing")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["rule_id"] = ddl_golden.T06_A8_TABLE_RULE
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"] = {"table": "t"}
    update_stdout(c)
    run("t06a8 column finding reported as table rule rejected", a, "finding")

    # Stored comment content is exact: extra SQL quotes, a dropped inner
    # apostrophe, or trimmed padding are all corrupted content.
    for forged, label in (
            ("'it's 中文'", "comment re-quoted"),
            ("its 中文", "inner apostrophe dropped")):
        a, c = t06a8("mysql84-column-decoded")
        for record in c["actual"]["structure"]:
            if record["assert"] == "raw column comment":
                record["output"] = forged
        run(f"t06a8 {label} rejected", a, "structure")
    a, c = t06a8("mysql84-table-rune-at")
    for record in c["actual"]["structure"]:
        if record["assert"] == "raw table comment":
            record["output"] = "中文注中文注ab "
    run("t06a8 trailing space added to comment rejected", a, "structure")

    # CHAR_LENGTH and OCTET_LENGTH are different fields, and the HEX is the
    # frozen UTF-8 bytes — mojibake or a swapped pair is not the oracle.
    a, c = t06a8("mysql84-table-rune-at")
    for record in c["actual"]["structure"]:
        if record["assert"] == "table comment chars:octets:hex":
            record["output"] = "20:8:E4B8ADE69687E6B3A8E4B8ADE69687E6B3A86162"
    run("t06a8 chars and octets swapped rejected", a, "structure")
    a, c = t06a8("mysql84-column-decoded")
    for record in c["actual"]["structure"]:
        if record["assert"] == "column comment chars:octets:hex":
            record["output"] = "7:11:6974273F20E4B8ADE69687"
    run("t06a8 comment hex mangled rejected", a, "structure")

    # A product reject never skips the native replay: the driver still
    # applies the CREATE and the structure oracle still proves the stored
    # comment.
    a, c = t06a8("mysql84-column-empty")
    c["actual"]["execute"] = []
    run("t06a8 product reject skipped driver replay rejected", a, "execute")
    a, c = t06a8("mysql84-table-rune-above")
    c["actual"]["execute"] = []
    run("t06a8 length reject skipped driver replay rejected", a, "execute")

    # Removing the absence/structure/cleanup legs on both sides still
    # violates the frozen contract.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a8-mysql84-table-rune-at":
            item["actual"]["structure"] = [
                r for r in item["actual"]["structure"]
                if r["assert"] != "table comment chars:octets:hex"]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a8-mysql84-table-rune-at":
            spec["structure"] = [q for q in spec["structure"]
                                 if q["assert"] != "table comment chars:octets:hex"]
    run("t06a8 comment stats query deleted on both sides rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    for item in a["cases"]:
        if item.get("cli_case") == "t06-a8-mysql84-column-empty":
            item["actual"]["setup"][0]["verify"] = []
            item["actual"]["teardown"][0]["verify"] = []
            item["actual"]["post_verify"] = []
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a8-mysql84-column-empty":
            spec["setup"][0]["verify"] = []
            spec["teardown"][0]["verify"] = []
            spec["post_verify"] = []
    run("t06a8 absence and cleanup queries deleted rejected", a, "T06-A1", m)

    # Same-variant defenses: cross-anchor donor reuse, a metadata slot
    # demoted to an offline record, profile identity swaps, and a case
    # deleted on both sides.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a8-mysql57-table-rune-at",
         by_id(a, "T06.meta.t06-a8-mysql84-table-rune-at"))
    run("t06a8 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a8-tidb85-column-empty",
         by_id(a, "T06.cli.t06-a8-tidb-column-empty"))
    run("t06a8 metadata slot demoted to offline record rejected", a, "identity")
    a, c = t06a8("mysql-table-missing")
    c["policy_profile"] = ddl_golden.T06_A8_COLUMN_PROFILE
    run("t06a8 table case under column profile rejected", a, "identity")
    a, c = t06a8("mysql-length-above")
    m = copy.deepcopy(manifest)
    next(s for s in m["cli_cases"] if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("t06a8 length profile swapped for all-off rejected", a, "T06-A1", m)
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a8-tidb85-column-empty"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a8-tidb85-column-empty"]
    m["required_case_ids"].remove(victim)
    run("t06a8 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A9 additions: explicit audit-time-column roles under the
    # isolated blocker profile on the 256-case set. Every mutation names a
    # real regression mode from the contract: the two-finding missing-both
    # shape collapsed or cross-swapped, a role smuggled into global findings,
    # the disabled/miss verdicts forged, or the anchored default/EXTRA
    # structure oracle forged after a product reject.

    def t06a9(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a9-" + suffix)
        return candidate, case

    def a9_structure_entry(case, needle):
        return next(s for s in case["actual"]["structure"]
                    if needle in s["assert"])

    # The missing-both record must keep both complete findings: collapsing
    # to one, duplicating one role, or cross-swapping message vs kind all
    # break the frozen entry multiset.
    a, c = t06a9("mysql-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"].pop()
    c["actual"]["parsed"]["summary"]["blockers"] = 1
    update_stdout(c)
    run("t06a9 missing-both collapsed to one finding rejected", a, "missing-both")

    a, c = t06a9("mysql-missing-both")
    for f in c["actual"]["parsed"]["statements"][0]["findings"]:
        f["message"] = ("table should include a created-time audit column "
                        "with DEFAULT CURRENT_TIMESTAMP")
        f["metadata"]["kind"] = "created"
    update_stdout(c)
    run("t06a9 missing-both recorded as two created rejected", a, "missing-both")

    a, c = t06a9("mysql-missing-both")
    findings = c["actual"]["parsed"]["statements"][0]["findings"]
    findings[0]["metadata"]["kind"], findings[1]["metadata"]["kind"] = \
        findings[1]["metadata"]["kind"], findings[0]["metadata"]["kind"]
    update_stdout(c)
    run("t06a9 finding kinds cross-swapped rejected", a, "missing-both")

    a, c = t06a9("tidb-missing-both")
    parsed = c["actual"]["parsed"]
    parsed["global_findings"].append(parsed["statements"][0]["findings"].pop())
    update_stdout(c)
    run("t06a9 finding smuggled into global rejected", a, "missing-both")

    # A recorded pass must not stand in for the reject roles: missing-created
    # forged as clean, or the now-spelling case regaining a stale finding.
    a, c = t06a9("mysql-missing-created")
    parsed = c["actual"]["parsed"]
    parsed["verdict"] = "pass"
    parsed["statements"][0]["findings"] = []
    parsed["summary"]["blockers"] = 0
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a9 missing-created recorded as pass rejected", a, "missing-created")

    a, c = t06a9("tidb-now-spelling")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a9-tidb-missing-created")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a9 now-spelling recorded with stale finding rejected", a, "now-spelling")

    # The disabled control must stay clean even when the record claims a
    # blocker fired under the all-off profile.
    a, c = t06a9("mysql-disabled")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a9-mysql-missing-both")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a9 disabled control forged with finding rejected", a, "disabled")

    # Profile identity swaps: running the missing-both SQL under the all-off
    # profile (or recording that profile on the case) breaks the frozen
    # contract even when the recorded result looks self-consistent.
    a, c = t06a9("mysql-missing-both")
    m = copy.deepcopy(manifest)
    next(s for s in m["cli_cases"]
         if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("t06a9 isolated profile swapped for all-off rejected", a, "T06-A1", m)

    # Anchored structure oracle mutations: the driver table missing ON
    # UPDATE, the two roles swapped, both columns claiming the updated role,
    # and an fsp=3 default smuggled past the zero-precision whitelist.
    a, c = t06a9("mysql84-complete-pair")
    a9_structure_entry(c, "updated_at extra normalized")["output"] = ""
    run("t06a9 stored table missing ON UPDATE rejected", a, "structure")

    a, c = t06a9("mysql84-complete-pair")
    a9_structure_entry(c, "created_at extra normalized")["output"] = \
        "on update current_timestamp"
    a9_structure_entry(c, "updated_at extra normalized")["output"] = ""
    run("t06a9 created/updated roles swapped in storage rejected", a, "structure")

    a, c = t06a9("mysql80-complete-pair")
    a9_structure_entry(c, "created_at extra normalized")["output"] = \
        "on update current_timestamp"
    run("t06a9 both columns claiming updated role rejected", a, "structure")

    a, c = t06a9("mysql57-complete-pair")
    a9_structure_entry(c, "ordered column identity")["output"] = \
        "id:int:1:NO:-,created_at:datetime:2:NO:3,updated_at:datetime:3:NO:3"
    run("t06a9 fsp=3 stored columns smuggled past rejected", a, "structure")

    a, c = t06a9("mysql84-missing-created")
    a9_structure_entry(c, "updated_at extra normalized")["output"] = \
        "on update current_timestamp(3)"
    run("t06a9 non-zero-precision ON UPDATE marker rejected", a, "structure")

    # A product-reject anchored case that never replays the CREATE has no
    # structural evidence at all.
    a, c = t06a9("tidb85-missing-updated")
    c["actual"]["execute"] = []
    run("t06a9 product reject skipped driver replay rejected", a, "execute")

    # Deleting structure queries on both sides still fails: the frozen
    # contract pins the exact query list, not the count alone.
    a, c = t06a9("mysql57-complete-pair")
    m = copy.deepcopy(manifest)
    dropped = "updated_at extra normalized"
    c["actual"]["structure"] = [s for s in c["actual"]["structure"]
                                if s["assert"] != dropped]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a9-mysql57-complete-pair":
            spec["structure"] = [s for s in spec["structure"]
                                 if s["assert"] != dropped]
    run("t06a9 structure query deleted on both sides rejected", a, "T06-A1", m)

    # Same-variant defenses: cross-anchor donor reuse, a metadata slot
    # demoted to an offline record, and a case deleted on both sides.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a9-mysql57-complete-pair",
         by_id(a, "T06.meta.t06-a9-mysql84-complete-pair"))
    run("t06a9 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a9-tidb85-now-spelling",
         by_id(a, "T06.cli.t06-a9-tidb-now-spelling"))
    run("t06a9 metadata slot demoted to offline record rejected", a, "identity")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a9-tidb85-missing-created"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a9-tidb85-missing-created"]
    m["required_case_ids"].remove(victim)
    run("t06a9 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A9-R1 additions: actual finding identity is strict. Expected
    # manifest entries keep the compact shorthand, but a recorded finding
    # that is missing, empties, or mistypes statement_kind is rejected —
    # never defaulted to "ddl". Ordering stays free, multiplicities and
    # message/kind pairing stay bound, and statement_index defaults to the
    # enclosing statement only because the omitempty contract omits zero.

    # Missing statement_kind on one or on both actual findings must fail.
    a, c = t06a9("mysql-missing-both")
    del c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_kind"]
    update_stdout(c)
    run("t06a9r1 one finding missing statement_kind rejected", a, "missing-both")

    a, c = t06a9("tidb-missing-both")
    for finding in c["actual"]["parsed"]["statements"][0]["findings"]:
        del finding["statement_kind"]
    update_stdout(c)
    run("t06a9r1 both findings missing statement_kind rejected", a, "missing-both")

    # Empty and wrong statement_kind values fail the same contract.
    a, c = t06a9("mysql-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_kind"] = ""
    update_stdout(c)
    run("t06a9r1 empty statement_kind rejected", a, "missing-both")

    a, c = t06a9("mysql-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"][1]["statement_kind"] = "dml"
    update_stdout(c)
    run("t06a9r1 wrong statement_kind rejected", a, "missing-both")

    # Multiset semantics: reordering the complete entries is legal, and an
    # explicit statement_index equal to the enclosing statement (the legal
    # omitempty-zero form) is legal.
    a, c = t06a9("mysql-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"].reverse()
    update_stdout(c)
    run("t06a9r1 finding order swapped still passes", a)

    a, c = t06a9("mysql-missing-both")
    for finding in c["actual"]["parsed"]["statements"][0]["findings"]:
        finding["statement_index"] = 0
    update_stdout(c)
    run("t06a9r1 explicit zero statement_index passes", a)

    # Wrong statement attribution and malformed field types are never
    # coerced back into the frozen entries.
    a, c = t06a9("mysql-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_index"] = 5
    update_stdout(c)
    run("t06a9r1 nonzero statement attribution rejected", a, "missing-both")

    a, c = t06a9("tidb-missing-both")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["statement_kind"] = 0
    c["actual"]["parsed"]["statements"][0]["findings"][1]["location"] = "1:1"
    c["actual"]["parsed"]["statements"][0]["findings"][1]["metadata"] = ["created"]
    update_stdout(c)
    run("t06a9r1 malformed finding field types rejected", a, "missing-both")

    # --- T06-A9-R2 additions: the EXTRA oracle is a whole-text whitelist.
    # Rolling the recorded query back to the old permissive REPLACE shape
    # is a structure identity mismatch, and rolling manifest and artifact
    # back together still fails the frozen contract.

    old_extra_query = (
        "SELECT TRIM(REPLACE(REPLACE(REPLACE(LOWER(EXTRA),"
        "'default_generated',''),'(0)',''),'()','')) "
        "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
        "AND TABLE_NAME='t' AND COLUMN_NAME='updated_at'")

    a, c = t06a9("mysql84-complete-pair")
    a9_structure_entry(c, "updated_at extra normalized")["sql"] = old_extra_query
    run("t06a9r2 artifact reverted to REPLACE query rejected", a, "structure")

    a, c = t06a9("mysql84-complete-pair")
    m = copy.deepcopy(manifest)
    a9_structure_entry(c, "updated_at extra normalized")["sql"] = old_extra_query
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a9-mysql84-complete-pair":
            for entry in spec["structure"]:
                if entry["assert"] == "updated_at extra normalized":
                    entry["sql"] = old_extra_query
    run("t06a9r2 manifest+artifact reverted to REPLACE query rejected",
        a, "T06-A1", m)

    # --- T06-A9-R2b additions (PAD SPACE hardening): the strict query now
    # compares CAST(LOWER(x) AS BINARY) on both sides. Rolling the recorded
    # query back to the plain LOWER(...) IN shape must fail identity, and
    # rolling manifest+artifact back together still fails the frozen
    # contract — the literal control alone cannot reach the catalog
    # column's PAD SPACE collation, so the catalog-context control must
    # also survive deletion and forgery on either side.

    old_r1_extra_query = (
        "SELECT CASE WHEN LOWER(EXTRA) IN ('','default_generated') THEN '' "
        "WHEN LOWER(EXTRA) IN ('on update current_timestamp',"
        "'on update current_timestamp()','on update current_timestamp(0)',"
        "'default_generated on update current_timestamp',"
        "'default_generated on update current_timestamp()',"
        "'default_generated on update current_timestamp(0)') "
        "THEN 'on update current_timestamp' ELSE '<unrecognized-extra>' END "
        "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
        "AND TABLE_NAME='t' AND COLUMN_NAME='updated_at'")

    a, c = t06a9("mysql84-complete-pair")
    a9_structure_entry(c, "updated_at extra normalized")["sql"] = \
        old_r1_extra_query
    run("t06a9r2b artifact reverted to plain LOWER-IN query rejected",
        a, "structure")

    a, c = t06a9("mysql84-complete-pair")
    m = copy.deepcopy(manifest)
    a9_structure_entry(c, "updated_at extra normalized")["sql"] = \
        old_r1_extra_query
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a9-mysql84-complete-pair":
            for entry in spec["structure"]:
                if entry["assert"] == "updated_at extra normalized":
                    entry["sql"] = old_r1_extra_query
    run("t06a9r2b manifest+artifact reverted to LOWER-IN query rejected",
        a, "T06-A1", m)

    # The catalog-context control is a declared structure entry: dropping it
    # artifact-side breaks the recorded step count, and dropping it on both
    # sides still diverges from the frozen oracle.
    pad_assert = "extra trailing-space catalog context"

    a, c = t06a9("mysql84-complete-pair")
    c["actual"]["structure"] = [
        s for s in c["actual"]["structure"] if s["assert"] != pad_assert]
    run("t06a9r2b catalog-context control deleted artifact-side rejected",
        a, "structure")

    a, c = t06a9("mysql84-complete-pair")
    m = copy.deepcopy(manifest)
    c["actual"]["structure"] = [
        s for s in c["actual"]["structure"] if s["assert"] != pad_assert]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a9-mysql84-complete-pair":
            spec["structure"] = [
                s for s in spec["structure"] if s["assert"] != pad_assert]
    run("t06a9r2b catalog-context control deleted both sides rejected",
        a, "T06-A1", m)

    a, c = t06a9("mysql84-complete-pair")
    m = copy.deepcopy(manifest)
    obs_name = "extra pad-space context observation"
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"] if s["name"] != obs_name]
    for spec in m["metadata_cases"]:
        if spec["id"] == "t06-a9-mysql84-complete-pair":
            spec["execute"] = [
                s for s in spec["execute"] if s["name"] != obs_name]
    run("t06a9r2b pad-space observation deleted both sides rejected",
        a, "T06-A1", m)

    # Forged outputs: a trailing-space catalog value must never record a
    # real role marker, and a legal uppercase literal must never record the
    # sentinel. Both are output mismatches against the frozen expectation.
    a, c = t06a9("mysql84-complete-pair")
    a9_structure_entry(c, pad_assert)["output"] = \
        "created_at:|updated_at:on update current_timestamp"
    run("t06a9r2b trailing-space input recorded as role markers rejected",
        a, "catalog context")

    a, c = t06a9("mysql84-complete-pair")
    parts = a9_structure_entry(c, "literal control")["output"].split("|")
    parts[2] = "<unrecognized-extra>"  # 'DEFAULT_GENERATED' is legal
    a9_structure_entry(c, "literal control")["output"] = "|".join(parts)
    run("t06a9r2b legal uppercase literal recorded as sentinel rejected",
        a, "literal control")

    a, c = t06a9("mysql84-complete-pair")
    parts = a9_structure_entry(c, "literal control")["output"].split("|")
    parts[18] = "on update current_timestamp"  # 'on update current_timestamp ' is illegal
    a9_structure_entry(c, "literal control")["output"] = "|".join(parts)
    run("t06a9r2b trailing-space literal recorded as marker rejected",
        a, "literal control")

    # --- T06-A10 additions (#85): single-PK auto_increment require and the
    # explicit init-value equality policy on the 292-case set. Every
    # mutation names a real regression mode: a missed or forged blocker, a
    # swapped finding identity between the two rules, an equality check
    # weakened into pass, the composite skip laundered as satisfaction, the
    # isolated profile swapped or re-parametrized, the column attribute and
    # the table option impersonating each other, observation steps deleted
    # or forged (missing row as empty EXTRA, broken allocator shape, wrong
    # target), a product reject skipping the driver CREATE, and denominator
    # shrinkage on either side.

    def t06a10(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a10-" + suffix)
        return candidate, case

    def a10_structure_entry(case, needle):
        return next(s for s in case["actual"]["structure"]
                    if needle in s["assert"])

    def a10_execute_step(case, needle):
        return next(s for s in case["actual"]["execute"]
                    if needle in s["name"])

    # The missing-AUTO_INCREMENT blocker must fire exactly once on the pk
    # rule; dropping it or recording pass launders a real reject.
    a, c = t06a10("mysql-pk-no-auto")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"] = []
    parsed["verdict"] = "pass"
    parsed["summary"]["blockers"] = 0
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a10 pk-no-auto missed blocker rejected", a, "pk-no-auto")

    # A fabricated finding on the clean pk-auto role is equally invalid.
    a, c = t06a10("mysql-pk-auto")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-mysql-pk-no-auto")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a10 pk-auto forged finding rejected", a, "pk-auto")

    # The init equality rule: recording the match as a reject, or the
    # mismatch as a pass, breaks the frozen verdict.
    a, c = t06a10("mysql-init-match")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-mysql-init-mismatch")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a10 init-match recorded as reject rejected", a, "init-match")

    a, c = t06a10("tidb-init-mismatch")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"] = []
    parsed["verdict"] = "pass"
    parsed["summary"]["blockers"] = 0
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a10 init-mismatch recorded as pass rejected", a, "init-mismatch")

    # Equality is exact: swapping required/actual or forcing them equal is
    # not the 8-vs-9 finding.
    a, c = t06a10("mysql-init-mismatch")
    md = c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]
    md["required_value"], md["actual_value"] = 9, 8
    update_stdout(c)
    run("t06a10 required/actual values swapped rejected", a, "init-mismatch")

    a, c = t06a10("mysql-init-mismatch")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["actual_value"] = 8
    update_stdout(c)
    run("t06a10 actual_value forced equal rejected", a, "init-mismatch")

    # The two rules are distinct identities: an init finding cannot stand
    # in for the pk missing-auto finding or vice versa.
    a, c = t06a10("mysql-pk-no-auto")
    c["actual"]["parsed"]["statements"][0]["findings"] = [
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-mysql-init-mismatch")
                      ["actual"]["parsed"]["statements"][0]["findings"][0])]
    update_stdout(c)
    run("t06a10 pk finding substituted by init finding rejected", a, "pk-no-auto")

    a, c = t06a10("tidb-init-mismatch")
    c["actual"]["parsed"]["statements"][0]["findings"] = [
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-tidb-pk-no-auto")
                      ["actual"]["parsed"]["statements"][0]["findings"][0])]
    update_stdout(c)
    run("t06a10 init finding substituted by pk finding rejected", a, "init-mismatch")

    # The composite control skips the single-member check; recording a
    # blocker on it, or shrinking its stored PK to one member, is a lie.
    a, c = t06a10("mysql-composite")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-mysql-pk-no-auto")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a10 composite forged with pk finding rejected", a, "composite")

    a, c = t06a10("mysql84-composite")
    a10_structure_entry(c, "primary index part count")["output"] = "1"
    run("t06a10 composite stored PK shrunk to one member rejected", a, "structure")

    a, c = t06a10("mysql84-composite")
    a10_structure_entry(c, "primary key members in key order")["output"] = \
        "tenant_id:1,id:2"
    run("t06a10 composite member order swapped rejected", a, "structure")

    a, c = t06a10("mysql84-composite")
    a10_structure_entry(c, "id extra exactly empty")["output"] = "0"
    run("t06a10 composite forged auto_increment EXTRA rejected", a, "extra")

    # Profile identity and parametrization: the off control must stay
    # clean, the isolated profile must not silently become all-off, and a
    # re-parametrized init value must not launder 9 under value=8.
    a, c = t06a10("mysql-pk-off")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a10-mysql-pk-no-auto")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a10 pk-off control forged with finding rejected", a, "pk-off")

    a, c = t06a10("mysql-pk-no-auto")
    m = copy.deepcopy(manifest)
    next(s for s in m["cli_cases"]
         if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("t06a10 isolated pk profile swapped for all-off rejected", a, "T06-A1", m)

    a, c = t06a10("mysql-init-mismatch")
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a10-init-value-isolated"]["enable"][
        "ddl.table.auto_increment.init_value.require"]["params"]["value"] = 9
    run("t06a10 init profile re-parametrized to value=9 rejected", a, "T06-A1", m)

    a, c = t06a10("mysql-init-mismatch")
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a10-init-value-isolated"]["enable"][
        "ddl.table.auto_increment.init_value.require"]["params"]["required"] = True
    run("t06a10 init profile gained a required param rejected", a, "T06-A1", m)

    # The declaration facts stay separate: the column flag finding cannot
    # borrow the table-option identity, and the table-option finding cannot
    # borrow the column metadata.
    a, c = t06a10("mysql-pk-no-auto")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["type"] = "8"
    update_stdout(c)
    run("t06a10 pk finding metadata impersonates option rejected", a, "pk-no-auto")

    # The record-only observations are bound and shaped: deleting one,
    # forging the allocator shape or target, faking SHOW CREATE, or letting
    # a missing-row read launder as empty EXTRA all fail.
    a, c = t06a10("mysql84-pk-auto")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "allocator state observation"]
    run("t06a10 allocator observation deleted rejected", a, "allocator")

    a, c = t06a10("mysql84-pk-auto")
    a10_execute_step(c, "allocator state observation")["stdout"] = \
        "observation\nallocator|golden|t|value:abc"
    run("t06a10 allocator value shape broken rejected", a, "allocator")

    a, c = t06a10("mysql84-pk-auto")
    a10_execute_step(c, "allocator state observation")["stdout"] = \
        "observation\nallocator|otherdb|t|value:8"
    run("t06a10 allocator row bound to wrong schema rejected", a, "allocator")

    a, c = t06a10("mysql84-pk-auto")
    a10_execute_step(c, "show create observation")["stdout"] = "ok"
    run("t06a10 show create output forged rejected", a, "show create")

    a, c = t06a10("mysql84-pk-no-auto")
    a10_execute_step(c, "column extra raw observation")["stdout"] = ""
    run("t06a10 missing row laundered as empty extra rejected", a, "extra raw")

    hdr = ddl_golden.T06_A10_EXTRA_RAW_HEADER
    a, c = t06a10("mysql84-pk-auto")
    a10_execute_step(c, "column extra raw observation")["stdout"] = \
        hdr + "\nid:<null>:utf8mb4:utf8mb4_0900_ai_ci"
    run("t06a10 NULL extra recorded as real marker rejected", a, "hex contradicts")

    a, c = t06a10("tidb85-init-mismatch")
    a10_execute_step(c, "column extra raw observation")["stdout"] = \
        hdr + "\nid:6175746F5F696E6372656D656E74"  # member shape broken
    run("t06a10 raw extra member shape broken rejected", a, "member shape")

    # A product reject must never skip the driver replay: the rejected
    # roles still execute the same CREATE on the server.
    a, c = t06a10("mysql84-init-mismatch")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "driver applies the audited create"]
    run("t06a10 product reject skipped driver create rejected", a, "execute")

    a, c = t06a10("mysql80-pk-no-auto")
    a10_execute_step(c, "driver applies the audited create")["rc"] = 1
    run("t06a10 driver create rc forged nonzero rejected", a, "execute")

    # Denominator and identity: cross-anchor donor reuse, a metadata slot
    # demoted to an offline record, and a case deleted on both sides.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a10-mysql57-pk-auto",
         by_id(a, "T06.meta.t06-a10-mysql84-pk-auto"))
    run("t06a10 mysql84 record re-keyed as mysql57 rejected", a, "identity")
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a10-tidb85-init-mismatch",
         by_id(a, "T06.cli.t06-a10-tidb-init-mismatch"))
    run("t06a10 metadata slot demoted to offline record rejected", a, "identity")
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a10-mysql84-init-mismatch"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a10-mysql84-init-mismatch"]
    m["required_case_ids"].remove(victim)
    run("t06a10 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A10-R1: full record-set and object-identity checks on the
    # three observation steps. Every mutation starts from a clean copy and
    # only rewrites the step's stdout; the fixed header plus exactly-one-
    # record contract makes a payload hiding behind another row, a wrong
    # target ahead of the real row, or a missing record all fail. ---

    # A. allocator: the single 'allocator|golden|t|(null|value:<digits>)'
    # record is the whole contract — the counter is verbatim observed and
    # never compared to the declared init value.
    def a10_alloc(case):
        return a10_execute_step(case, "allocator state observation")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = ("observation\nallocator|golden|t|value:9\n"
                              "allocator|golden|t|value:9")
    run("t06a10r1 allocator duplicate identical rows rejected", a, "exactly one")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = ("observation\nallocator|golden|t|value:9\n"
                              "allocator|golden|t|value:8")
    run("t06a10r1 allocator conflicting values rejected", a, "exactly one")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = ("observation\nallocator|golden|u|value:777\n"
                              "allocator|golden|t|value:9")
    run("t06a10r1 allocator wrong target ahead of real row rejected", a,
        "exactly one")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = ("observation\nnot-an-observation\n"
                              "allocator|golden|t|value:9")
    run("t06a10r1 allocator malformed row ahead of real row rejected", a,
        "exactly one")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = "observation"
    run("t06a10r1 allocator header without data row rejected", a, "exactly one")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = "observation\nallocator|golden|u|value:8"
    run("t06a10r1 allocator wrong table rejected", a,
        "is not 'allocator|golden|t|")

    a, c = t06a10("mysql84-init-mismatch")
    a10_alloc(c)["stdout"] = "allocator|golden|t|value:9"
    run("t06a10r1 allocator record without header rejected", a, "header")

    # Any legal single record stays an observation: the value is never
    # compared to the declared init value, so null/0/8/9 all pass.
    for legal in ("null", "value:0", "value:8", "value:9"):
        a, c = t06a10("mysql84-init-mismatch")
        a10_alloc(c)["stdout"] = f"observation\nallocator|golden|t|{legal}"
        run(f"t06a10r1 allocator legal {legal} accepted", a)

    # B. raw EXTRA: one aggregate record naming the declared columns in
    # ordinal order; duplicates, a wrong-member record ahead of the real
    # one, or a header-only result all fail.
    def a10_raw(case):
        return a10_execute_step(case, "column extra raw observation")

    composite_row = ("id::utf8mb4:utf8mb4_0900_ai_ci|"
                     "tenant_id::utf8mb4:utf8mb4_0900_ai_ci")
    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = hdr + "\n" + composite_row + "\n" + composite_row
    run("t06a10r1 raw extra duplicate payload rejected", a, "exactly one")

    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = (hdr + "\nid::utf8mb4:utf8mb4_0900_ai_ci\n"
                            + composite_row)
    run("t06a10r1 raw extra wrong members ahead of real row rejected", a,
        "exactly one")

    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = hdr
    run("t06a10r1 raw extra header without data row rejected", a, "exactly one")

    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = (hdr + "\ntenant_id::utf8mb4:utf8mb4_0900_ai_ci|"
                            "id::utf8mb4:utf8mb4_0900_ai_ci")
    run("t06a10r1 raw extra member order swapped rejected", a, "members")

    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = (hdr + "\nid::utf8mb4:utf8mb4_0900_ai_ci|"
                            "tenant_id::utf8mb4:utf8mb4_0900_ai_ci|"
                            "extra_col::utf8mb4:utf8mb4_0900_ai_ci")
    run("t06a10r1 raw extra phantom member rejected", a, "members")

    a, c = t06a10("mysql84-composite")
    a10_raw(c)["stdout"] = composite_row
    run("t06a10r1 raw extra record without header rejected", a, "header")

    # C. SHOW CREATE: the header is 'Table\tCreate Table' and the single
    # record must name object t with a DDL head opening `CREATE TABLE `t``;
    # the DDL body itself stays an opaque observation.
    def a10_show(case):
        return a10_execute_step(case, "show create observation")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = ("Table\tCreate Table\nu\tCREATE TABLE `u` "
                             "(`id` bigint) ENGINE=InnoDB")
    run("t06a10r1 show create names object u rejected", a, "bound to")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = ("Table\tCreate Table\nt\tCREATE TABLE `u` "
                             "(`id` bigint) ENGINE=InnoDB")
    run("t06a10r1 show create ddl opens u rejected", a, "bound to")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = "Table\tCreate Table\nCREATE TABLE"
    run("t06a10r1 show create bare keyword row rejected", a, "bound to")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = "Table\tCreate Table"
    run("t06a10r1 show create header without data row rejected", a,
        "exactly one")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = ("Table\tCreate Table\nt\tCREATE TABLE `t` "
                             "(`id` bigint) ENGINE=InnoDB\nt\tCREATE TABLE "
                             "`t` (`id` bigint) ENGINE=InnoDB")
    run("t06a10r1 show create duplicate record rejected", a, "exactly one")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = "t\tCREATE TABLE `t` (`id` bigint) ENGINE=InnoDB"
    run("t06a10r1 show create record without header rejected", a, "header")

    # --- T06-A10-R2: the observation stdout field is a client-captured
    # string by contract — a non-string JSON value must return a contract
    # failure, never an exception, and must not be coerced with str() or a
    # default. The SHOW CREATE head must carry the complete `t` token and
    # continue straight into the column-definition paren. ---

    for obs_name in ("column extra raw observation",
                     "allocator state observation",
                     "show create observation"):
        for bad in (1, True, ["bad"], {"bad": "value"}, None):
            a, c = t06a10("mysql84-init-mismatch")
            a10_execute_step(c, obs_name)["stdout"] = bad
            run(f"t06a10r2 {obs_name.split()[0]} stdout {type(bad).__name__} "
                "rejected", a, "not a string")
        a, c = t06a10("mysql84-init-mismatch")
        a10_execute_step(c, obs_name)["stdout"] = ""
        run(f"t06a10r2 {obs_name.split()[0]} empty stdout rejected", a,
            "produced no output")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = ("Table\tCreate Table\nt\tCREATE TABLE `t`.`u` "
                             "(`id` bigint)")
    run("t06a10r2 show create qualified name rejected", a, "bound to")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = ("Table\tCreate Table\nt\tCREATE TABLE `t``shadow` "
                             "(`id` bigint)")
    run("t06a10r2 show create suffixed name rejected", a, "bound to")

    a, c = t06a10("mysql84-pk-auto")
    a10_show(c)["stdout"] = "Table\tCreate Table\nt\tCREATE TABLE `t`"
    run("t06a10r2 show create truncated head rejected", a, "bound to")

    # --- T06-A11: single-member-PK BIGINT/UNSIGNED proof. The eight offline
    # roles pin rule/message/metadata identity per profile; the sixteen
    # anchored roles pin the driver replay plus the bound nine-field column
    # observation (DATA_TYPE, ordinal, nullability, hex COLUMN_TYPE inside a
    # finite per-role whitelist, byte-empty EXTRA hex). ---

    def t06a11(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a11-" + suffix)
        return candidate, case

    def a11_structure_entry(case, needle):
        return next(s for s in case["actual"]["structure"]
                    if needle in s["assert"])

    def a11_execute_step(case, needle):
        return next(s for s in case["actual"]["execute"]
                    if needle in s["name"])

    def a11_obs(case):
        return a11_execute_step(case, ddl_golden.T06_A11_TYPE_OBS_NAME)

    # A missed blocker on bigint-reject or a fabricated finding on a clean
    # pass launders a real verdict — both directions fail.
    a, c = t06a11("mysql-bigint-reject")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"] = []
    parsed["verdict"] = "pass"
    parsed["summary"]["blockers"] = 0
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a11 bigint-reject missed blocker rejected", a, "bigint-reject")

    a, c = t06a11("mysql-unsigned-reject")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"] = []
    parsed["verdict"] = "pass"
    parsed["summary"]["blockers"] = 0
    parsed["fail_on_triggered"] = False
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a11 unsigned-reject missed blocker rejected", a, "unsigned-reject")

    a, c = t06a11("mysql-bigint-pass")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-mysql-bigint-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a11 bigint-pass forged finding rejected", a, "bigint-pass")

    a, c = t06a11("tidb-unsigned-pass")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-tidb-unsigned-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a11 unsigned-pass forged finding rejected", a, "unsigned-pass")

    # The two rules are distinct identities: a bigint finding cannot stand
    # in for the unsigned finding and vice versa — rule_id, message, and
    # metadata are bound together.
    a, c = t06a11("mysql-bigint-reject")
    c["actual"]["parsed"]["statements"][0]["findings"] = [
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-mysql-unsigned-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0])]
    update_stdout(c)
    run("t06a11 bigint finding substituted by unsigned rejected", a,
        "bigint-reject")

    a, c = t06a11("tidb-unsigned-reject")
    c["actual"]["parsed"]["statements"][0]["findings"] = [
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-tidb-bigint-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0])]
    update_stdout(c)
    run("t06a11 unsigned finding substituted by bigint rejected", a,
        "unsigned-reject")

    # Metadata is part of the finding identity: the extracted type text and
    # the bound column cannot be rewritten or re-attributed.
    a, c = t06a11("mysql-bigint-reject")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["type"] = "bigint(20)"
    update_stdout(c)
    run("t06a11 reject metadata type rewritten rejected", a, "bigint-reject")

    a, c = t06a11("mysql-bigint-reject")
    c["actual"]["parsed"]["statements"][0]["findings"][0]["metadata"]["column"] = "tenant_id"
    update_stdout(c)
    run("t06a11 reject metadata column re-attributed rejected", a,
        "bigint-reject")

    # bigint-pass and unsigned-reject share one SQL: swapping the recorded
    # policy profile between them is a role swap, not an equal-SQL alias.
    a, c = t06a11("mysql-bigint-pass")
    donor = by_id(a, "T06.cli.t06-a11-mysql-unsigned-reject")
    c["policy_profile"], donor["policy_profile"] = (
        donor["policy_profile"], c["policy_profile"])
    run("t06a11 same-sql profiles swapped rejected", a, "policy")

    # Composite roles skip the member check — recording a blocker on the
    # composite, or shrinking its SQL to a single-column form, breaks the
    # frozen role.
    a, c = t06a11("mysql-bigint-composite-skip")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-mysql-bigint-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a11 composite forged with finding rejected", a, "composite")

    a, c = t06a11("mysql-bigint-composite-skip")
    donor_sql = by_id(a, "T06.cli.t06-a11-mysql-bigint-reject")["input_sql"]
    c["input_sql"] = donor_sql
    run("t06a11 composite sql shrunk to single column rejected", a,
        "identity")

    # The off roles stay clean: an all-disabled control cannot borrow a
    # finding, and the isolated profile cannot silently become all-off.
    a, c = t06a11("mysql-bigint-off")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a11-mysql-bigint-reject")
                      ["actual"]["parsed"]["statements"][0]["findings"][0]))
    parsed["verdict"] = "reject"
    parsed["summary"]["blockers"] = 1
    parsed["fail_on_triggered"] = True
    c["actual"]["exit"] = 1
    update_stdout(c)
    run("t06a11 bigint-off control forged with finding rejected", a,
        "bigint-off")

    a, c = t06a11("mysql-unsigned-reject")
    m = copy.deepcopy(manifest)
    next(s for s in m["cli_cases"]
         if s["id"] == c["cli_case"])["policy"] = "all-rules-disabled"
    c["policy_profile"] = "all-rules-disabled"
    run("t06a11 isolated unsigned profile swapped for all-off rejected", a,
        "T06-A1", m)

    # required=false is a different control from disabled: weakening the
    # declared profile param must fail at the manifest boundary.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a11-pk-bigint-isolated"]["enable"][
        "ddl.table.primary_key.bigint.require"]["params"]["required"] = False
    run("t06a11 bigint profile required weakened rejected", artifact,
        "T06-A1", m)

    # Anchored structure oracle: native int cannot be recorded as bigint,
    # DATA_TYPE cannot launder the unsigned property, and the stored PK
    # member stays exactly id:1.
    a, c = t06a11("mysql84-bigint-reject")
    a11_structure_entry(c, "column id identity")["output"] = "id:bigint:1:NO"
    run("t06a11 native int recorded as bigint rejected", a, "structure")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_structure_entry(c, "id column_type whitelist")["output"] = "0"
    run("t06a11 unsigned column_type outside whitelist rejected", a,
        "structure")

    a, c = t06a11("tidb85-bigint-reject")
    a11_structure_entry(c, "id extra byte-exact")["output"] = "0"
    run("t06a11 signed column forged with extra marker rejected", a,
        "structure")

    a, c = t06a11("mysql57-unsigned-reject")
    a11_structure_entry(c, "primary key member")["output"] = "tenant_id:1"
    run("t06a11 stored pk member rebound rejected", a, "structure")

    # Observation record: header plus exactly one nine-field record bound to
    # golden.t/id with role-scoped COLUMN_TYPE and byte-empty EXTRA.
    for bad in (1, True, ["bad"], {"bad": "value"}, None):
        a, c = t06a11("mysql84-unsigned-pass")
        a11_obs(c)["stdout"] = bad
        run(f"t06a11 obs stdout {type(bad).__name__} rejected", a,
            "not a string")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = ""
    run("t06a11 obs empty stdout rejected", a, "produced no output")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|\n"
        "type|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|")
    run("t06a11 obs duplicate record rejected", a, "exactly one")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = "observation"
    run("t06a11 obs header without record rejected", a, "exactly one")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "type|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|")
    run("t06a11 obs record without header rejected", a, "header")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|otherdb|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|")
    run("t06a11 obs bound to wrong schema rejected", a, "not bound to")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|zzzz|")
    run("t06a11 obs column_type bad hex rejected", a, "legal encoding")

    # The unsigned property is a COLUMN_TYPE fact: dropping it, adding it to
    # a signed role, or smuggling zerofill/unknown suffixes all fail the
    # finite whitelist.
    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20)".encode().hex() + "|")
    run("t06a11 unsigned dropped from column_type rejected", a, "whitelist")

    a, c = t06a11("mysql84-bigint-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|")
    run("t06a11 signed role forged unsigned rejected", a, "whitelist")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned zerofill".encode().hex() + "|")
    run("t06a11 zerofill smuggled into column_type rejected", a, "whitelist")

    # The parser renders signed BIGINT as bigint(20) for every role —
    # broadcasting that single form over every anchored observation still
    # fails on the roles whose whitelist excludes it.
    a = copy.deepcopy(artifact)
    uniform = "bigint(20)".encode().hex()
    for case in a["cases"]:
        if case.get("cli_case", "").startswith("t06-a11-") and \
                case.get("kind") == "cli_metadata":
            for step in case["actual"]["execute"]:
                if step["name"] == ddl_golden.T06_A11_TYPE_OBS_NAME:
                    dt = "int" if "bigint-reject" in case["cli_case"] else "bigint"
                    step["stdout"] = ("observation\ntype|golden|t|id|" + dt +
                                      "|1|NO|" + uniform + "|")
    run("t06a11 uniform parser text broadcast over observations rejected",
        a, "whitelist")

    # A missing row can never launder as byte-empty EXTRA: dropping the
    # ninth field or NULL-ing the record are distinct failures, not the
    # empty marker.
    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex())
    run("t06a11 missing extra hex field laundered as empty rejected", a,
        "9 fields")

    a, c = t06a11("mysql84-unsigned-pass")
    a11_obs(c)["stdout"] = (
        "observation\ntype|golden|t|id|bigint|1|NO|"
        + "bigint(20) unsigned".encode().hex() + "|NULL")
    run("t06a11 NULL extra recorded as empty rejected", a, "byte-empty")

    # A product reject never skips the driver replay: the rejected roles
    # still CREATE successfully, and a nonzero driver rc cannot be recorded
    # as success.
    a, c = t06a11("mysql84-unsigned-reject")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "driver applies the audited create"]
    run("t06a11 product reject skipped driver create rejected", a, "execute")

    a, c = t06a11("mysql80-bigint-reject")
    a11_execute_step(c, "driver applies the audited create")["rc"] = 1
    run("t06a11 driver create failure recorded as success rejected", a,
        "execute")

    a, c = t06a11("mysql84-bigint-pass")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != ddl_golden.T06_A11_TYPE_OBS_NAME]
    run("t06a11 column observation step deleted rejected", a, "observation")

    # Denominator and identity: a cross-anchor donor, an offline demotion,
    # and a case deleted on both sides all fail.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a11-mysql57-unsigned-pass",
         by_id(a, "T06.meta.t06-a11-mysql84-unsigned-pass"))
    run("t06a11 mysql84 record re-keyed as mysql57 rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a11-tidb85-unsigned-reject",
         by_id(a, "T06.cli.t06-a11-tidb-unsigned-reject"))
    run("t06a11 metadata slot demoted to offline record rejected", a,
        "identity")

    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a11-mysql84-unsigned-pass"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a11-mysql84-unsigned-pass"]
    m["required_case_ids"].remove(victim)
    run("t06a11 case deleted on both sides rejected", a, "T06-A1", m)

    # T06-A11-R1: HEX(COLUMN_TYPE) is a raw byte field — complete, consecutive
    # two-digit hex pairs only. bytes.fromhex silently skips ASCII whitespace,
    # so a corrupted field must be rejected by shape before decode; it is
    # never cleaned and re-checked. The whitespace *inside* a legal type such
    # as "bigint(20) unsigned" arrives as hex byte 20 — not as a literal space
    # in the field.

    def a11_set_obs_hex(a, case, column_type_hex, extra_hex=""):
        a11_obs(case)["stdout"] = (
            "observation\ntype|golden|t|id|"
            + ("int" if "bigint-reject" in case["cli_case"] else "bigint")
            + "|1|NO|" + column_type_hex + "|" + extra_hex)
        return a

    # Positive controls: every frozen whitelist form stays accepted for its
    # role (encoded by us into the field — the field, not the whitelist, is
    # what R1 checks), and upper/lower/mixed-case hex digits are all legal.
    for anchor in ("mysql57", "mysql80", "mysql84", "tidb85"):
        for role, forms in ddl_golden.T06_A11_COLUMN_TYPE_WHITELISTS.items():
            for form in forms:
                a, c = t06a11(f"{anchor}-{role}")
                a11_set_obs_hex(a, c, form.encode().hex())
                run(f"t06a11r1 {anchor}-{role} whitelist form {form!r} "
                    "accepted", a)
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "bigint(20) unsigned".encode().hex().upper())
    run("t06a11r1 uppercase hex accepted", a)
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "626967696E742832302920756e5369674E6544")
    run("t06a11r1 mixed-case hex accepted", a)

    # The six whitespace corruptions of the real mysql57 unsigned-pass record
    # (H): pair-separated spaces, leading/trailing space, and tab variants.
    h = "bigint(20) unsigned".encode().hex()
    for label, bad in (
            ("spaces-between-pairs",
             " ".join(h[i:i + 2] for i in range(0, len(h), 2))),
            ("leading-space", " " + h),
            ("trailing-space", h + " "),
            ("tab-between-pairs", h[:2] + "\t" + h[2:]),
            ("leading-tab", "\t" + h),
            ("trailing-tab", h + "\t")):
        a, c = t06a11("mysql57-unsigned-pass")
        a11_set_obs_hex(a, c, bad)
        run(f"t06a11r1 whitespace {label} rejected", a, "legal encoding")

    # Field-shape negatives: empty, odd length, non-hex digits, and a 0x
    # prefix are all malformed encodings — not types to compare.
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "")
    run("t06a11r1 empty column_type hex rejected", a, "legal encoding")
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, h[:-1])
    run("t06a11r1 odd-length column_type hex rejected", a, "legal encoding")
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, h[:4] + "zz" + h[6:])
    run("t06a11r1 non-hex column_type rejected", a, "legal encoding")
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "0x" + h)
    run("t06a11r1 0x-prefixed column_type rejected", a, "legal encoding")

    # Well-formed hex whose bytes are not ASCII, or decode to text outside
    # the role whitelist (trailing space, wrong signedness), still fails.
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, ("bigint(20) unsigned".encode() + b"\x80").hex())
    run("t06a11r1 non-ascii decoded column_type rejected", a,
        "legal encoding")
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "bigint(20) unsigned ".encode().hex())
    run("t06a11r1 encoded trailing space rejected", a, "whitelist")
    a, c = t06a11("mysql57-unsigned-pass")
    a11_set_obs_hex(a, c, "bigint(20)".encode().hex())
    run("t06a11r1 signed hex on unsigned role rejected", a, "whitelist")

    # --- T06-A12 additions: ordinary-column NOT NULL roles ---

    def t06a12(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a12-" + suffix
                    or item.get("metadata_case") == "t06-a12-" + suffix)
        return candidate, case

    def a12_structure_entry(case, needle):
        return next(s for s in case["actual"]["structure"]
                    if needle in s["assert"])

    def a12_execute_step(case, needle):
        return next(s for s in case["actual"]["execute"]
                    if needle in s["name"])

    # Missed blockers on the reject roles and fabricated findings on the
    # clean roles both launder a verdict — each direction fails.
    for role in ("ordinary-nullable", "time-required", "mixed-attribution"):
        a, c = t06a12(f"mysql-{role}")
        parsed = c["actual"]["parsed"]
        parsed["statements"][0]["findings"] = []
        parsed["verdict"] = "pass"
        parsed["summary"]["blockers"] = 0
        parsed["fail_on_triggered"] = False
        c["actual"]["exit"] = 0
        update_stdout(c)
        run(f"t06a12 {role} missed blocker rejected", a, role)

    for role in ("ordinary-not-null", "time-exempt", "text-exempt"):
        a, c = t06a12(f"mysql-{role}")
        parsed = c["actual"]["parsed"]
        parsed["statements"][0]["findings"].append(
            copy.deepcopy(by_id(a, "T06.cli.t06-a12-mysql-ordinary-nullable")
                          ["actual"]["parsed"]["statements"][0]["findings"][0]))
        parsed["verdict"] = "reject"
        parsed["summary"]["blockers"] = 1
        parsed["fail_on_triggered"] = True
        c["actual"]["exit"] = 1
        update_stdout(c)
        run(f"t06a12 {role} forged finding rejected", a, role)

    # Per-column attribution: mixed-attribution must name `ordinary` — a
    # finding bound to the exempted time or TEXT column is still one finding
    # yet must fail, and message/metadata cannot be cross-paired.
    for wrong_column in ("time_c", "payload"):
        a, c = t06a12("mysql-mixed-attribution")
        finding = c["actual"]["parsed"]["statements"][0]["findings"][0]
        finding["message"] = f'column "{wrong_column}" should be declared NOT NULL'
        finding["metadata"]["column"] = wrong_column
        update_stdout(c)
        run(f"t06a12 mixed finding re-attributed to {wrong_column} rejected",
            a, "mixed-attribution")

    a, c = t06a12("mysql-mixed-attribution")
    finding = c["actual"]["parsed"]["statements"][0]["findings"][0]
    finding["message"] = 'column "time_c" should be declared NOT NULL'
    update_stdout(c)
    run("t06a12 mixed message/metadata cross-paired rejected", a,
        "mixed-attribution")

    # time-exempt and time-required share one SQL under opposite verdicts:
    # swapping their complete records or only the recorded profile is a role
    # swap, never an equal-SQL alias.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a12-mysql-time-exempt",
         by_id(a, "T06.cli.t06-a12-mysql-time-required"))
    run("t06a12 time-exempt slot filled by time-required rejected", a,
        "identity")
    a = copy.deepcopy(artifact)
    exempt = by_id(a, "T06.cli.t06-a12-mysql-time-exempt")
    required = by_id(a, "T06.cli.t06-a12-mysql-time-required")
    exempt["policy_profile"], required["policy_profile"] = (
        required["policy_profile"], exempt["policy_profile"])
    run("t06a12 same-sql profiles swapped rejected", a, "policy")

    # required=false and disabled are different mechanisms over one SQL:
    # swapping the recorded outcomes, forging applicable=1 on the
    # not-required control, or fabricating a rule_summary on the disabled
    # control all fail.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a12-mysql-required-false",
         by_id(a, "T06.cli.t06-a12-mysql-disabled"))
    run("t06a12 disabled record in required-false slot rejected", a,
        "identity")
    a, c = t06a12("mysql-required-false")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 1
    update_stdout(c)
    run("t06a12 required-false applicable forged to 1 rejected", a,
        "required-false")
    a, c = t06a12("mysql-disabled")
    c["actual"]["parsed"]["rule_summary"] = {"loaded": 0, "applicable": 0,
                                             "skipped": []}
    update_stdout(c)
    run("t06a12 disabled fabricated rule_summary rejected", a, "disabled")
    a, c = t06a12("mysql-ordinary-nullable")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 0
    update_stdout(c)
    run("t06a12 isolated role applicable forged to 0 rejected", a,
        "ordinary-nullable")

    # Weakening the declared profile params must fail at the manifest
    # boundary — the frozen profile identity, not the policy file hash.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a12-not-null-strict-isolated"]["enable"][
        "ddl.column.not_null.require"]["params"]["allow_time_null"] = True
    run("t06a12 strict profile allow_time_null weakened rejected", artifact,
        "T06-A1", m)
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a12-not-null-strict-isolated"]["enable"][
        "ddl.column.not_null.require"]["params"]["required"] = False
    run("t06a12 strict profile required weakened rejected", artifact,
        "T06-A1", m)
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a12-not-null-time-allow-isolated"]["enable"][
        "ddl.column.not_null.require"]["params"]["allow_time_null"] = False
    run("t06a12 time-allow profile flipped to strict rejected", artifact,
        "T06-A1", m)

    # Structure oracle: IS_NULLABLE is the stored fact — a policy-rejected
    # nullable column recorded as NO, a NOT NULL column recorded as YES, or
    # an exempted time column recorded as NO all fail; the ordered set pins
    # every column, so a dropped column, a swap, or a reordered record fails.
    a, c = t06a12("mysql84-ordinary-nullable")
    a12_structure_entry(c, "ordered column set")["output"] = "golden:t:c:int:1:NO"
    run("t06a12 rejected column recorded IS_NULLABLE=NO rejected", a,
        "structure")

    a, c = t06a12("mysql84-ordinary-not-null")
    a12_structure_entry(c, "ordered column set")["output"] = "golden:t:c:int:1:YES"
    run("t06a12 not-null column recorded IS_NULLABLE=YES rejected", a,
        "structure")

    a, c = t06a12("tidb85-time-exempt")
    a12_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:c:datetime:1:NO")
    run("t06a12 exempted time column forged NO rejected", a, "structure")

    a, c = t06a12("mysql84-mixed-attribution")
    a12_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:ordinary:int:1:YES|golden:t:payload:text:3:YES")
    run("t06a12 mixed column set missing a column rejected", a, "structure")

    a, c = t06a12("mysql84-mixed-attribution")
    a12_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:time_c:datetime:1:YES|golden:t:ordinary:int:2:YES|"
        "golden:t:payload:text:3:YES")
    run("t06a12 mixed column order swapped rejected", a, "structure")

    a, c = t06a12("mysql84-mixed-attribution")
    a12_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:ordinary:datetime:1:YES|golden:t:time_c:int:2:YES|"
        "golden:t:payload:text:3:YES")
    run("t06a12 mixed column type swapped rejected", a, "structure")

    a, c = t06a12("mysql84-mixed-attribution")
    a12_structure_entry(c, "exact user column count")["output"] = "1"
    run("t06a12 mixed column count shrunk rejected", a, "structure")

    # Missing rows or an empty structure output can never launder as the
    # ordered set — the COUNT verify and the GROUP_CONCAT verify are
    # independent legs, and deleting one on the manifest side is caught by
    # the declared-vs-recorded step count.
    a, c = t06a12("mysql84-ordinary-nullable")
    a12_structure_entry(c, "ordered column set")["output"] = ""
    run("t06a12 empty column set output rejected", a, "structure")

    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "t06-a12-mysql84-mixed-attribution"
    case = by_id(a, f"T06.meta.{victim}")
    case["actual"]["structure"] = [
        s for s in case["actual"]["structure"]
        if s["assert"] != "ordered column set"]
    next(s for s in m["metadata_cases"] if s["id"] == victim)["structure"] = [
        s for s in next(s for s in m["metadata_cases"] if s["id"] == victim)["structure"]
        if s["assert"] != "ordered column set"]
    run("t06a12 column-set query deleted both sides rejected", a, "T06-A1", m)

    # A product reject never skips the driver replay, and a driver failure
    # can never be recorded as a native success.
    a, c = t06a12("mysql84-time-required")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "driver applies the audited create"]
    run("t06a12 product reject skipped driver create rejected", a, "execute")

    a, c = t06a12("mysql80-ordinary-nullable")
    a12_execute_step(c, "driver applies the audited create")["rc"] = 1
    run("t06a12 driver create failure recorded as success rejected", a,
        "execute")

    # Denominator and identity: a cross-anchor donor, an offline demotion, a
    # duplicated record, and a case deleted on both sides all fail.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a12-mysql57-mixed-attribution",
         by_id(a, "T06.meta.t06-a12-mysql84-mixed-attribution"))
    run("t06a12 mysql84 record re-keyed as mysql57 rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a12-tidb85-time-required",
         by_id(a, "T06.cli.t06-a12-tidb-time-required"))
    run("t06a12 metadata slot demoted to offline record rejected", a,
        "identity")

    a = copy.deepcopy(artifact)
    a["cases"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a12-mysql-ordinary-nullable")))
    a["executed_count"] = len(a["cases"])
    run("t06a12 duplicate executed case rejected", a, "duplicate")

    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a12-mysql84-time-exempt"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a12-mysql84-time-exempt"]
    m["required_case_ids"].remove(victim)
    run("t06a12 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A12-R1: strict rule_summary shape ---
    # "Absent" means the key does not exist; a summary must be a JSON object;
    # the counters must be JSON integers — presence and typing are validated
    # together, so no blacklist of bad values is exhaustive.

    def a12_summary(case, value, remove=False):
        parsed = case["actual"]["parsed"]
        if remove:
            parsed.pop("rule_summary", None)
        else:
            parsed["rule_summary"] = value
        update_stdout(case)

    # disabled: the key must be absent — null, empty object, empty array,
    # and false are all forged summaries.
    for bad in (None, {}, [], False):
        a, c = t06a12("mysql-disabled")
        a12_summary(c, bad)
        run(f"t06a12r1 disabled summary {bad!r} rejected", a, "absent")

    # enabled roles: a missing key, a null summary, or a non-object summary
    # (int/bool/string/list) all reject — as failures, never exceptions.
    for bad in ("absent", None, 1, True, "bad", [1]):
        a, c = t06a12("mysql-ordinary-not-null")
        a12_summary(c, bad if bad != "absent" else None, remove=bad == "absent")
        run(f"t06a12r1 enabled summary {bad!r} rejected", a, "object")

    # either counter key missing rejects.
    for drop in ("loaded", "applicable"):
        a, c = t06a12("mysql-ordinary-nullable")
        del c["actual"]["parsed"]["rule_summary"][drop]
        update_stdout(c)
        run(f"t06a12r1 missing {drop} key rejected", a, "missing")

    # non-integer counts — bool, float, string, null — reject on both keys.
    for bad in (True, False, 1.0, 0.0, "1", "0", None):
        for key in ("loaded", "applicable"):
            a, c = t06a12("mysql-ordinary-nullable")
            c["actual"]["parsed"]["rule_summary"][key] = bad
            update_stdout(c)
            run(f"t06a12r1 {key}={bad!r} rejected", a, "integer")

    # illegal integer values and wrong role combos reject; the frozen counts
    # are per role — time-exempt stays 1/1 and required-false stays 1/0.
    for suffix, loaded, applicable in (
            ("mysql-ordinary-nullable", 0, 0),
            ("mysql-ordinary-nullable", 2, 1),
            ("mysql-ordinary-nullable", 1, 5),
            ("mysql-time-exempt", 1, 0),
            ("mysql-required-false", 1, 1),
            ("mysql-required-false", 0, 0),
            ("tidb-ordinary-nullable", 0, 1)):
        a, c = t06a12(suffix)
        c["actual"]["parsed"]["rule_summary"]["loaded"] = loaded
        c["actual"]["parsed"]["rule_summary"]["applicable"] = applicable
        update_stdout(c)
        run(f"t06a12r1 {suffix} {loaded}/{applicable} rejected", a, "frozen")

    # The same tampering on an anchored metadata role rejects identically —
    # the check is not cli-audit-only.
    a, c = t06a12("mysql84-time-exempt")
    a12_summary(c, 1)
    run("t06a12r1 anchored non-object summary rejected", a, "time-exempt")
    a, c = t06a12("tidb85-ordinary-nullable")
    c["actual"]["parsed"]["rule_summary"]["loaded"] = True
    update_stdout(c)
    run("t06a12r1 anchored bool count rejected", a, "integer")

    # --- T06-A13 additions: five type-family forbid roles ---

    def t06a13(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a13-" + suffix
                    or item.get("metadata_case") == "t06-a13-" + suffix)
        return candidate, case

    def a13_structure_entry(case, needle):
        return next(s for s in case["actual"]["structure"]
                    if needle in s["assert"])

    def a13_execute_step(case, needle):
        return next(s for s in case["actual"]["execute"]
                    if needle in s["name"])

    def a13_finding(case, column, rule_id=None):
        parsed = case["actual"]["parsed"]
        return next(f for s in parsed["statements"] for f in s["findings"]
                    if f["metadata"]["column"] == column
                    and (rule_id is None or f["rule_id"] == rule_id))

    # Missed findings on hit roles and a fabricated finding on a safe role —
    # each direction fails.
    for family in ("blob-text", "json", "bit", "float-double", "timestamp"):
        a, c = t06a13(f"mysql-{family}-mixed-hit")
        parsed = c["actual"]["parsed"]
        parsed["statements"][0]["findings"] = []
        parsed["verdict"] = "pass"
        parsed["summary"]["blockers"] = 0
        parsed["fail_on_triggered"] = False
        c["actual"]["exit"] = 0
        update_stdout(c)
        run(f"t06a13 {family} missed hit rejected", a, family)

        a, c = t06a13(f"mysql-{family}-safe")
        parsed = c["actual"]["parsed"]
        donor = by_id(a, f"T06.cli.t06-a13-mysql-{family}-mixed-hit")
        parsed["statements"][0]["findings"].append(copy.deepcopy(
            donor["actual"]["parsed"]["statements"][0]["findings"][0]))
        parsed["verdict"] = "reject"
        parsed["summary"]["blockers"] = 1
        parsed["fail_on_triggered"] = True
        c["actual"]["exit"] = 1
        update_stdout(c)
        run(f"t06a13 {family} safe forged finding rejected", a, family)

    # The exclusion boundaries: blob/text must never absorb c_json and
    # timestamp must never absorb c_datetime.
    a, c = t06a13("mysql-blob-text-mixed-hit")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append({
        "rule_id": "ddl.column.blob_text.forbid", "level": "blocker",
        "message": 'column "c_json" must not use the blob/text type family',
        "statement_kind": "ddl", "location": {"line": 1, "column": 1},
        "metadata": {"table": "t", "column": "c_json", "type": "json",
                     "family": "blob/text", "charset": ""}})
    parsed["summary"]["blockers"] = 3
    update_stdout(c)
    run("t06a13 blob-text absorbed c_json rejected", a, "blob-text")

    a, c = t06a13("mysql-timestamp-mixed-hit")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].append({
        "rule_id": "ddl.column.timestamp.forbid", "level": "blocker",
        "message": 'column "c_datetime" must not use the timestamp type family',
        "statement_kind": "ddl", "location": {"line": 1, "column": 1},
        "metadata": {"table": "t", "column": "c_datetime", "type": "datetime",
                     "family": "timestamp", "charset": ""}})
    parsed["summary"]["blockers"] = 2
    update_stdout(c)
    run("t06a13 timestamp absorbed c_datetime rejected", a, "timestamp")

    # Two-finding roles: collapse to one, duplicate one entry in place of the
    # other, and cross-pair message/metadata — all reject via the multiset.
    a, c = t06a13("mysql-blob-text-mixed-hit")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].pop()
    parsed["summary"]["blockers"] = 1
    update_stdout(c)
    run("t06a13 blob-text collapsed to one finding rejected", a, "blob-text")

    a, c = t06a13("mysql-blob-text-mixed-hit")
    parsed = c["actual"]["parsed"]
    findings = parsed["statements"][0]["findings"]
    findings[1] = copy.deepcopy(findings[0])
    update_stdout(c)
    run("t06a13 blob-text duplicated c_blob over c_text rejected", a,
        "blob-text")

    a, c = t06a13("mysql-float-double-mixed-hit")
    parsed = c["actual"]["parsed"]
    parsed["statements"][0]["findings"].pop()
    parsed["summary"]["blockers"] = 1
    update_stdout(c)
    run("t06a13 float-double collapsed to one finding rejected", a,
        "float-double")

    a, c = t06a13("mysql-float-double-mixed-hit")
    parsed = c["actual"]["parsed"]
    findings = parsed["statements"][0]["findings"]
    findings[1] = copy.deepcopy(findings[0])
    update_stdout(c)
    run("t06a13 float-double duplicated c_float over c_double rejected", a,
        "float-double")

    a, c = t06a13("mysql-blob-text-mixed-hit")
    finding = a13_finding(c, "c_text")
    finding["message"] = 'column "c_blob" must not use the blob/text type family'
    update_stdout(c)
    run("t06a13 blob-text message/metadata cross-paired rejected", a,
        "blob-text")

    # Shape: the generic rule's family/charset keys and the float/double
    # rule's metadata shape are contract — dropping keys or swapping the
    # rule_id/shape between the two implementations fails.
    a, c = t06a13("mysql-bit-mixed-hit")
    del a13_finding(c, "c_bit")["metadata"]["charset"]
    update_stdout(c)
    run("t06a13 generic finding dropped charset key rejected", a, "bit")

    a, c = t06a13("mysql-json-mixed-hit")
    del a13_finding(c, "c_json")["metadata"]["family"]
    update_stdout(c)
    run("t06a13 generic finding dropped family key rejected", a, "json")

    a, c = t06a13("mysql-float-double-mixed-hit")
    finding = a13_finding(c, "c_float")
    finding["rule_id"] = "ddl.column.blob_text.forbid"
    update_stdout(c)
    run("t06a13 float finding re-badged to blob_text rejected", a,
        "float-double")

    a, c = t06a13("mysql-float-double-mixed-hit")
    finding = a13_finding(c, "c_double")
    finding["metadata"]["family"] = "float/double"
    update_stdout(c)
    run("t06a13 float finding gained family key rejected", a, "float-double")

    # Same SQL under five sibling profiles: swapping complete records or
    # only the recorded profile between two families is a role swap.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a13-mysql-json-mixed-hit",
         by_id(a, "T06.cli.t06-a13-mysql-bit-mixed-hit"))
    run("t06a13 same-sql family records swapped rejected", a, "identity")

    a = copy.deepcopy(artifact)
    json_case = by_id(a, "T06.cli.t06-a13-mysql-json-mixed-hit")
    bit_case = by_id(a, "T06.cli.t06-a13-mysql-bit-mixed-hit")
    json_case["policy_profile"], bit_case["policy_profile"] = (
        bit_case["policy_profile"], json_case["policy_profile"])
    run("t06a13 same-sql family profiles swapped rejected", a, "policy")

    # The three switch states cannot impersonate each other; bool/float
    # counts never launder through the strict summary shape.
    a, c = t06a13("mysql-blob-text-safe")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 0
    update_stdout(c)
    run("t06a13 safe applicable forged to 0 rejected", a, "blob-text")

    a, c = t06a13("mysql-bit-forbid-false")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 1
    update_stdout(c)
    run("t06a13 forbid-false applicable forged to 1 rejected", a, "bit")

    a, c = t06a13("mysql-mixed-off")
    c["actual"]["parsed"]["rule_summary"] = {"loaded": 0, "applicable": 0,
                                             "skipped": []}
    update_stdout(c)
    run("t06a13 all-off fabricated rule_summary rejected", a, "mixed-off")

    a, c = t06a13("mysql-mixed-off")
    c["actual"]["parsed"]["rule_summary"] = None
    update_stdout(c)
    run("t06a13 all-off null rule_summary rejected", a, "absent")

    a, c = t06a13("mysql-timestamp-mixed-hit")
    c["actual"]["parsed"]["rule_summary"]["loaded"] = True
    update_stdout(c)
    run("t06a13 hit loaded bool rejected", a, "timestamp")

    a, c = t06a13("mysql84-float-double-mixed-hit")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 1.0
    update_stdout(c)
    run("t06a13 anchored applicable float rejected", a, "float-double")

    # Weakening a declared profile's forbid param or level fails at the
    # manifest boundary — the frozen profile identity, not the file hash.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a13-bit-on-isolated"]["enable"][
        "ddl.column.bit.forbid"]["params"]["forbid"] = False
    run("t06a13 bit on-profile forbid weakened rejected", artifact,
        "T06-A1", m)

    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a13-json-on-isolated"]["enable"][
        "ddl.column.json.forbid"]["level"] = "warning"
    run("t06a13 json on-profile level weakened rejected", artifact,
        "T06-A1", m)

    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a13-timestamp-false-isolated"]["enable"][
        "ddl.column.timestamp.forbid"]["params"]["forbid"] = True
    run("t06a13 timestamp false-profile flipped on rejected", artifact,
        "T06-A1", m)

    # Column-set oracle: a dropped column, a reorder, a wrong name, or a
    # DATA_TYPE swap all break the frozen ordered set — finding counts can
    # never launder structure corruption.
    a, c = t06a13("mysql84-blob-text-mixed-hit")
    a13_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:c_blob:blob:1|golden:t:c_text:text:2|golden:t:c_json:json:3|"
        "golden:t:c_bit:bit:4|golden:t:c_float:float:5|golden:t:c_double:double:6|"
        "golden:t:c_timestamp:timestamp:7|golden:t:c_datetime:datetime:8")
    run("t06a13 column set dropped c_int rejected", a, "structure")

    a, c = t06a13("mysql84-json-mixed-hit")
    a13_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:c_json:json:1|golden:t:c_text:text:2|golden:t:c_blob:blob:3|"
        "golden:t:c_bit:bit:4|golden:t:c_float:float:5|golden:t:c_double:double:6|"
        "golden:t:c_timestamp:timestamp:7|golden:t:c_datetime:datetime:8|"
        "golden:t:c_int:int:9")
    run("t06a13 column set reordered rejected", a, "structure")

    a, c = t06a13("tidb85-bit-mixed-hit")
    a13_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:c_blob:blob:1|golden:t:c_text:text:2|golden:t:c_json:json:3|"
        "golden:t:c_bit64:bit:4|golden:t:c_float:float:5|golden:t:c_double:double:6|"
        "golden:t:c_timestamp:timestamp:7|golden:t:c_datetime:datetime:8|"
        "golden:t:c_int:int:9")
    run("t06a13 column set wrong name rejected", a, "structure")

    a, c = t06a13("mysql80-float-double-mixed-hit")
    a13_structure_entry(c, "ordered column set")["output"] = (
        "golden:t:c_blob:blob:1|golden:t:c_text:text:2|golden:t:c_json:json:3|"
        "golden:t:c_bit:bit:4|golden:t:c_float:double:5|golden:t:c_double:float:6|"
        "golden:t:c_timestamp:timestamp:7|golden:t:c_datetime:datetime:8|"
        "golden:t:c_int:int:9")
    run("t06a13 column set DATA_TYPE swapped rejected", a, "structure")

    # A product reject never skips the driver replay, and a driver failure
    # can never be recorded as a native success.
    a, c = t06a13("mysql57-timestamp-mixed-hit")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "driver applies the audited create"]
    run("t06a13 product reject skipped driver create rejected", a, "execute")

    a, c = t06a13("mysql84-timestamp-mixed-hit")
    a13_execute_step(c, "driver applies the audited create")["rc"] = 1
    run("t06a13 driver create failure recorded as success rejected", a,
        "execute")

    # Denominator and identity: cross-anchor donor, offline demotion,
    # duplicate record, and both-side deletion all fail.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a13-mysql57-json-mixed-hit",
         by_id(a, "T06.meta.t06-a13-mysql84-json-mixed-hit"))
    run("t06a13 mysql84 record re-keyed as mysql57 rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a13-tidb85-bit-mixed-hit",
         by_id(a, "T06.cli.t06-a13-tidb-bit-mixed-hit"))
    run("t06a13 metadata slot demoted to offline record rejected", a,
        "identity")

    a = copy.deepcopy(artifact)
    a["cases"].append(
        copy.deepcopy(by_id(a, "T06.cli.t06-a13-mysql-bit-mixed-hit")))
    a["executed_count"] = len(a["cases"])
    run("t06a13 duplicate executed case rejected", a, "duplicate")

    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a13-mysql84-json-mixed-hit"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a13-mysql84-json-mixed-hit"]
    m["required_case_ids"].remove(victim)
    run("t06a13 case deleted on both sides rejected", a, "T06-A1", m)

    # --- T06-A14 additions: three table-option allowlist families ---

    def t06a14(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a14-" + suffix
                    or item.get("metadata_case") == "t06-a14-" + suffix)
        return candidate, case

    def a14_structure_entry(case, needle):
        return next(r for r in case["actual"]["structure"]
                    if r["assert"] == needle)

    def a14_finding(case):
        return case["actual"]["parsed"]["statements"][0]["findings"][0]

    # Missed findings on every reject role and forged findings on the pass
    # roles — per family, never borrowed across rules.
    for family in ("engine", "charset", "row-format"):
        for role in ("denied-strict", "omitted-strict", "denied-optional"):
            a, c = t06a14(f"mysql-{family}-{role}")
            c["actual"]["parsed"]["statements"][0]["findings"] = []
            c["actual"]["parsed"]["verdict"] = "pass"
            c["actual"]["parsed"]["summary"]["blockers"] = 0
            update_stdout(c)
            run(f"t06a14 {family} {role} missed finding rejected", a, family)
        for role in ("allowed-strict", "omitted-optional"):
            a, c = t06a14(f"mysql-{family}-{role}")
            donor = by_id(a, f"T06.cli.t06-a14-mysql-{family}-denied-strict")
            c["actual"]["parsed"]["statements"][0]["findings"] = [
                copy.deepcopy(donor["actual"]["parsed"]
                              ["statements"][0]["findings"][0])]
            update_stdout(c)
            run(f"t06a14 {family} {role} forged finding rejected", a, family)

    # The omitted-strict actual is "" — a server default substituted in its
    # place launders declaration-layer evidence into catalog-layer claims.
    a, c = t06a14("mysql-engine-omitted-strict")
    a14_finding(c)["metadata"]["actual"] = "InnoDB"
    update_stdout(c)
    run("t06a14 omitted-strict actual forged to server default rejected",
        a, "engine")

    # Metadata fields are bound as a complete map — a swapped option key, a
    # widened allowed list, or a dropped actual key each fail the frozen
    # entry, not just a count.
    a, c = t06a14("tidb-charset-denied-strict")
    a14_finding(c)["metadata"]["option"] = "engine"
    update_stdout(c)
    run("t06a14 charset finding option key swapped rejected", a, "charset")

    a, c = t06a14("mysql-row-format-denied-strict")
    a14_finding(c)["metadata"]["allowed"] = ["DYNAMIC", "COMPACT"]
    update_stdout(c)
    run("t06a14 row-format allowed list widened in finding rejected", a,
        "row-format")

    a, c = t06a14("tidb-engine-denied-strict")
    del a14_finding(c)["metadata"]["actual"]
    update_stdout(c)
    run("t06a14 engine finding dropped actual key rejected", a, "engine")

    # A duplicated finding can never collapse the single-finding contract.
    a, c = t06a14("mysql-charset-omitted-strict")
    c["actual"]["parsed"]["statements"][0]["findings"].append(
        copy.deepcopy(a14_finding(c)))
    update_stdout(c)
    run("t06a14 charset finding duplicated rejected", a, "charset")

    # require_explicit=false exempts omission only — a denied value under
    # the optional profile forged to pass is the same laundering as a
    # missed strict finding, never legal.
    a, c = t06a14("tidb-row-format-denied-optional")
    c["actual"]["parsed"]["statements"][0]["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["parsed"]["summary"]["blockers"] = 0
    update_stdout(c)
    run("t06a14 tidb denied-optional forged as pass rejected", a,
        "row-format")

    # rule_summary shape: every enabled role is loaded=1/applicable=1 as
    # strict JSON integers — omitted-optional never degrades to the
    # forbid=false 1/0 state, the all-off control carries no key at all,
    # and non-integer counters can never == through.
    a, c = t06a14("mysql-engine-omitted-optional")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 0
    update_stdout(c)
    run("t06a14 omitted-optional applicable forged to 0 rejected", a,
        "engine")

    a, c = t06a14("mysql-charset-denied-off")
    c["actual"]["parsed"]["rule_summary"] = {"loaded": 0, "applicable": 0,
                                             "skipped": []}
    update_stdout(c)
    run("t06a14 denied-off fabricated rule_summary rejected", a, "charset")

    a, c = t06a14("mysql-charset-denied-off")
    c["actual"]["parsed"]["rule_summary"] = None
    update_stdout(c)
    run("t06a14 denied-off null rule_summary rejected", a, "absent")

    a, c = t06a14("tidb-row-format-denied-strict")
    c["actual"]["parsed"]["rule_summary"]["loaded"] = True
    update_stdout(c)
    run("t06a14 loaded bool rejected", a, "row-format")

    a, c = t06a14("mysql84-engine-denied-strict")
    c["actual"]["parsed"]["rule_summary"]["applicable"] = 1.0
    update_stdout(c)
    run("t06a14 anchored applicable float rejected", a, "engine")

    # Strict/optional/off records bound to the same SQL can never swap:
    # same-SQL strict slot refilled by the optional pass record, the off
    # slot refilled by a reject record, and a cross-family record borrowed
    # into the engine slot all fail the frozen role identity.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a14-mysql-engine-omitted-strict",
         by_id(a, "T06.cli.t06-a14-mysql-engine-omitted-optional"))
    run("t06a14 omitted-optional record in strict slot rejected", a,
        "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a14-mysql-engine-denied-off",
         by_id(a, "T06.cli.t06-a14-mysql-engine-denied-optional"))
    run("t06a14 denied-optional record in off slot rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a14-mysql-engine-denied-strict",
         by_id(a, "T06.cli.t06-a14-mysql-charset-denied-strict"))
    run("t06a14 charset record in engine slot rejected", a, "identity")

    a, c = t06a14("mysql-engine-denied-optional")
    c["policy_profile"] = "t06-a14-engine-strict-isolated"
    run("t06a14 optional recorded as strict profile rejected", a,
        "policy_profile")

    a, c = t06a14("mysql-row-format-denied-strict")
    c["policy_profile"] = "t06-a14-charset-strict-isolated"
    run("t06a14 row-format record borrowed charset profile rejected", a,
        "policy_profile")

    # Weakening a declared profile fails at the manifest boundary — widened
    # values, a flipped require_explicit, or a lowered level each break the
    # frozen profile identity even before any case runs.
    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a14-engine-strict-isolated"]["enable"][
        "ddl.table.engine.allowlist"]["params"]["values"] = [
            "InnoDB", "MyISAM"]
    run("t06a14 engine values widened rejected", artifact, "T06-A1", m)

    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a14-charset-strict-isolated"]["enable"][
        "ddl.table.charset.allowlist"]["params"]["require_explicit"] = False
    run("t06a14 charset strict profile weakened rejected", artifact,
        "T06-A1", m)

    m = copy.deepcopy(manifest)
    m["policy"]["profiles"]["t06-a14-row-format-optional-isolated"]["enable"][
        "ddl.table.row_format.allowlist"]["level"] = "warning"
    run("t06a14 row-format level lowered rejected", artifact, "T06-A1", m)

    # Catalog oracle per product: MySQL records the real declared value,
    # TiDB records its compatibility display — forged identities fail the
    # frozen constants even if the manifest were rewritten alongside.
    a, c = t06a14("mysql57-engine-denied-strict")
    a14_structure_entry(c, "engine identity")["output"] = "golden:t:InnoDB"
    run("t06a14 mysql57 MyISAM forged as InnoDB rejected", a, "structure")

    a, c = t06a14("mysql80-row-format-allowed-strict")
    a14_structure_entry(c, "engine and row format identity")["output"] = (
        "golden:t:InnoDB:Compact")
    run("t06a14 mysql80 Dynamic forged as Compact rejected", a, "structure")

    a, c = t06a14("tidb85-engine-denied-strict")
    a14_structure_entry(c, "engine identity")["output"] = "golden:t:MyISAM"
    run("t06a14 tidb85 MyISAM declaration forged into catalog rejected", a,
        "structure")

    a, c = t06a14("tidb85-row-format-allowed-strict")
    a14_structure_entry(c, "engine and row format identity")["output"] = (
        "golden:t:InnoDB:Dynamic")
    run("t06a14 tidb85 DYNAMIC declaration forged into catalog rejected", a,
        "structure")

    a, c = t06a14("mysql84-charset-allowed-strict")
    a14_structure_entry(c, "table charset identity")["output"] = (
        "golden:t:latin1")
    run("t06a14 mysql84 utf8mb4 association forged latin1 rejected", a,
        "structure")

    a, c = t06a14("tidb85-charset-denied-strict")
    a14_structure_entry(c, "charset association single row")["output"] = "2"
    run("t06a14 tidb85 charset association multirow rejected", a,
        "structure")

    a, c = t06a14("mysql80-charset-allowed-strict")
    c["actual"]["structure"] = [
        r for r in c["actual"]["structure"]
        if r["assert"] != "charset association single row"]
    run("t06a14 mysql80 charset association check dropped rejected", a,
        "structure")

    # A product reject never skips the driver replay, and a driver failure
    # can never be recorded as a native success.
    a, c = t06a14("mysql84-engine-denied-strict")
    c["actual"]["execute"] = [
        s for s in c["actual"]["execute"]
        if s["name"] != "driver applies the audited create"]
    run("t06a14 product reject skipped driver create rejected", a,
        "execute")

    a, c = t06a14("mysql57-row-format-denied-strict")
    next(s for s in c["actual"]["execute"]
         if s["name"] == "driver applies the audited create")["rc"] = 1
    run("t06a14 driver create failure recorded as success rejected", a,
        "execute")

    # Denominator and identity: cross-anchor donor, offline demotion,
    # duplicate record, and both-side deletion all fail.
    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a14-mysql57-engine-denied-strict",
         by_id(a, "T06.meta.t06-a14-mysql84-engine-denied-strict"))
    run("t06a14 mysql84 record re-keyed as mysql57 rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.meta.t06-a14-tidb85-charset-allowed-strict",
         by_id(a, "T06.cli.t06-a14-tidb-charset-allowed-strict"))
    run("t06a14 metadata slot demoted to offline record rejected", a,
        "identity")

    a = copy.deepcopy(artifact)
    a["cases"].append(copy.deepcopy(
        by_id(a, "T06.cli.t06-a14-mysql-engine-denied-strict")))
    a["executed_count"] = len(a["cases"])
    run("t06a14 duplicate executed case rejected", a, "duplicate")

    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.meta.t06-a14-mysql84-charset-denied-strict"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["metadata_cases"] = [s for s in m["metadata_cases"]
                           if s["id"] != "t06-a14-mysql84-charset-denied-strict"]
    m["required_case_ids"].remove(victim)
    run("t06a14 case deleted on both sides rejected", a, "T06-A1", m)

    # ---- T06-A15 (issue #85): row-size field-level fact resolution ----
    # The frozen role oracle pins declaration-complete execution, the strict
    # 65535 boundary, field-ordered missing_instance_fact gaps, and the
    # determined-finding-plus-gap coexistence. Every mutation below launders
    # one of those properties: an over-limit role recorded as pass, a safe
    # role carrying a fabricated blocker, a missing fact recorded as
    # complete, wrong/reordered/duplicated required_facts, a declared fact
    # listed as missing, the determined finding dropped beside its gap, the
    # column charset overridden by the table declaration, or the
    # on/not-required/off profiles swapped.

    def t06a15(suffix):
        candidate = copy.deepcopy(artifact)
        case = next(item for item in candidate["cases"]
                    if item.get("cli_case") == "t06-a15-" + suffix)
        return candidate, case

    def a15_statement(case):
        return case["actual"]["parsed"]["statements"][0]

    # Missed blocker on the over-limit role and forged blockers on the two
    # safe boundary roles.
    a, c = t06a15("mysql-above")
    a15_statement(c)["findings"] = []
    c["actual"]["parsed"]["verdict"] = "pass"
    c["actual"]["parsed"]["summary"]["blockers"] = 0
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a15 above recorded as pass rejected", a, "T06-A15")

    for role in ("below", "equal"):
        a, c = t06a15(f"tidb-{role}")
        donor = by_id(a, "T06.cli.t06-a15-tidb-above")
        a15_statement(c)["findings"] = [copy.deepcopy(
            a15_statement(donor)["findings"][0])]
        c["actual"]["parsed"]["verdict"] = "reject"
        c["actual"]["parsed"]["summary"]["blockers"] = 1
        c["actual"]["exit"] = 1
        update_stdout(c)
        run(f"t06a15 {role} forged blocker rejected", a, "T06-A15")

    # A missing required fact recorded as complete: no gap, no finding.
    a, c = t06a15("mysql-missing-charset")
    a15_statement(c)["evidence_gaps"] = []
    c["actual"]["parsed"]["coverage"]["status"] = "complete"
    a15_statement(c)["coverage"]["status"] = "complete"
    c["actual"]["parsed"]["verdict"] = "pass"
    update_stdout(c)
    run("t06a15 missing-charset fabricated complete rejected", a, "T06-A15")

    # required_facts identity is frozen per role — wrong field, reversed
    # order, and a duplicated gap each fail.
    a, c = t06a15("mysql-missing-charset")
    a15_statement(c)["evidence_gaps"][0]["required_facts"] = [
        ddl_golden.T06_A15_FACT_ROW_FORMAT]
    update_stdout(c)
    run("t06a15 charset gap refilled as row-format fact rejected", a,
        "T06-A15")

    a, c = t06a15("mysql-missing-both")
    a15_statement(c)["evidence_gaps"][0]["required_facts"] = [
        ddl_golden.T06_A15_FACT_ROW_FORMAT,
        ddl_golden.T06_A15_FACT_CHARSET]
    update_stdout(c)
    run("t06a15 required_facts order swapped rejected", a, "T06-A15")

    a, c = t06a15("mysql-missing-format-safe")
    a15_statement(c)["evidence_gaps"].append(
        copy.deepcopy(a15_statement(c)["evidence_gaps"][0]))
    update_stdout(c)
    run("t06a15 duplicate gap rejected", a, "T06-A15")

    # A declared fact can never be listed as missing: the above role
    # declares charset+row_format — fabricating a charset gap on it
    # launders declared evidence into a question.
    a, c = t06a15("mysql-above")
    a15_statement(c)["evidence_gaps"] = [{
        "rule_id": ddl_golden.T06_A15_RULE,
        "reason_code": "missing_instance_fact",
        "required_facts": [ddl_golden.T06_A15_FACT_CHARSET]}]
    update_stdout(c)
    run("t06a15 declared charset listed as missing rejected", a, "T06-A15")

    # missing-format-over keeps its determined blocker beside the gap —
    # dropping the finding launders a known violation into review.
    a, c = t06a15("mysql-missing-format-over")
    a15_statement(c)["findings"] = []
    c["actual"]["parsed"]["verdict"] = "review"
    c["actual"]["parsed"]["summary"]["blockers"] = 0
    c["actual"]["exit"] = 0
    update_stdout(c)
    run("t06a15 format-over lost determined finding rejected", a,
        "T06-A15")

    # Column-level charset wins the estimate but metadata.charset records
    # the table declaration — rewriting it to the column charset (or the
    # table one into the estimate) breaks the identity pin.
    a, c = t06a15("mysql-column-override")
    a15_statement(c)["findings"][0]["metadata"]["charset"] = "utf8mb4"
    update_stdout(c)
    run("t06a15 column charset laundered into table metadata rejected", a,
        "T06-A15")

    a, c = t06a15("mysql-column-override")
    a15_statement(c)["findings"][0]["metadata"]["estimated"] = 65536
    a15_statement(c)["findings"][0]["message"] = (
        "estimated row size exceeds 65535 bytes (65536)")
    update_stdout(c)
    run("t06a15 estimate overwritten by table charset rejected", a,
        "T06-A15")

    # column-only-charset proves an unused undeclared table charset is not
    # a required fact — fabricating a charset gap on it fails.
    a, c = t06a15("tidb-column-only-charset")
    a15_statement(c)["evidence_gaps"] = [{
        "rule_id": ddl_golden.T06_A15_RULE,
        "reason_code": "missing_instance_fact",
        "required_facts": [ddl_golden.T06_A15_FACT_CHARSET]}]
    update_stdout(c)
    run("t06a15 unused table charset forged as required rejected", a,
        "T06-A15")

    # The on/not-required/off records share SQL — a not-required record in
    # the on slot, an off record in the on slot, and a fabricated
    # rule_summary under the all-off control each fail the identity pin.
    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a15-mysql-above",
         by_id(a, "T06.cli.t06-a15-mysql-not-required"))
    run("t06a15 not-required record in on slot rejected", a, "identity")

    a = copy.deepcopy(artifact)
    slot(a, "T06.cli.t06-a15-mysql-above",
         by_id(a, "T06.cli.t06-a15-mysql-disabled"))
    run("t06a15 disabled record in on slot rejected", a, "identity")

    a, c = t06a15("mysql-disabled")
    c["actual"]["parsed"]["rule_summary"] = {"loaded": 0, "applicable": 0,
                                             "skipped": []}
    update_stdout(c)
    run("t06a15 disabled fabricated rule_summary rejected", a, "absent")

    a, c = t06a15("mysql-above")
    c["policy_profile"] = ddl_golden.T06_A15_NR_PROFILE
    run("t06a15 on case bound to not-required profile rejected", a,
        "policy_profile")

    # Denominator: an a15 case deleted on both sides still fails because
    # the manifest oracle re-derives the frozen role set.
    a = copy.deepcopy(artifact)
    m = copy.deepcopy(manifest)
    victim = "T06.cli.t06-a15-mysql-missing-both"
    a["cases"] = [x for x in a["cases"] if x["case_id"] != victim]
    a["executed_count"] = len(a["cases"])
    a["required_case_ids"].remove(victim)
    m["cli_cases"] = [s for s in m["cli_cases"]
                      if s["id"] != "t06-a15-mysql-missing-both"]
    m["required_case_ids"].remove(victim)
    run("t06a15 case deleted on both sides rejected", a, "T06-A1", m)

    return results


def t23_instance_fact_tests(tmp):
    """T23 instance-fact query contract (issue #102): the manifest's native
    metadata cases declare tidb_enable_clustered_index, tidb_alter_primary_key
    and tidb_split_region_max_num in expect.instance_facts — the runner must
    resolve each to the same live read the provider performs (a session global
    for the clustered mode, SHOW CONFIG rows for the two tidb-server knobs),
    and a missing/unreadable fact must return None, never a guessed default."""
    results = []
    queries = ddl_golden.INSTANCE_FACT_QUERIES

    ok = queries.get("tidb_enable_clustered_index") == \
        "show variables like 'tidb_enable_clustered_index'"
    print(("PASS " if ok else "FAIL ") + "t23 clustered-index fact reads session global")
    results.append(ok)

    ok = queries.get("tidb_alter_primary_key") == \
        "show config where Type = 'tidb' and Name = 'alter-primary-key'"
    print(("PASS " if ok else "FAIL ") + "t23 alter-primary-key fact reads show config")
    results.append(ok)

    ok = queries.get("tidb_split_region_max_num") == \
        "show config where Type = 'tidb' and Name = 'split-region-max-num'"
    print(("PASS " if ok else "FAIL ") + "t23 split-region-max-num fact reads show config")
    results.append(ok)

    def database_call(anchor, sql, database=None, silent=True, via_stdin=False):
        if "tidb_enable_clustered_index" in sql:
            return 0, "tidb_enable_clustered_index\tint_only", ""
        if "alter-primary-key" in sql:
            return 0, "tidb\t127.0.0.1:4000\talter-primary-key\tfalse", ""
        if "split-region-max-num" in sql:
            return 0, "tidb\t127.0.0.1:4000\tsplit-region-max-num\t1000", ""
        return 1, "", "unknown fact"

    with mock.patch.object(ddl_golden, "db_exec", side_effect=database_call):
        anchor = {"exec_client": ["mysql"], "database": "golden"}
        results.append(ddl_golden.read_instance_fact(anchor, "tidb_enable_clustered_index") == "int_only")
        print(("PASS " if results[-1] else "FAIL ") + "t23 clustered-index value resolves to int_only")
        results.append(ddl_golden.read_instance_fact(anchor, "tidb_alter_primary_key") == "false")
        print(("PASS " if results[-1] else "FAIL ") + "t23 alter-primary-key value resolves to false")
        results.append(ddl_golden.read_instance_fact(anchor, "tidb_split_region_max_num") == 1000)
        print(("PASS " if results[-1] else "FAIL ") + "t23 split-region-max-num resolves numeric 1000")
        results.append(ddl_golden.read_instance_fact(anchor, "nonexistent_fact") is None)
        print(("PASS " if results[-1] else "FAIL ") + "t23 unknown fact key returns None")
        results.append(ddl_golden.read_instance_fact(anchor, "innodb_page_size") is None)
        print(("PASS " if results[-1] else "FAIL ") + "t23 failed read returns None, never a default")

    return results


def t23n_verify_primitive_tests(tmp):
    """T23N verify primitives (issue #102): the real-TiFlash oracle needs two
    comparators the single-shot equality check cannot express — a 'contains'
    substring match for EXPLAIN task rows and a bounded 'poll' for async
    replica availability. An exhausted poll is timeout_undetermined evidence,
    never a pass."""
    results = []
    anchor = {"exec_client": ["mysql"], "database": "golden"}

    def report(name, ok):
        print(("PASS " if ok else "FAIL ") + name)
        results.append(ok)

    v_exact = {"assert": "a", "sql": "SELECT 1", "expect": "1"}
    v_contains = {"assert": "a", "sql": "EXPLAIN SELECT 1", "contains": "tiflash"}
    report("t23n verify exact match true",
           ddl_golden.verify_output_matches(v_exact, "1"))
    report("t23n verify exact match false",
           not ddl_golden.verify_output_matches(v_exact, "2"))
    report("t23n verify contains match true",
           ddl_golden.verify_output_matches(v_contains, "id\ttask\n5\tcop[tiflash]"))
    report("t23n verify contains match false",
           not ddl_golden.verify_output_matches(v_contains, "id\ttask\n5\tcop[tikv]"))

    calls = []

    def sequence_call(anchor_, sql, database=None, silent=True, via_stdin=False):
        calls.append(sql)
        return outs.pop(0)

    # Single-shot verify behaves exactly like the historical read.
    outs = [(0, "0", "")]
    with mock.patch.object(ddl_golden, "db_exec", side_effect=sequence_call):
        rec, ok, timeout = ddl_golden.run_verify_check(anchor, v_exact)
    report("t23n single-shot mismatch keeps historical shape",
           not ok and not timeout and rec["output"] == "0" and "attempts" not in rec)

    # Poll retries until the comparator matches and records the attempt count.
    outs = [(0, "0", ""), (0, "0", ""), (0, "1", "")]
    calls.clear()
    polled = dict(v_exact)
    polled["poll"] = {"attempts": 5, "interval_sec": 0}
    with mock.patch.object(ddl_golden, "db_exec", side_effect=sequence_call):
        rec, ok, timeout = ddl_golden.run_verify_check(anchor, polled)
    report("t23n poll matches on third attempt",
           ok and not timeout and rec.get("attempts") == 3 and len(calls) == 3)

    # An exhausted poll is a timeout record carrying the last observation,
    # never a fabricated match.
    outs = [(0, "0", "")] * 5
    calls.clear()
    with mock.patch.object(ddl_golden, "db_exec", side_effect=sequence_call):
        rec, ok, timeout = ddl_golden.run_verify_check(anchor, polled)
    report("t23n exhausted poll is timeout_undetermined",
           not ok and timeout and rec.get("timeout") is True
           and rec.get("attempts") == 5 and rec["output"] == "0" and len(calls) == 5)

    # R19 A3: a nonzero rc is a real failed observation — polling fails fast,
    # never retried into an apparent success. The record carries the error and
    # preserves every observation.
    outs = [(1, "", "conn refused"), (0, "1", "")]
    calls.clear()
    with mock.patch.object(ddl_golden, "db_exec", side_effect=sequence_call):
        rec, ok, timeout = ddl_golden.run_verify_check(anchor, polled)
    report("r19 poll fails fast on nonzero rc",
           not ok and rec.get("error") is True and len(calls) == 1
           and [o["n"] for o in rec["observations"]] == [1])

    # R19 A2: a malformed 'contains' declaration is an invalid-verify error
    # record before any mysql call — never a wildcard, never a TypeError.
    outs = [(0, "1", "")]
    calls.clear()
    for bad in ("", 1, None, ["x"], {"k": 1}):
        badv = dict(v_exact); badv.pop("expect"); badv["contains"] = bad
        with mock.patch.object(ddl_golden, "db_exec", side_effect=sequence_call):
            rec, ok, timeout = ddl_golden.run_verify_check(anchor, badv)
        if not (not ok and rec.get("error") is True and len(calls) == 0):
            report(f"r19 invalid contains {bad!r} rejected before exec", False)
            break
    else:
        report("r19 invalid contains values rejected before exec", True)
    report("r19 contains and expect together rejected",
           ddl_golden.verify_shape_error({"contains": "x", "expect": "y"}) is not None)
    report("r19 valid contains shape accepted",
           ddl_golden.verify_shape_error({"contains": "tiflash"}) is None)
    report("r19 absent contains keeps expect comparator",
           ddl_golden.verify_output_matches({"expect": "1"}, "1")
           and not ddl_golden.verify_output_matches({"expect": "1"}, "2"))

    # A per-query timeout inside a poll is an error record with its own
    # marker — never an unbounded retry.
    import subprocess as _sp
    def timeout_boom(*a, **k):
        raise _sp.TimeoutExpired(cmd="mysql", timeout=120)
    with mock.patch.object(ddl_golden, "db_exec", side_effect=timeout_boom):
        rec, ok, timeout = ddl_golden.run_verify_check(anchor, polled)
    report("r19 query timeout is error record not silent retry",
           not ok and rec.get("error") is True and rec.get("query_timeout") is True
           and len(rec["observations"]) == 1)

    return results


def t23s_manifest_tests(tmp):
    """T23S specials-manifest integrity (issue #102): the authorization-gated
    manifest must keep the locked four-anchor baseline verbatim, mark the new
    PD/TiKV/TiFlash services infra_only with declared data_volumes, and wire
    every TiFlash/apk case to an existing anchor with bounded oracles."""
    results = []
    path = ddl_golden.MANIFEST_DIR / "T23S.json"
    manifest = json.loads(path.read_text(encoding="utf-8"))
    baseline = ddl_golden.load_baseline()

    def report(name, ok):
        print(("PASS " if ok else "FAIL ") + name)
        results.append(bool(ok))

    report("t23s task_id matches file", manifest["task_id"] == "T23S")

    # The locked denominator survives: no baseline failures, and each
    # baseline anchor carries the same pin fields the frozen T23 run used.
    report("t23s baseline anchors pass contract",
           ddl_golden.baseline_manifest_failures(manifest, baseline) == [])
    t23 = json.loads((ddl_golden.MANIFEST_DIR / "T23.json").read_text(encoding="utf-8"))
    same = all(
        manifest["anchors"][k].get(f) == t23["anchors"][k].get(f)
        for k in baseline["required_anchors"]
        for f in ("service", "container", "image", "product",
                  "version_contains", "database", "client_service",
                  "client_container"))
    report("t23s baseline anchors identical to T23", same)

    # Infra anchors: explicit flag + declared volumes with safe fields.
    infra = {"t23spd", "t23stikv", "t23stiflash"}
    report("t23s infra anchors flagged",
           all(manifest["anchors"][k].get("infra_only") for k in infra))
    vols_ok = True
    for k in infra:
        for dv in manifest["anchors"][k].get("data_volumes") or []:
            vols_ok &= bool(dv.get("mount", "").startswith("/")) \
                and bool(dv.get("suffix"))
    report("t23s infra data_volumes declared", vols_ok)

    # Case wiring: every meta case binds a declared anchor; non-infra
    # anchors still expose exec_client; required ids equal the emitted set.
    anchors = manifest["anchors"]
    meta = manifest["metadata_cases"]
    report("t23s meta anchors exist",
           all(c["anchor"] in anchors for c in meta))
    emitted = []
    for key, a in anchors.items():
        if a.get("infra_only"):
            continue
        emitted += [f"T23S.db.{key}.ddl", f"T23S.db.{key}.syntax_negative"]
    emitted += [f"T23S.cli.{c['id']}" for c in manifest["cli_cases"]]
    emitted += [f"T23S.meta.{c['id']}" for c in meta]
    report("t23s required ids equal emitted set",
           manifest["required_case_ids"] == emitted)
    dialects = {c["dialect"] for c in manifest["cli_cases"]}
    report("t23s cli dialects cover baseline",
           set(baseline["required_cli_dialects"]) <= dialects)

    # Oracle discipline: 'contains' never coexists with 'expect'; every poll
    # is bounded; the AVAILABLE oracle is the only polled check and it is
    # capped.
    shape_ok = True
    polls = []
    for c in meta:
        for section in ("setup", "execute", "teardown"):
            for step in c.get(section) or []:
                for v in step.get("verify") or []:
                    shape_ok &= not ("contains" in v and "expect" in v)
                    if "poll" in v:
                        polls.append(v)
        for section in ("post_verify", "structure"):
            for v in c.get(section) or []:
                shape_ok &= not ("contains" in v and "expect" in v)
                if "poll" in v:
                    polls.append(v)
    for v in polls:
        p = v["poll"]
        shape_ok &= int(p.get("attempts") or 0) >= 1 \
            and float(p.get("interval_sec") or 0) >= 0
    report("t23s verify shapes: contains/expect disjoint, polls bounded",
           shape_ok)

    tfc = next(c for c in meta if c["id"] == "C-tiflash-real")
    report("t23s tiflash case pinned to the tikv anchor + requires tiflash",
           tfc["anchor"] == "tidb85tikv"
           and tfc.get("requires_service") == "tiflash")
    avail = [v for s in tfc["execute"] for v in (s.get("verify") or [])
             if "AVAILABLE" in v["sql"]]
    report("t23s tiflash AVAILABLE oracles are bounded polls",
           len(avail) == 2 and all("poll" in v for v in avail))

    # R19 B1/B2/B3: the TiFlash case asserts real plan + data evidence and
    # no case inherits a stale pending_native flag — the manifest itself is
    # the only marker; native execution status lives in the decision record.
    explain = [s for s in tfc["execute"] if "EXPLAIN" in s["sql"].upper()]
    report("t23s EXPLAIN step asserts a tiflash task marker",
           len(explain) == 1 and "tiflash" in (explain[0].get("stdout_contains") or []))
    reads = [s for s in tfc["execute"] if "forced tiflash read" in s["name"]]
    report("t23s forced reads pin exact stdout",
           len(reads) == 2 and all(s.get("expect_stdout") == "tiflash_rows\n1"
                                   for s in reads))
    report("t23s no meta case inherits pending_native",
           all("pending_native" not in c for c in meta))

    apk = [c for c in meta if c["anchor"] == "tidb85apk"]
    report("t23s apk matrix has five cells on the aux anchor", len(apk) == 5)
    facts_ok = all(
        (c["expect"].get("instance_facts") or {})
        .get("tidb_alter_primary_key") == "true"
        for c in apk)
    report("t23s apk cells pin the alter-primary-key=true fact", facts_ok)
    ctl = next(c for c in meta if c["id"] == "apk-false-control-plain-pk")
    report("t23s apk=false control on tikv anchor pins 'false'",
           ctl["anchor"] == "tidb85tikv" and
           (ctl["expect"]["instance_facts"]["tidb_alter_primary_key"] == "false"))

    # Assertion-label regression: a case with one diagnostic and one
    # unsupported entry must emit count-equality assertion names, never
    # zero-implying "no ..." labels.
    parsed = {
        "verdict": "review",
        "coverage": {"status": "incomplete"},
        "statements": [{"index": 0, "findings": [], "coverage": {"status": "incomplete"}}],
        "global_findings": [],
        "diagnostics": [{"classification": "unsupported_statement"}],
        "unsupported": [{"feature": "create_sequence"}],
    }
    expect = {"exit": 1, "verdict": "review", "statements": 1,
              "findings": 0, "diagnostics": 1, "unsupported": 1,
              "coverage": "incomplete", "statement_coverage": ["incomplete"]}
    names = [name for name, _ok, _detail in ddl_golden.cli_case_expect_checks(parsed, 1, expect)]
    report("nonzero diagnostics/unsupported emit count labels",
           "diagnostics count" in names and "unsupported count" in names)
    report("nonzero diagnostics/unsupported never emit zero-count labels",
           "no diagnostics" not in names and "no unsupported" not in names)

    # Assertion-label regression (T06-R2): the findings count-equality
    # assertion must use the truthful "finding count" label for zero, one,
    # and multiple expected findings — never "zero findings".
    def finding_count_names(n):
        parsed = {
            "verdict": "pass",
            "coverage": {"status": "complete"},
            "statements": [{"index": 0, "findings": [
                {"rule_id": "ddl.table.primary_key.require"} for _ in range(n)],
                "coverage": {"status": "complete"}}],
            "global_findings": [],
            "diagnostics": [],
            "unsupported": [],
        }
        expect = {"exit": 0, "verdict": "pass", "statements": 1,
                  "findings": n, "diagnostics": 0, "unsupported": 0,
                  "coverage": "complete", "statement_coverage": ["complete"]}
        return [name for name, _ok, _detail in ddl_golden.cli_case_expect_checks(parsed, 0, expect)]

    report("zero findings emits truthful finding-count label",
           "finding count" in finding_count_names(0))
    report("one finding emits truthful finding-count label",
           "finding count" in finding_count_names(1))
    report("multiple findings emit truthful finding-count label",
           "finding count" in finding_count_names(3))
    report("nonzero findings never emit zero-findings label",
           all("zero findings" not in finding_count_names(n) for n in (0, 1, 3)))

    return results


def ordered_diagnostic_tests():
    first = dict(line=1, column=1, classification="parser_error", audited=False,
                 dialect="postgresql", guidance_code="parser_upgrade_candidate")
    second = dict(first, line=2)
    expect = dict(exit=2, verdict="", statements=0, findings=0, diagnostics=2,
                  unsupported=0, diagnostic_entries=[first, second])
    results = []
    for name, entries, want in [
            ("exact", [first, second], True),
            ("reordered", [second, first], False),
            ("wrong guidance", [dict(first, guidance_code=""), second], False),
            ("wrong classification", [dict(first, classification="unsupported_statement"), second], False),
            ("numeric audited flag", [dict(first, audited=0), second], False),
            ("malformed entry", [None, second], False)]:
        checks = ddl_golden.cli_case_expect_checks({"verdict": "", "diagnostics": entries}, 2, expect)
        actual, = [ok for label, ok, _ in checks if label == "ordered diagnostic entries"]
        results.append(actual == want)
        print(("PASS " if results[-1] else "FAIL ") + "ordered diagnostics: " + name)
    return results


def t31_all_mode_tests():
    """TASK=all oracle contracts (issue #110): the canonical manifest set is
    discovered without platform-variant lanes, and the aggregate validator
    rejects empty suites, zero-case tasks, validation failures, skipped
    cases, and dishonest counters."""
    results = []
    report = lambda name, ok: (results.append(bool(ok)),
                               print(("PASS " if ok else "FAIL ") + name))

    tasks = ddl_golden.discover_all_manifests()
    report("TASK=all discovers the canonical milestone set",
           tasks == sorted(tasks) and "T02" in tasks and "T32" in tasks
           and "T23S" in tasks and "T34" in tasks and "T47" in tasks
           and "T51" in tasks and "T54" in tasks and "T58" in tasks and len(tasks) == 50)
    report("TASK=all excludes platform-variant lanes",
           "T21-arm64" not in tasks)

    def aggregate(entries, executed=None, task_ids=None):
        return {"task_id": "all", "tasks": entries,
                "task_ids": task_ids if task_ids is not None else [e["task_id"] for e in entries],
                "executed_count": sum(e["executed_count"] for e in entries) if executed is None else executed}

    def entry(task, executed, failures=None):
        return {"task_id": task, "executed_count": executed, "passed": executed,
                "assertions": executed * 3, "failures": list(failures or []),
                "artifact": f"/x/{task}/artifact.json", "external_blocker": None}

    per_task = {"TX": {"cases": [{"case_id": "TX.cli.a", "status": "pass"}]},
                "TY": {"cases": [{"case_id": "TY.cli.a", "status": "pass"}]}}
    ok_agg = aggregate([entry("TX", 1), entry("TY", 1)])
    report("valid all-run aggregate passes",
           ddl_golden.validate_all_artifact(ok_agg, per_task) == [])

    report("empty task list rejected",
           ddl_golden.validate_all_artifact(aggregate([]), {}) != [])
    report("zero-case task rejected",
           ddl_golden.validate_all_artifact(
               aggregate([entry("TX", 0), entry("TY", 1)]), per_task) != [])
    report("task validation failure propagates",
           ddl_golden.validate_all_artifact(
               aggregate([entry("TX", 1, ["expect mismatch"]), entry("TY", 1)]),
               per_task) != [])
    skipped = dict(per_task)
    skipped["TX"] = {"cases": [{"case_id": "TX.cli.a", "status": "skipped"}]}
    report("skipped case status rejected",
           ddl_golden.validate_all_artifact(ok_agg, skipped) != [])
    report("dishonest aggregate counter rejected",
           ddl_golden.validate_all_artifact(
               aggregate([entry("TX", 1), entry("TY", 1)], executed=99), per_task) != [])
    report("discovered-but-never-executed task rejected",
           ddl_golden.validate_all_artifact(
               aggregate([entry("TX", 1)], task_ids=["TX", "TY"]), per_task) != [])
    baseline = ddl_golden.load_baseline()
    report("baseline locks the canonical task denominator",
           sorted(baseline.get("required_all_tasks") or []) == tasks)

    # anchor_scope (issue #115 T34): a postgresql-scope manifest is bound to
    # its own required anchor/dialect set — the mysql/tidb anchors are not
    # part of its denominator, an unknown scope is a hard error, and the
    # scoped anchor still pins image digest + platform.
    pg_scope = baseline["manifest_scopes"]["postgresql"]
    pg_manifest = {
        "task_id": "TX", "anchor_scope": "postgresql",
        "anchors": {
            "postgres17": {
                "service": "postgres17", "container": "c",
                "image": pg_scope["required_anchors"]["postgres17"]["image"],
                "product": "postgresql",
                "version_contains": "PostgreSQL 17.7",
                "database": "postgres",
                "exec_client": ["psql", "-U", "postgres"],
            }
        },
    }
    report("pg-scope manifest needs only its scoped anchors",
           ddl_golden.baseline_manifest_failures(pg_manifest, baseline) == [])
    pg_missing = {**pg_manifest, "anchors": {}}
    report("pg-scope missing required anchor rejected",
           any("postgres17" in f for f in ddl_golden.baseline_manifest_failures(pg_missing, baseline)))
    bad_scope = {**pg_manifest, "anchor_scope": "pg17-typo"}
    report("unknown anchor_scope rejected",
           any("manifest_scopes" in f for f in ddl_golden.baseline_manifest_failures(bad_scope, baseline)))
    pg_creds = json.loads(json.dumps(pg_manifest))
    pg_creds["anchors"]["postgres17"]["client_option_file"] = {"container_path": "/x", "user": "u", "password_source": "ephemeral-run-secret"}
    report("pg anchor credential channel rejected",
           any("trust-auth" in f for f in ddl_golden.manifest_credential_failures(pg_creds)))
    report("pg-scope executed denominator is scoped",
           ddl_golden.baseline_executed_failures(
               {"task_id": "TX"},
               {"TX.db.postgres17.ddl", "TX.db.postgres17.syntax_negative"},
               [{"kind": "cli_audit", "dialect": "postgresql"}], baseline,
               manifest=pg_manifest) == [])
    report("pg-scope missing dialect case rejected",
           any("postgresql" in f for f in ddl_golden.baseline_executed_failures(
               {"task_id": "TX"},
               {"TX.db.postgres17.ddl", "TX.db.postgres17.syntax_negative"},
               [{"kind": "cli_audit", "dialect": "mysql"}], baseline,
               manifest=pg_manifest)))

    # reaggregate must refuse before touching Docker: a missing canonical
    # artifact aborts via SystemExit (fail_run), and per-task artifacts built
    # at different git HEADs can never be merged into one milestone record.
    import argparse, tempfile
    empty = tempfile.mkdtemp()
    try:
        ddl_golden.cmd_reaggregate(argparse.Namespace(artifact_dir=empty))
        report("reaggregate refuses a missing canonical artifact", False)
    except SystemExit:
        report("reaggregate refuses a missing canonical artifact", True)

    import json as _json
    for task in tasks:
        tdir = pathlib.Path(empty) / task
        tdir.mkdir(parents=True, exist_ok=True)
        (tdir / "artifact.json").write_text(_json.dumps(
            {"task_id": task, "head_sha": "deadbeef" if task != tasks[-1] else "cafebabe",
             "executed_count": 0, "cases": []}))
    try:
        ddl_golden.cmd_reaggregate(argparse.Namespace(artifact_dir=empty))
        report("reaggregate refuses mixed-HEAD evidence", False)
    except SystemExit:
        report("reaggregate refuses mixed-HEAD evidence", True)
    return results


def t24_evidence_tests(tmp):
    """T24 deployment-evidence capture contract (issue #103): the runner must
    probe the LIVE anchor for target-bound facts and write the evidence file
    the --deployment-evidence-file arg pins — a committed copy binds the wrong
    server_uuid and is provenance only. Column headers must never reach the
    facts, a dead probe must fail closed, and the artifact validator must
    refuse a step record missing the captured facts."""
    results = []
    report = lambda name, ok: (results.append(bool(ok)),
                               print(("PASS " if ok else "FAIL ") + name))

    anchor = {"container": "c", "database": "golden", "product": "mysql",
              "exec_client": ["mysql"]}
    spec = {"path": str(tmp / "ev.json"), "source": "test-source"}

    def exec_ok(a, sql, database=None, silent=True, via_stdin=False):
        if "@@server_uuid" in sql:
            return 0, "@@server_uuid\n1111-uuid", ""
        if "@@version" in sql:
            return 0, "@@version\n8.0.46", ""
        return 1, "", "?"

    def run_ok(argv, timeout=None):
        if argv[-1] == "nproc":
            return 0, "8\n", ""
        return 0, "CapEff:\t00000000a80425fb\n", ""  # bit 23 (CAP_SYS_NICE) clear

    with mock.patch.object(ddl_golden, "db_exec", side_effect=exec_ok), \
         mock.patch.object(ddl_golden, "run_cmd", side_effect=run_ok):
        ev, probes = ddl_golden.capture_deployment_evidence(anchor, spec)
    report("deployment evidence captures live target facts",
           ev == {"host_vcpus": 8, "priority_capable": False, "product": "mysql",
                  "source": "test-source", "target": "1111-uuid", "version": "8.0.46"})
    report("evidence facts strip the client column header",
           ev is not None and ev["target"] == "1111-uuid" and "\n" not in ev["target"])
    report("evidence file written at the pinned path",
           (tmp / "ev.json").exists() and
           json.loads((tmp / "ev.json").read_text())["target"] == "1111-uuid")

    def run_sysnice(argv, timeout=None):
        if argv[-1] == "nproc":
            return 0, "4\n", ""
        return 0, "CapEff:\t00000000a88425fb\n", ""  # bit 23 set

    with mock.patch.object(ddl_golden, "db_exec", side_effect=exec_ok), \
         mock.patch.object(ddl_golden, "run_cmd", side_effect=run_sysnice):
        ev2, _ = ddl_golden.capture_deployment_evidence(anchor, spec)
    report("CAP_SYS_NICE bit maps priority_capable=true",
           ev2 is not None and ev2["priority_capable"] is True and ev2["host_vcpus"] == 4)

    def exec_dead(a, sql, database=None, silent=True, via_stdin=False):
        return 1, "", "gone"

    with mock.patch.object(ddl_golden, "db_exec", side_effect=exec_dead), \
         mock.patch.object(ddl_golden, "run_cmd", side_effect=run_ok):
        ev3, probes3 = ddl_golden.capture_deployment_evidence(anchor, spec)
    report("unreadable anchor facts fail closed",
           ev3 is None and probes3 and all("stdout" in p for p in probes3))

    # Validator path: a metadata case whose manifest declares a
    # deployment_evidence setup step must match the recorded capture.
    m = copy.deepcopy(MANIFEST)
    m["metadata_cases"] = [{
        "id": "rg-lc", "anchor": "mysqlX", "dialect": "mysql",
        "sql": "CREATE RESOURCE GROUP g TYPE=USER", "policy": "all-rules-disabled",
        "connect": {"host": "127.0.0.1", "port": 23384, "user": "root",
                    "password_source": "ephemeral-run-secret", "schema": "golden"},
        "setup": [{"name": "capture-deployment-evidence",
                   "deployment_evidence": {"path": "testdata/x.json", "source": "s"}}],
        "expect": {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0,
                   "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                   "statement_coverage": ["complete"], "evidence_gaps": 0,
                   "fail_on_triggered": False},
    }]
    m["required_case_ids"] = list(m["required_case_ids"]) + ["TX.meta.rg-lc"]
    facts = {"host_vcpus": 8, "priority_capable": False, "product": "mysql",
             "source": "s", "target": "1111-uuid", "version": "8.0.46"}

    def artifact_with(rec):
        a = make_artifact(tmp)
        a["executed_count"] += 1
        a["required_case_ids"] = list(m["required_case_ids"])
        parsed = {"verdict": "pass", "coverage": {"status": "complete"},
                  "statements": [{"index": 0,
                                  "raw_sql": "CREATE RESOURCE GROUP g TYPE=USER",
                                  "findings": [], "coverage": {"status": "complete"}}],
                  "global_findings": [], "diagnostics": [], "unsupported": [],
                  "fail_on_triggered": False}
        a["cases"].append({
            "case_id": "TX.meta.rg-lc", "kind": "cli_metadata", "cli_case": "rg-lc",
            "anchor": "mysqlX", "dialect": "mysql",
            "input_sql": "CREATE RESOURCE GROUP g TYPE=USER",
            "policy_profile": "all-rules-disabled",
            "command": [str(a["cli"]["path"]), "audit", "--dialect", "mysql", "--sql",
                        "CREATE RESOURCE GROUP g TYPE=USER", "--config", str(tmp / "p.yaml"),
                        "--format", "json", "--host", "127.0.0.1", "--port", "23384",
                        "--user", "root", "--schema", "golden"],
            "connect": {"host": "127.0.0.1", "port": 23384},
            "expected": m["metadata_cases"][0]["expect"],
            "actual": {"database": fixture_database(MANIFEST["anchors"]["mysqlX"], "mysqlX", BASELINE),
                       "setup": [rec], "exit": 0,
                       "stdout": json.dumps(parsed), "stderr": "", "parsed": parsed},
            "assertions": [{"name": "a", "ok": True, "detail": "d"}],
            "status": "pass"})
        return a

    good = {"name": "capture-deployment-evidence",
            "deployment_evidence": "testdata/x.json", "facts": dict(facts), "probes": []}
    results.append(check("t24 captured deployment evidence step passes",
                         artifact_with(good), "", manifest=m))
    bad = {"name": "capture-deployment-evidence",
           "deployment_evidence": "testdata/x.json",
           "facts": {"host_vcpus": 8, "version": "8.0.46"}, "probes": []}
    results.append(check("t24 evidence record missing target rejected",
                         artifact_with(bad), "deployment-evidence", manifest=m))
    return results


if __name__ == "__main__":
    sys.exit(main())

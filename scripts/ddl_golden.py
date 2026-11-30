#!/usr/bin/env python3
"""DeltaScope DDL golden-path runner (milestone T02/#81, T04/#83).

`run` mode builds the CLI from the current checkout, starts the pinned
per-anchor database services, executes the manifest's database and CLI cases,
records every raw return code / metadata query result / JSON payload, tears the
stack down deterministically, and then validates the emitted artifact.

`run --task all` (T31/#110) replays that full lifecycle for every canonical
`T<digits>[LETTERS]` manifest in sequence — the canonical set is locked by
`required_all_tasks` in anchors-baseline.json — and emits an `all/` aggregate
artifact over the per-task artifacts.

`validate` mode re-checks an existing artifact without touching Docker: it
rejects zero cases, missing expected fields, unexecuted required cases,
unreachable or version-mismatched databases, fabricated PASS records, and
stale or missing binaries.
"""

import argparse
import datetime
import hashlib
import json
import os
import pathlib
import re
import secrets
import subprocess
import sys
import time

from t07_contract import t07_artifact_failures
from t08_contract import t08_artifact_failures
from t09_contract import t09_artifact_failures
from t10_contract import t10_artifact_failures

ROOT_DIR = pathlib.Path(__file__).resolve().parent.parent
COMPOSE_FILE = ROOT_DIR / "docker" / "ddl-golden-compose.yaml"
COMPOSE_PROJECT = "deltascope-ddl-golden"
MANIFEST_DIR = ROOT_DIR / "testdata" / "ddl-golden"
HEALTH_TIMEOUT_SECONDS = 300
HEALTH_POLL_SECONDS = 5

# Issue #81 R4: the disposable fixture credential is generated per run and
# lives only in process memory. Compose interpolates
# ${DDL_GOLDEN_MYSQL_ROOT_PASSWORD:?} from this process environment and the
# temporary client option file is provisioned from the same value, so no
# literal password exists in the repo, manifests, recorded argv, or evidence.
RUN_SECRET = None
COMPOSE_SECRET_ENV = "DDL_GOLDEN_MYSQL_ROOT_PASSWORD"


def fail_run(message):
    print(f"[ddl-golden][FAIL] {message}", file=sys.stderr)
    raise SystemExit(1)


def run_cmd(args, cwd=None, timeout=120, stdin_text=None, env=None):
    proc = subprocess.run(
        args,
        cwd=str(cwd) if cwd else None,
        input=stdin_text,
        text=True,
        capture_output=True,
        timeout=timeout,
        env=env,
    )
    return proc.returncode, proc.stdout, proc.stderr


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def load_manifest(task):
    path = MANIFEST_DIR / f"{task}.json"
    if not path.is_file():
        fail_run(f"missing task manifest: {path}")
    with path.open("r", encoding="utf-8") as handle:
        manifest = json.load(handle)
    if manifest.get("task_id") != task:
        fail_run(f"manifest task_id mismatch: expected {task}, got {manifest.get('task_id')}")
    return manifest


BASELINE_FILE = MANIFEST_DIR / "anchors-baseline.json"


def load_baseline():
    if not BASELINE_FILE.is_file():
        fail_run(f"missing locked anchor baseline: {BASELINE_FILE}")
    with BASELINE_FILE.open("r", encoding="utf-8") as handle:
        return json.load(handle)


def baseline_required_scope(manifest, baseline):
    """Resolve which required anchor/dialect set governs a manifest.

    Manifests declaring `anchor_scope` (e.g. "postgresql", issue #115) bind to
    `manifest_scopes[scope]`; every other manifest keeps the legacy flat
    required_anchors / required_cli_dialects. An unknown scope is a hard
    failure — a typo'd scope name must not silently widen or narrow the
    denominator."""
    scope = manifest.get("anchor_scope")
    if not scope:
        return (baseline.get("required_anchors") or {},
                baseline.get("required_cli_dialects") or [])
    scoped = (baseline.get("manifest_scopes") or {}).get(scope)
    if scoped is None:
        return None, None
    return (scoped.get("required_anchors") or {},
            scoped.get("required_cli_dialects") or [])


def baseline_manifest_failures(manifest, baseline):
    """Anchors/dialects a manifest may not drop. The baseline file is checked in
    independently of any task manifest, so shrinking a manifest cannot shrink
    the milestone denominator."""
    failures = []
    anchors = manifest.get("anchors") or {}
    required_anchors, _dialects = baseline_required_scope(manifest, baseline)
    if required_anchors is None:
        return [f"manifest anchor_scope {manifest.get('anchor_scope')!r} not declared in baseline manifest_scopes"]
    for key, spec in required_anchors.items():
        anchor = anchors.get(key)
        if anchor is None:
            failures.append(f"baseline anchor {key} missing from manifest")
            continue
        if anchor.get("infra_only"):
            failures.append(f"baseline anchor {key}: infra_only downgrade would lose its required db cases")
        for field in ("product", "version_contains", "image"):
            if anchor.get(field) != spec.get(field):
                failures.append(f"baseline anchor {key}: manifest {field}={anchor.get(field)!r} != baseline {spec.get(field)!r}")
    return failures


def baseline_executed_failures(artifact, executed, cases, baseline, manifest=None):
    """The baseline also fixes what must be executed: every required anchor
    needs its db_ddl + syntax_negative cases, and every required CLI dialect a
    cli_audit case — regardless of what the manifest's required_case_ids say."""
    task = artifact.get("task_id") or ""
    failures = []
    required_anchors, required_dialects = baseline_required_scope(manifest or {}, baseline)
    if required_anchors is None:
        return [f"manifest anchor_scope {(manifest or {}).get('anchor_scope')!r} not declared in baseline manifest_scopes"]
    for key in required_anchors:
        for suffix in ("ddl", "syntax_negative"):
            cid = f"{task}.db.{key}.{suffix}"
            if cid not in executed:
                failures.append(f"baseline case {cid} not executed")
    dialects_executed = {c.get("dialect") for c in cases if c.get("kind") == "cli_audit"}
    for dialect in required_dialects:
        if dialect not in dialects_executed:
            failures.append(f"baseline cli dialect {dialect} not executed")
    return failures


def compose(*args, timeout=180):
    env = None
    if RUN_SECRET:
        env = {**os.environ, COMPOSE_SECRET_ENV: RUN_SECRET}
    rc, out, err = run_cmd(
        ["docker", "compose", "-p", COMPOSE_PROJECT, "-f", str(COMPOSE_FILE), *args],
        cwd=ROOT_DIR,
        timeout=timeout,
        env=env,
    )
    return rc, out, err


def container_health(container):
    rc, out, _ = run_cmd(
        ["docker", "inspect", "--format", "{{if .Config.Healthcheck}}{{ .State.Health.Status }}{{else}}{{.State.Status}}{{end}}", container],
        timeout=30,
    )
    return out.strip() if rc == 0 else "missing"


def wait_for_healthy(containers):
    deadline = time.monotonic() + HEALTH_TIMEOUT_SECONDS
    pending = {c: "pending" for c in containers}
    while time.monotonic() < deadline:
        for container in pending:
            status = container_health(container)
            pending[container] = status
        if all(s == "healthy" or s == "running" for s in pending.values()):
            return pending
        time.sleep(HEALTH_POLL_SECONDS)
    return pending


def image_digest(image):
    rc, out, _ = run_cmd(["docker", "image", "inspect", image, "--format", "{{json .RepoDigests}}"], timeout=30)
    if rc != 0:
        return ""
    digests = json.loads(out.strip() or "[]")
    return digests[0] if digests else ""


def image_facts(image):
    """Return the anchor image's docker image ID and platform.

    Issue #81 requires every anchor case to record the image ID and
    platform/architecture alongside the resolved repo digest so a run can be
    tied to an immutable local image identity. Empty strings when inspect
    fails — the run-level identity proof treats empty fields as failures.
    """
    rc, out, _ = run_cmd(
        ["docker", "image", "inspect", image, "--format", "{{.Id}} {{.Os}}/{{.Architecture}}"],
        timeout=30,
    )
    if rc != 0:
        return {"image_id": "", "platform": ""}
    parts = out.strip().split(" ", 1)
    return {"image_id": parts[0], "platform": parts[1] if len(parts) > 1 else ""}


def image_digests(image):
    """Return the full RepoDigests list for an image reference."""
    rc, out, _ = run_cmd(["docker", "image", "inspect", image, "--format", "{{json .RepoDigests}}"], timeout=30)
    if rc != 0:
        return []
    try:
        return json.loads(out.strip() or "[]")
    except json.JSONDecodeError:
        return []


def container_image(container):
    """Return the image ID the running container was created from."""
    rc, out, _ = run_cmd(["docker", "inspect", container, "--format", "{{.Image}}"], timeout=30)
    return out.strip() if rc == 0 else ""


def prove_anchor_identity(manifest, baseline):
    """Prove immutable image identity for every anchor before fixture SQL runs.

    Issue #81 R2: the locked baseline owns the expected repo digest and the
    expected platform for each required anchor. Recording the digest a run
    happened to resolve is not proof the run used the approved image, so this
    binds three identities together while the containers exist but before any
    fixture statement executes:

    - locked digest: the manifest anchor's image reference must resolve to a
      RepoDigest equal to the baseline lock;
    - inspected image: docker's image ID and os/arch for that reference must
      be non-empty and match the baseline platform lock;
    - running container: the database container's .Image must be the same
      image ID, so a re-pointed tag cannot stand in for the pinned image.

    Returns (facts_by_anchor, failures). Any failure is an external blocker:
    the run must stop before executing fixture SQL rather than degrade to a
    record of whatever happened to be present.
    """
    required = dict(baseline.get("required_anchors") or {})
    # Scoped manifests (anchor_scope) lock their own required anchors, whose
    # digests must pin with the same force as the flat required set.
    scoped_required, _ = baseline_required_scope(manifest, baseline)
    if scoped_required is not None:
        required.update(scoped_required)
    auxiliary = baseline.get("auxiliary_anchors") or {}
    facts = {}
    failures = []
    for key, anchor in manifest["anchors"].items():
        # Auxiliary anchors (e.g. T04-B page-size/index-length fixtures) carry
        # locked digests in their own baseline section: they are pinned with
        # the same force as required anchors but never forced into other
        # task manifests.
        spec = required.get(key) or auxiliary.get(key)
        locked = (spec or {}).get("expected_image_digest", "")
        locked_platform = (spec or {}).get("platform")
        entry = image_facts(anchor["image"])
        entry.update({
            "schema": anchor.get("database"),
            "expected_image_digest": locked or None,
            "locked_platform": locked_platform,
            "resolved_image_digests": image_digests(anchor["image"]),
            "container_image": container_image(anchor["container"]),
        })
        checks = [
            ("baseline has no locked expected_image_digest", spec is not None and not locked),
            ("image inspect failed: empty image id", not entry["image_id"]),
            ("image inspect failed: empty platform", not entry["platform"]),
            ("resolved repo digest differs from locked baseline",
             locked and locked not in entry["resolved_image_digests"]),
            ("running container image identity unavailable", not entry["container_image"]),
            ("running container image id differs from inspected image",
             bool(entry["container_image"]) and entry["container_image"] != entry["image_id"]),
            ("platform differs from locked baseline",
             bool(locked_platform) and entry["platform"] != locked_platform),
        ]
        for label, bad in checks:
            if bad:
                failures.append(
                    f"anchor {key}: {label} "
                    f"(locked={locked!r} resolved={entry['resolved_image_digests']!r} "
                    f"image_id={entry['image_id']!r} container={entry['container_image']!r} "
                    f"platform={entry['platform']!r})")
        facts[key] = entry
    return facts, failures


def manifest_credential_failures(manifest):
    """Manifest wiring for credential-safe client execution (issue #81 R3).

    An anchor declaring client_option_file must point exec_client at that
    file via --defaults-extra-file, and no exec_client element may ever be a
    password-bearing argument regardless of provisioning mode.
    """
    failures = []
    for key, anchor in (manifest.get("anchors") or {}).items():
        client = anchor.get("exec_client") or []
        if anchor.get("product") == "postgresql":
            # The postgres17 anchor runs trust auth: a credential path wired
            # here would mean either a mis-scoped manifest or a half-built
            # secret channel that could serialize into evidence. Fail loud.
            for forbidden in ("client_option_file", "exec_password_env"):
                if anchor.get(forbidden):
                    failures.append(f"anchor {key}: {forbidden} unsupported on postgresql anchors (trust-auth contract)")
        for element in client:
            for pattern in CREDENTIAL_ARG_PATTERNS:
                if pattern.match(element):
                    failures.append(f"anchor {key}: exec_client serializes a password-bearing argument")
        spec = anchor.get("client_option_file")
        if not spec:
            continue
        if spec.get("password") is not None:
            failures.append(f"anchor {key}: client_option_file must not carry a literal password (use password_source)")
        for field in ("container_path", "user", "password_source"):
            if not spec.get(field):
                failures.append(f"anchor {key}: client_option_file missing {field}")
        if spec.get("password_source") and spec["password_source"] != "ephemeral-run-secret":
            failures.append(f"anchor {key}: unsupported password_source {spec['password_source']!r}")
        expected_flag = f"--defaults-extra-file={spec.get('container_path')}"
        if spec.get("container_path") and expected_flag not in client:
            failures.append(
                f"anchor {key}: exec_client must reference {expected_flag}")
    for group in ("cli_cases", "metadata_cases", "error_cases"):
        for spec in manifest.get(group) or []:
            cid = spec.get("id") or "<unnamed>"
            conn = spec.get("connect") or {}
            if conn.get("password") is not None:
                failures.append(f"{group} {cid}: connect must not carry a literal password (use password_source)")
            if conn.get("password_source") and conn["password_source"] != "ephemeral-run-secret":
                failures.append(f"{group} {cid}: unsupported connect password_source {conn['password_source']!r}")
            for env_key, env_val in (spec.get("env") or {}).items():
                if re.search(r"PW|PASSWORD", env_key) and env_val != RUN_SECRET_ENV_SENTINEL:
                    failures.append(f"{group} {cid}: env {env_key} carries a literal credential value")
    return failures


def db_exec_argv(anchor, sql, database=None, silent=True, via_stdin=False):
    """Build the docker-exec argv db_exec would run (for case evidence)."""
    client = list(anchor["exec_client"])
    if database:
        client.append(database)
    argv = ["docker", "exec"]
    if via_stdin:
        # The mysql client splits -e text on ';' and never honors DELIMITER
        # there, so compound-body fixtures must ride stdin batch mode.
        argv.append("-i")
    else:
        # Anchors declare their client's one-shot flag: mysql -Nse/-e,
        # psql -tAXc/-c. A missing key keeps the mysql default so every
        # existing anchor's serialized argv stays byte-identical.
        flag = anchor.get("exec_silent_flag", "-Nse") if silent else anchor.get("exec_flag", "-e")
        client += [flag, sql]
    target = anchor.get("client_container") or anchor["container"]
    if anchor.get("exec_password_env"):
        argv += ["--env", "MYSQL_PWD"]
    return argv + [target, *client]


def provision_client_option_files(manifest, work_dir):
    """Install a restricted MySQL client option file inside each anchor's
    client container so serialized argv carries only the file path.

    Issue #81 R3: disposable fixture passwords must never appear in recorded
    argv/stdout/stderr. The file contents (user/password) come from the
    manifest's client_option_file spec, are written to a 0600 host temp file,
    copied into the container with docker cp, chmod 600 inside, and the host
    copy is removed immediately. Only non-secret facts are returned.
    """
    facts = {}
    failures = []
    secrets_dir = work_dir / ".secrets"
    secrets_dir.mkdir(parents=True, exist_ok=True)
    os.chmod(secrets_dir, 0o700)
    for key, anchor in manifest["anchors"].items():
        spec = anchor.get("client_option_file")
        if not spec:
            continue
        container = anchor.get("client_container") or anchor["container"]
        dest = spec["container_path"]
        local = secrets_dir / f"{key}.cnf"
        password = spec.get("password") or RUN_SECRET
        if not password:
            failures.append(f"anchor {key}: no credential source available for option file")
            continue
        try:
            local.write_text(
                f"[client]\nuser={spec['user']}\npassword={password}\n",
                encoding="utf-8",
            )
            os.chmod(local, 0o600)
            rc, _, err = run_cmd(["docker", "cp", str(local), f"{container}:{dest}"], timeout=60)
            if rc == 0:
                rc, _, err = run_cmd(["docker", "exec", container, "chmod", "600", dest], timeout=60)
            if rc != 0:
                failures.append(f"anchor {key}: option-file install failed: {err.strip()}")
            else:
                facts[key] = {"container": container, "container_path": dest, "mode": "0600"}
        finally:
            local.unlink(missing_ok=True)
    secrets_dir.rmdir()
    return facts, failures


def cleanup_client_option_files(manifest):
    """Remove installed client option files from containers before teardown."""
    removed = {}
    for key, anchor in manifest["anchors"].items():
        spec = anchor.get("client_option_file")
        if not spec:
            continue
        container = anchor.get("client_container") or anchor["container"]
        rc, _, err = run_cmd(
            ["docker", "exec", container, "rm", "-f", spec["container_path"]],
            timeout=60,
        )
        removed[key] = {"removed": rc == 0, "stderr": err.strip() if rc != 0 else ""}
    return removed


CREDENTIAL_ARG_PATTERNS = (
    re.compile(r"^-p\S"),              # mysql -p<secret>
    re.compile(r"^--password(?:=|$)"),  # --password=<secret> / bare --password
)
CREDENTIAL_TEXT_PATTERNS = (
    re.compile(r"password\s*=\s*\S+", re.IGNORECASE),   # password=<secret>
    re.compile(r"MYSQL_PWD\s*=\s*\S+"),                  # MYSQL_PWD=<secret>
)


def _iter_evidence_strings(node, path="$"):
    """Yield (path, string) for every string leaf in a JSON-like structure."""
    if isinstance(node, str):
        yield path, node
    elif isinstance(node, dict):
        for key, value in node.items():
            yield from _iter_evidence_strings(value, f"{path}.{key}")
    elif isinstance(node, (list, tuple)):
        for index, value in enumerate(node):
            yield from _iter_evidence_strings(value, f"{path}[{index}]")


def credential_leak_findings(artifact, manifest):
    """Scan serialized evidence for credential material.

    Detects the known disposable fixture credential (in any password-bearing
    form) plus generic password-bearing command arguments, over argv, stdout,
    stderr, setup and cleanup logs recorded in the artifact.
    """
    secrets = set()
    for anchor in manifest["anchors"].values():
        spec = anchor.get("client_option_file") or {}
        if spec.get("password"):
            secrets.add(spec["password"])
    if RUN_SECRET:
        secrets.add(RUN_SECRET)
    findings = []
    for path, text in _iter_evidence_strings(artifact):
        for pattern in CREDENTIAL_ARG_PATTERNS:
            for token in text.split():
                if pattern.match(token):
                    findings.append(f"{path}: password-bearing argv token {token[:4]}***")
                    break
        for pattern in CREDENTIAL_TEXT_PATTERNS:
            if pattern.search(text):
                findings.append(f"{path}: password-bearing text {pattern.pattern}")
                break
        for secret in secrets:
            for form in (f"-p{secret}", f"--password={secret}", f"--password {secret}",
                         f"password={secret}", f"PASSWORD={secret}", f"MYSQL_PWD={secret}"):
                if form in text:
                    findings.append(f"{path}: fixture credential serialized as {form[:4]}***")
                    break
    return sorted(set(findings))


def db_exec(anchor, sql, database=None, silent=True, via_stdin=False):
    """Execute fixed fixture SQL through the anchor's declared client
    (mysql for mysql/tidb anchors, psql for postgresql anchors)."""
    argv = db_exec_argv(anchor, sql, database=database, silent=silent, via_stdin=via_stdin)
    stdin_text = sql if via_stdin else None
    password_env = anchor.get("exec_password_env")
    if password_env:
        password = os.environ.get(password_env)
        if password is None:
            return 1, "", "required fixture credential environment is unavailable"
        env = {**os.environ, "MYSQL_PWD": password}
        return run_cmd(argv, timeout=120, env=env, stdin_text=stdin_text)
    return run_cmd(argv, timeout=120, stdin_text=stdin_text)


def build_cli(work_dir):
    work_dir.mkdir(parents=True, exist_ok=True)
    binary = work_dir / "deltascope"
    rc, out, err = run_cmd(["go", "env", "GOVERSION"], cwd=ROOT_DIR)
    go_version = out.strip() if rc == 0 else "unknown"
    # pg_query_go links libpg_query through cgo, so the PG-capable golden
    # binary needs CGO_ENABLED=1 (Makefile line of truth). The tag is
    # unconditional so a single binary can audit every dialect the suite
    # covers — TASK=all interleaves mysql/tidb and postgresql manifests.
    build_env = {**os.environ, "CGO_ENABLED": "1"}
    rc, out, err = run_cmd(
        ["go", "build", "-tags", "postgresql", "-o", str(binary), "./cmd/deltascope"],
        cwd=ROOT_DIR,
        timeout=600,
        env=build_env,
    )
    if rc != 0:
        fail_run(f"CLI build failed: {err.strip()}")
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    return {
        "path": str(binary),
        "sha256": digest,
        "build": {
            "command": "CGO_ENABLED=1 go build -tags postgresql -o <artifact>/deltascope ./cmd/deltascope",
            "cgo_enabled": "1",
            "go_version": go_version,
            "built_at": utc_now(),
        },
    }


def sha256_file(path):
    return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()


def make_policies(binary, work_dir, manifest):
    """Build every policy file a manifest may select.

    Without a `policy` block the manifest behaves exactly as before: a single
    generated all-rules-disabled profile (T02/T03 shape). With
    `policy.enable` the manifest fixes an isolated profile — every listed rule
    is enabled with its declared level/params and every other cataloged rule
    is disabled — and an all-rules-disabled file is generated alongside it so
    individual cases can still pin the rule-disabled path (issue #83 T04-A).
    `policy.profiles` names additional isolated profiles a case may select via
    `spec.policy` (issue #83 T04-B). Each enabled rule ID must exist in the
    live `rules list` catalog; the catalog size is never hardcoded.
    """
    rc, out, err = run_cmd([binary, "rules", "list", "--format", "json"], timeout=60)
    if rc != 0:
        fail_run(f"rules list failed: {err.strip()}")
    catalog = json.loads(out)
    ids = sorted({r["rule_id"] for r in catalog.get("rules", [])})
    if not ids:
        fail_run("rules catalog is empty; cannot build isolation profile")

    profile = manifest.get("policy_profile", "all-rules-disabled")
    policy_spec = manifest.get("policy") or {}
    enable = policy_spec.get("enable") or {}
    extra_profiles = {
        name: (spec.get("enable") or {})
        for name, spec in (policy_spec.get("profiles") or {}).items()
    }
    for name in extra_profiles:
        if name == "all-rules-disabled":
            fail_run("policy.profiles may not redefine all-rules-disabled")
        if name == profile:
            fail_run(f"policy.profiles may not redefine the default policy_profile {profile!r}")
    for name, enable_map in [(profile, enable)] + list(extra_profiles.items()):
        for rid in enable_map:
            if rid not in ids:
                fail_run(f"manifest policy profile {name!r} enables unknown rule: {rid}")

    def render(enabled):
        lines = ["rules:"]
        for rid in ids:
            cfg = enabled.get(rid)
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

    def record(name, path, enabled):
        return {
            "profile": name,
            "path": str(path),
            "sha256": sha256_file(path),
            "catalog_rules": len(ids),
            "enabled_rules": enabled,
            "disabled_rules": len(ids) - len(enabled),
        }

    policies = {}
    if enable:
        policy_path = work_dir / "golden-policy.yaml"
        policy_path.write_text(render(enable), encoding="utf-8")
        policies[profile] = record(profile, policy_path, enable)
    for name, enable_map in extra_profiles.items():
        policy_path = work_dir / f"golden-policy-{name}.yaml"
        policy_path.write_text(render(enable_map), encoding="utf-8")
        policies[name] = record(name, policy_path, enable_map)
    alloff_path = work_dir / ("golden-policy-all-off.yaml" if enable or extra_profiles else "golden-policy.yaml")
    alloff_path.write_text(render({}), encoding="utf-8")
    policies["all-rules-disabled"] = record("all-rules-disabled", alloff_path, {})
    return policies


def policy_for_case(manifest, policies, spec):
    """Resolve which generated policy a case pins. Defaults to the manifest
    policy profile; `spec.policy` may select another generated profile such as
    the always-available all-rules-disabled file."""
    name = spec.get("policy") or manifest.get("policy_profile", "all-rules-disabled")
    policy = policies.get(name)
    if policy is None:
        fail_run(f"case {spec.get('id')!r} selects unknown policy profile {name!r}")
    return name, policy


def _expect_repr(mverify):
    """How a verify entry's wanted value reads in evidence: the exact
    'expect' equality target or a 'contains' substring (for outputs like
    EXPLAIN rows whose full text is not a stable oracle)."""
    if "contains" in mverify:
        return f"contains {mverify['contains']!r}"
    return repr(mverify.get("expect"))


def verify_shape_error(mverify):
    """Static verify-declaration contract, checked before any comparison:
    'contains', when present, must be a non-empty string and is mutually
    exclusive with 'expect'. An invalid declaration is a configuration
    error, never a mismatch — it may not be retried, coerced with str(),
    or laundered through the comparator. Returns a bounded reason or
    None."""
    if "contains" in mverify:
        if "expect" in mverify:
            return "contains and expect are mutually exclusive"
        if not isinstance(mverify["contains"], str) or not mverify["contains"]:
            return "contains must be a non-empty string"
    return None


def verify_output_matches(mverify, output):
    """The single comparator shared by the runner and the artifact
    validator: 'contains' is a substring match, otherwise exact equality
    against 'expect'. An invalid 'contains' declaration can never match —
    verify_shape_error reports it as a declaration error upstream."""
    if "contains" in mverify:
        contains = mverify["contains"]
        return isinstance(contains, str) and bool(contains) and contains in output
    return output == mverify.get("expect")


def run_verify_check(anchor, verify, database=None):
    """Execute one verify SELECT against the anchor. Without 'poll' this is
    the historical single read; with poll the read repeats at
    'interval_sec' until the comparator matches or 'attempts' is
    exhausted. Every attempt is preserved in 'observations' — an error's
    identity is never erased by a later observation. rc=0 without a match
    keeps waiting within budget; a nonzero rc, an execution exception or
    a per-query timeout is terminal and fails immediately. An exhausted
    poll is timeout_undetermined evidence — the record carries the last
    observation, the full history and the timeout marker, never a
    fabricated match. Returns (record, ok, timed_out)."""
    shape_error = verify_shape_error(verify)
    if shape_error:
        return ({"assert": verify["assert"], "sql": verify["sql"],
                 "rc": 1, "output": "",
                 "stderr": f"invalid verify declaration: {shape_error}",
                 "error": True, "error_kind": "declaration"},
                False, False)
    poll = verify.get("poll") or {}
    attempts = max(1, int(poll.get("attempts") or 1))
    interval = float(poll.get("interval_sec") or 0)
    observations = []
    for n in range(attempts):
        try:
            vrc, vout, verr = db_exec(
                anchor, verify["sql"],
                database=database if verify.get("use_database") else None,
                silent=True)
            obs = {"n": n + 1, "rc": vrc,
                   "output": vout.strip(), "stderr": verr.strip()}
        except subprocess.TimeoutExpired as exc:
            obs = {"n": n + 1, "rc": None, "output": "",
                   "stderr": f"query timeout after {exc.timeout}s",
                   "query_timeout": True}
        observations.append(obs)
        if obs["rc"] != 0:
            record = {"assert": verify["assert"], "sql": verify["sql"],
                      "rc": obs["rc"], "output": obs["output"],
                      "stderr": obs["stderr"], "error": True}
            if "query_timeout" in obs:
                record["query_timeout"] = True
            if poll:
                record["attempts"] = n + 1
                record["observations"] = list(observations)
            return record, False, False
        if verify_output_matches(verify, obs["output"]):
            record = {"assert": verify["assert"], "sql": verify["sql"],
                      "rc": 0, "output": obs["output"], "stderr": obs["stderr"]}
            if poll:
                record["attempts"] = n + 1
                record["observations"] = list(observations)
            return record, True, False
        if n + 1 < attempts:
            time.sleep(interval)
    last = dict(observations[-1])
    last.pop("n", None)
    if poll:
        last.update({"attempts": attempts, "timeout": True,
                     "observations": observations})
    last.update({"assert": verify["assert"], "sql": verify["sql"]})
    return last, False, bool(poll)


def _verify_marker_failures(failures, case_id, label, mverify, verify):
    """The validator-side contract every verify record site shares: an
    invalid 'contains' declaration, a timeout marker, an execution-error
    marker, or a forged/incomplete poll history is never a pass —
    regardless of what the recorded output happens to equal. Called as a
    sibling of each site's output comparator so a matching output can
    never launder an undetermined or errored observation."""
    assert_name = mverify.get("assert", "?")
    shape_error = verify_shape_error(mverify)
    if shape_error:
        failures.append(
            f"case {case_id}: {label} {assert_name} invalid verify "
            f"declaration: {shape_error}")
    if verify.get("timeout"):
        failures.append(
            f"case {case_id}: {label} {assert_name} marked timeout — "
            "undetermined evidence is never a pass")
    if verify.get("error"):
        failures.append(
            f"case {case_id}: {label} {assert_name} recorded an "
            "execution error — never a pass")
    if "poll" not in mverify and "observations" not in verify:
        return
    obs = verify.get("observations")
    if not isinstance(obs, list) or not obs:
        failures.append(
            f"case {case_id}: {label} {assert_name} missing poll "
            "history — a matching summary cannot fabricate the attempts")
        return
    cap = (mverify.get("poll") or {}).get("attempts") or 1
    if len(obs) > int(cap):
        failures.append(
            f"case {case_id}: {label} {assert_name} poll history "
            f"{len(obs)} attempts exceeds declared cap {cap}")
    for i, attempt in enumerate(obs):
        n = attempt.get("n")
        if type(n) is not int or n != i + 1:
            failures.append(
                f"case {case_id}: {label} {assert_name} poll history "
                f"sequence break at position {i + 1} — observations "
                "must be numbered 1..n contiguously")
            break
    for i, attempt in enumerate(obs[:-1]):
        if attempt.get("rc") != 0:
            failures.append(
                f"case {case_id}: {label} {assert_name} poll history "
                "continues after an execution error — a later match "
                "cannot launder it")
            break
    for i, attempt in enumerate(obs[:-1]):
        if (attempt.get("rc") == 0 and not attempt.get("error")
                and not attempt.get("query_timeout")
                and verify_output_matches(mverify, attempt.get("output") or "")):
            failures.append(
                f"case {case_id}: {label} {assert_name} poll history "
                "continues after a matched observation — the runner "
                "stops at the first match")
            break
    last = obs[-1]
    if (last.get("rc") != verify.get("rc")
            or last.get("output") != verify.get("output")):
        failures.append(
            f"case {case_id}: {label} {assert_name} summary "
            "inconsistent with its last observation")


def database_error_class(anchor, output):
    if not isinstance(output, str):
        return ""
    match = re.search(anchor.get("error_class_pattern", r"ERROR\s+(\d+)"), output)
    return match.group(1) if match else ""


def ddl_step_expectations(manifest):
    steps = []
    for step in manifest["ddl_steps"]:
        expected = {"name": step["name"], "rc": step["expect_rc"], "verify": step["verify"]}
        if "error_class" in step:
            expected["error_class"] = step["error_class"]
        steps.append(expected)
    return {"steps": steps}


def execute_ddl_case(manifest, anchor_key):
    anchor = manifest["anchors"][anchor_key]
    case_id = f"{manifest['task_id']}.db.{anchor_key}.ddl"
    case = {
        "case_id": case_id,
        "kind": "db_ddl",
        "anchor": anchor_key,
        "input_sql": [s["sql"] for s in manifest["ddl_steps"]],
        "expected": ddl_step_expectations(manifest),
        "actual": {"steps": [], "database": {}},
        "assertions": [],
        "status": "pass",
    }
    database = {
        "product": anchor["product"],
        "image": anchor["image"],
        "image_digest": image_digest(anchor["image"]),
        "container": anchor["container"],
        "reachable": False,
        "version": "",
    }
    rc, out, err = db_exec(anchor, "SELECT VERSION()")
    database["reachable"] = rc == 0
    database["version"] = out.strip()
    case["actual"]["database"] = database
    ok = rc == 0 and anchor["version_contains"] in database["version"]
    case["assertions"].append({
        "name": "database reachable with expected version",
        "ok": ok,
        "detail": f"SELECT VERSION() rc={rc} version={database['version']!r} expected_contains={anchor['version_contains']!r}",
    })
    if not database["reachable"]:
        case["status"] = "fail"
        return case

    if anchor.get("needs_database_create"):
        rc, out, err = db_exec(anchor, f"CREATE DATABASE IF NOT EXISTS {anchor['database']}")
        case["assertions"].append({
            "name": "fixture database created",
            "ok": rc == 0,
            "detail": f"CREATE DATABASE rc={rc} stderr={err.strip()!r}",
        })

    for step in manifest["ddl_steps"]:
        step_actual = {"name": step["name"], "sql": step["sql"], "verify": []}
        rc, out, err = db_exec(anchor, step["sql"], database=anchor["database"], silent=False)
        step_actual["rc"] = rc
        step_actual["stdout"] = out.strip()
        step_actual["stderr"] = err.strip()
        case["assertions"].append({
            "name": f"{step['name']} return code",
            "ok": rc == step["expect_rc"],
            "detail": f"rc={rc} expected={step['expect_rc']} stderr={err.strip()!r}",
        })
        if "error_class" in step:
            observed = database_error_class(anchor, err)
            case["assertions"].append({
                "name": f"{step['name']} error class",
                "ok": rc != 0 and observed == step["error_class"],
                "detail": f"error_class={observed!r} expected={step['error_class']!r}",
            })
        for verify in step["verify"]:
            vrec, vok, vtimeout = run_verify_check(anchor, verify)
            step_actual["verify"].append(vrec)
            assertion = {
                "name": f"{step['name']}: {verify['assert']}",
                "ok": vok,
                "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(verify)}",
            }
            if vtimeout:
                assertion["timeout"] = True
            if vrec.get("error"):
                assertion["error"] = True
            case["assertions"].append(assertion)
        case["actual"]["steps"].append(step_actual)

    if not all(a["ok"] for a in case["assertions"]):
        case["status"] = "fail"
    return case


def execute_negative_case(manifest, anchor_key):
    anchor = manifest["anchors"][anchor_key]
    negative = manifest["syntax_negative"]
    post_state = negative.get("post_state_check") or {}
    case_id = f"{manifest['task_id']}.db.{anchor_key}.syntax_negative"
    case = {
        "case_id": case_id,
        "kind": "db_syntax_negative",
        "anchor": anchor_key,
        "input_sql": negative["sql"],
        "expected": negative["expect"],
        "actual": {},
        "assertions": [],
        "status": "pass",
    }
    database = anchor["database"]
    # Issue #81 R2: prove the fixture object does not exist before the broken
    # statement and still does not exist after it, so the syntax error cannot
    # hide a partial side effect.
    if post_state:
        query = post_state["sql"]
        pre_rc, pre_out, pre_err = db_exec(anchor, query, database=database)
        case["actual"]["pre_query"] = {
            "sql": query,
            "argv": db_exec_argv(anchor, query, database=database),
            "rc": pre_rc,
            "stdout": pre_out.strip(),
            "stderr": pre_err.strip(),
        }
    case["actual"]["argv"] = db_exec_argv(anchor, negative["sql"], database=database, silent=False)
    rc, out, err = db_exec(anchor, negative["sql"], database=database, silent=False)
    combined = (out + err).strip()
    # mysql reports `ERROR <errno>`; psql with VERBOSITY=verbose reports
    # `ERROR:  <sqlstate>:  <message>`. The anchor declares which shape its
    # client emits so the class is extracted, never assumed.
    error_class = database_error_class(anchor, combined)
    case["actual"].update({"rc": rc, "stdout": out.strip(), "stderr": err.strip(), "error_class": error_class})
    case["assertions"].append({
        "name": "nonzero syntax failure",
        "ok": rc != 0,
        "detail": f"rc={rc}",
    })
    case["assertions"].append({
        "name": "expected error class",
        "ok": error_class == negative["expect"]["error_class"],
        "detail": f"error_class={error_class!r} expected={negative['expect']['error_class']!r}",
    })
    leaked = [m for m in negative["expect"]["forbidden_markers"] if m in combined]
    case["assertions"].append({
        "name": "no permission/connection/object-conflict markers",
        "ok": not leaked,
        "detail": f"forbidden markers found: {leaked!r}",
    })
    if post_state:
        query = post_state["sql"]
        post_rc, post_out, post_err = db_exec(anchor, query, database=database)
        case["actual"]["post_query"] = {
            "sql": query,
            "argv": db_exec_argv(anchor, query, database=database),
            "rc": post_rc,
            "stdout": post_out.strip(),
            "stderr": post_err.strip(),
        }
        want = str(post_state["expect"])
        for label, qrc, qout in (("pre_query", pre_rc, pre_out), ("post_query", post_rc, post_out)):
            case["assertions"].append({
                "name": f"{label}: object absent",
                "ok": qrc == 0 and qout.strip() == want,
                "detail": f"rc={qrc} output={qout.strip()!r} expected={want!r}",
            })
    if not all(a["ok"] for a in case["assertions"]):
        case["status"] = "fail"
    return case


def cli_case_specs(manifest):
    """Normalize the CLI audit cases a manifest declares. `cli_audit` keeps the
    original one-spec-many-dialects shape; `cli_cases` declares named cases with
    per-case dialect, SQL, extra CLI args, and expectations (issue #82)."""
    if "cli_cases" in manifest:
        return manifest["cli_cases"]
    spec = manifest["cli_audit"]
    return [
        {"id": dialect, "dialect": dialect, "sql": spec["sql"], "expect": spec["expect"]}
        for dialect in spec["dialects"]
    ]


def rule_summary_int_count(parsed, key):
    """Read one rule_summary counter as a strict JSON integer. A missing key,
    a non-object summary, or a non-integer value (bool/float/string/null)
    reads as absent rather than crashing on .get or laundering through
    == coercion (True == 1, 1.0 == 1 in Python)."""
    if not isinstance(parsed, dict):
        return None
    summary = parsed.get("rule_summary")
    if not isinstance(summary, dict):
        return None
    value = summary.get(key)
    return value if type(value) is int else None


def cli_case_expect_checks(parsed, rc, expect):
    """Assertion rows for one executed CLI case. Required keys are always
    checked; optional keys are checked only when the manifest declares them."""
    statements = (parsed or {}).get("statements") or []
    findings = sum(len(s.get("findings", [])) for s in statements) + len((parsed or {}).get("global_findings") or [])
    diagnostics = (parsed or {}).get("diagnostics") or []
    unsupported = (parsed or {}).get("unsupported") or []
    # evidence_gaps live per statement; the flat list pairs each gap with its
    # owning statement index so entry assertions can pin attribution.
    all_gaps = [
        (i, g)
        for i, s in enumerate(statements)
        for g in (s.get("evidence_gaps") or [])
    ]
    all_findings = [
        f for s in statements for f in (s.get("findings") or [])
    ] + list((parsed or {}).get("global_findings") or [])
    checks = [
        ("exit code", parsed is not None and rc == expect["exit"], f"rc={rc} expected={expect['exit']}"),
        ("verdict", parsed is not None and parsed.get("verdict") == expect["verdict"], f"verdict={parsed.get('verdict') if parsed else None!r}"),
        ("top-level statements", parsed is not None and len(statements) == expect["statements"], f"statements={len(statements)} expected={expect['statements']}"),
        ("finding count", parsed is not None and findings == expect["findings"], f"findings={findings}"),
        ("diagnostics count", parsed is not None and len(diagnostics) == expect["diagnostics"], f"diagnostics={diagnostics!r}"),
        ("unsupported count", parsed is not None and len(unsupported) == expect["unsupported"], f"unsupported={unsupported!r}"),
    ]
    if "diagnostic_entries" in expect:
        fields = ("line", "column", "classification", "audited", "dialect", "guidance_code")
        observed = [{key: entry.get(key) for key in fields} if isinstance(entry, dict) else None
                    for entry in diagnostics]
        wanted = expect["diagnostic_entries"]
        checks.append(("ordered diagnostic entries",
                       parsed is not None and json.dumps(observed, sort_keys=True) == json.dumps(wanted, sort_keys=True),
                       f"diagnostics={observed!r} expected={wanted!r}"))
    if "rule_summary_loaded" in expect:
        got = rule_summary_int_count(parsed, "loaded")
        checks.append(("loaded rule count", got == expect["rule_summary_loaded"], f"loaded={got!r}"))
    if "rule_summary_applicable" in expect:
        got = rule_summary_int_count(parsed, "applicable")
        checks.append(("applicable rule count", got == expect["rule_summary_applicable"], f"applicable={got!r}"))
    if "statement_indices" in expect:
        got = [s.get("index", 0) for s in statements]
        checks.append(("statement indices", got == expect["statement_indices"], f"indices={got!r}"))
        owned = not ((parsed or {}).get("global_findings") or []) and all(
            f.get("statement_index", 0) == i
            for i, statement in enumerate(statements) for f in statement.get("findings", []))
        checks.append(("finding statement ownership", owned, "findings must belong to their enclosing statement"))
    if "coverage" in expect:
        got = (parsed or {}).get("coverage", {}).get("status")
        checks.append(("aggregate coverage", parsed is not None and got == expect["coverage"], f"coverage={got!r}"))
    if "statement_coverage" in expect:
        got = [s.get("coverage", {}).get("status") for s in statements]
        checks.append(("per-statement coverage", parsed is not None and got == expect["statement_coverage"], f"statement_coverage={got!r}"))
    if "unsupported_features" in expect:
        got = sorted(u.get("feature") for u in unsupported)
        want = sorted(expect["unsupported_features"])
        checks.append(("unsupported features", parsed is not None and got == want, f"features={got!r} expected={want!r}"))
    if "unsupported_entries" in expect:
        # index carries omitempty, so a zero statement index is absent in JSON.
        got = sorted((u.get("index", 0), u.get("feature"), u.get("reason")) for u in unsupported)
        want = sorted((e.get("index", 0), e.get("feature"), e.get("reason")) for e in expect["unsupported_entries"])
        checks.append(("unsupported entries", parsed is not None and got == want, f"entries={got!r} expected={want!r}"))
        # Entries may additionally pin "metadata": each pinned expectation
        # consumes one actual entry sharing its (index, feature, reason) tuple
        # and carrying exactly that bounded metadata map. Repeated tuples are
        # legal — two indexes on one table can emit two expr entries — so
        # matching is one-to-one rather than uniqueness-based.
        consumed = set()
        for e in expect["unsupported_entries"]:
            if "metadata" not in e:
                continue
            key = (e.get("index", 0), e.get("feature"), e.get("reason"))
            found = False
            for i, u in enumerate(unsupported):
                if i in consumed:
                    continue
                if (u.get("index", 0), u.get("feature"), u.get("reason")) == key and u.get("metadata") == e["metadata"]:
                    consumed.add(i)
                    found = True
                    break
            checks.append((
                f"unsupported metadata {key}",
                parsed is not None and found,
                f"entries={[u for u in unsupported if (u.get('index', 0), u.get('feature'), u.get('reason')) == key]!r} expected_metadata={e['metadata']!r}",
            ))
    if "statement_sql" in expect:
        got = [s.get("raw_sql") for s in statements]
        checks.append(("statement raw SQL identity", parsed is not None and got == expect["statement_sql"], f"raw_sql={got!r} expected={expect['statement_sql']!r}"))
    # Every unsupported entry carries the original statement SQL under the
    # current public contract; when either side records it, the two must
    # agree at the entry's statement index. The index itself must reference a
    # retained statement — out-of-range indices are invalid even when both
    # text fields are omitted. Synthetic artifacts that omit both fields on a
    # valid index skip this check. Routine/trigger-body member entries
    # are the one relaxation: their sql is the verbatim member slice, not
    # the whole statement, so it must appear inside the owning statement's
    # raw_sql — and only when metadata marks routine or trigger member
    # origin.
    for u in unsupported:
        idx = u.get("index", 0)
        in_range = isinstance(idx, int) and not isinstance(idx, bool) and 0 <= idx < len(statements)
        if not in_range:
            checks.append((
                f"unsupported sql identity index={idx!r}",
                False,
                f"index out of range for {len(statements)} statements",
            ))
            continue
        bound = statements[idx].get("raw_sql")
        if u.get("sql") is None and bound is None:
            continue
        sql_ok = u.get("sql") == bound
        if not sql_ok and isinstance(bound, str) and isinstance(u.get("sql"), str):
            meta = u.get("metadata") or {}
            routine_member = meta.get("routine") is not None and meta.get("routine_member") is not None
            trigger_member = meta.get("trigger") is not None and meta.get("trigger_member") is not None
            if routine_member or trigger_member:
                sql_ok = u["sql"] in bound
        checks.append((
            f"unsupported sql identity index={idx}",
            parsed is not None and sql_ok,
            f"sql={u.get('sql')!r} expected={bound!r}",
        ))
    if "evidence_gaps" in expect:
        checks.append(("evidence gap count", len(all_gaps) == expect["evidence_gaps"], f"gaps={len(all_gaps)}"))
    if "evidence_gap_entries" in expect:
        got = sorted((i, g.get("rule_id"), g.get("reason_code")) for i, g in all_gaps)
        want = sorted((e.get("index", 0), e.get("rule_id"), e.get("reason_code")) for e in expect["evidence_gap_entries"])
        checks.append(("evidence gap entries", got == want, f"gaps={got!r} expected={want!r}"))
        # required_facts pins consume actual entries one-to-one, like the
        # unsupported metadata pins: order and content must match exactly.
        consumed = set()
        for e in expect["evidence_gap_entries"]:
            if "required_facts" not in e:
                continue
            key = (e.get("index", 0), e.get("rule_id"), e.get("reason_code"))
            found = False
            for pos, (i, g) in enumerate(all_gaps):
                if pos in consumed:
                    continue
                if (i, g.get("rule_id"), g.get("reason_code")) == key and (g.get("required_facts") or []) == e["required_facts"]:
                    consumed.add(pos)
                    found = True
                    break
            checks.append((
                f"evidence gap required_facts {key}",
                parsed is not None and found,
                f"gaps={[g for _, g in all_gaps]!r} expected_facts={e['required_facts']!r}",
            ))
        # A gap smuggled into findings is a contract violation, not a variant.
        gap_ids = {e.get("rule_id") for e in expect["evidence_gap_entries"]}
        if gap_ids:
            leaked = [f for f in all_findings if f.get("rule_id") in gap_ids and f.get("reason_code")]
            checks.append(("no gap encoded as finding", not leaked, f"findings carrying gap shape={leaked!r}"))
    if "finding_entries" in expect:
        got = sorted(
            (f.get("statement_index", 0), f.get("rule_id"), f.get("level"))
            for f in all_findings
        )
        want = sorted(
            (e.get("index", 0), e.get("rule_id"), e.get("level"))
            for e in expect["finding_entries"]
        )
        checks.append(("finding entries", parsed is not None and got == want, f"findings={got!r} expected={want!r}"))
    if "finding_metadata" in expect:
        consumed = set()
        for e in expect["finding_metadata"]:
            key = (e.get("index", 0), e.get("rule_id"))
            found = False
            for pos, f in enumerate(all_findings):
                if pos in consumed:
                    continue
                meta = f.get("metadata")
                meta = meta if isinstance(meta, dict) else {}
                if (f.get("statement_index", 0), f.get("rule_id")) == key and all(meta.get(k) == v for k, v in e["metadata"].items()):
                    consumed.add(pos)
                    found = True
                    break
            checks.append((
                f"finding metadata {key}",
                parsed is not None and found,
                f"findings={[f.get('metadata') for f in all_findings]!r} expected_subset={e['metadata']!r}",
            ))
    if "finding_locations" in expect:
        for e in expect["finding_locations"]:
            idx = e.get("index", 0)
            found = any(
                f.get("statement_index", 0) == idx
                and isinstance(f.get("location"), dict)
                and f["location"].get("line") == e.get("line")
                and f["location"].get("column") == e.get("column")
                for f in all_findings
            )
            checks.append((
                f"finding location index={idx}",
                parsed is not None and found,
                f"locations={[f.get('location') for f in all_findings]!r} expected={e!r}",
            ))
    if "fail_on_triggered" in expect:
        checks.append(("fail_on_triggered", parsed is not None and parsed.get("fail_on_triggered") == expect["fail_on_triggered"], f"fail_on_triggered={parsed.get('fail_on_triggered') if parsed else None!r}"))
    if "version" in expect:
        got = (parsed or {}).get("version")
        want = expect["version"]
        checks.append((
            "version identity",
            parsed is not None and isinstance(got, dict) and all(got.get(k) == v for k, v in want.items()),
            f"version={got!r} expected={want!r}",
        ))
    if "serialized_not_contains" in expect:
        markers = expect["serialized_not_contains"]
        valid = (
            isinstance(markers, list) and bool(markers)
            and all(isinstance(marker, str) and marker for marker in markers)
            and len(markers) == len(set(markers))
        )
        checks.append(("public JSON privacy oracle", bool(valid), "requires nonempty unique string markers"))
        if valid:
            serialized = json.dumps(parsed, sort_keys=True) if parsed is not None else ""
            for index, marker in enumerate(markers):
                checks.append((
                    f"public JSON privacy marker {index}",
                    parsed is not None and json.dumps(marker)[1:-1] not in serialized,
                    "fixture-private marker must not occur in public JSON",
                ))
    return checks


def spec_target_version_raw(spec):
    """The raw --target-version token a case's extra args carry, if any."""
    args = spec.get("args") or []
    for i, token in enumerate(args):
        if token == "--target-version" and i + 1 < len(args):
            return args[i + 1]
    return None


def canonical_target_version(raw):
    """Mirror of spec.ParseTargetVersion: [v]MAJOR.MINOR.PATCH → canonical, or
    None when the input is malformed (an input error, never a silent default)."""
    if raw is None:
        return None
    match = re.match(r"^[vV]?(\d+)\.(\d+)\.(\d+)$", raw.strip())
    if not match:
        return None
    return f"{int(match[1])}.{int(match[2])}.{int(match[3])}"


def canonical_observed_version(product, banner):
    """Mirror of spec.ParseObservedVersion: a raw server banner →
    {product, version} canonical dict, honoring the TiDB compatibility marker
    (`8.0.11-TiDB-v8.5.0` → tidb/8.5.0, never the MySQL prefix)."""
    raw = (banner or "").strip()
    if not raw:
        return None
    tidb = re.search(r"-TiDB-v(\d+)\.(\d+)\.(\d+)", raw, re.IGNORECASE)
    if tidb:
        return {"product": "tidb", "version": f"{int(tidb[1])}.{int(tidb[2])}.{int(tidb[3])}"}
    match = re.match(r"^(\d+)\.(\d+)\.(\d+)", raw)
    if not match or not (product or "").strip():
        return None
    return {"product": product.strip(), "version": f"{int(match[1])}.{int(match[2])}.{int(match[3])}"}


def version_evidence_record(spec, parsed, observed_banner=None, observed_product=None):
    """The recorded version evidence for one executed case: raw target input
    plus its canonical form (or None when malformed), the raw observed banner
    plus its canonical form for online cases, and the identity the audit
    result actually emitted. Raw banners stay inside this record and are never
    projected into expectations."""
    target_raw = spec_target_version_raw(spec)
    observed_canonical = canonical_observed_version(observed_product, observed_banner)
    return {
        "target_raw": target_raw,
        "target_canonical": canonical_target_version(target_raw),
        "observed_raw": (observed_banner or "").strip() or None,
        "observed_canonical": observed_canonical,
        "resolved": (parsed or {}).get("version") if isinstance(parsed, dict) else None,
    }


def execute_cli_case(manifest, binary, policies, spec):
    case_id = f"{manifest['task_id']}.cli.{spec['id']}"
    profile_name, policy = policy_for_case(manifest, policies, spec)
    args = [
        binary, "audit",
        "--dialect", spec["dialect"],
        "--sql", spec["sql"],
        "--config", policy["path"],
        "--format", "json",
    ]
    args.extend(spec.get("args") or [])
    rc, out, err = run_cmd(args, cwd=ROOT_DIR, timeout=120, env=case_env(spec))
    case = {
        "case_id": case_id,
        "kind": "cli_audit",
        "cli_case": spec["id"],
        "dialect": spec["dialect"],
        "input_sql": spec["sql"],
        "policy_profile": profile_name,
        "policy_path": policy["path"],
        "command": args,
        "expected": spec["expect"],
        "actual": {"exit": rc, "stdout": out, "stderr": err},
        "assertions": [],
        "status": "pass",
    }
    parsed = {}
    try:
        parsed = json.loads(out)
    except json.JSONDecodeError:
        parsed = None
    case["actual"]["parsed"] = parsed
    case["actual"]["version_evidence"] = version_evidence_record(spec, parsed)
    for name, ok, detail in cli_case_expect_checks(parsed, rc, spec["expect"]):
        case["assertions"].append({"name": name, "ok": bool(ok), "detail": detail})
    if not all(a["ok"] for a in case["assertions"]):
        case["status"] = "fail"
    return case


RUN_SECRET_ENV_SENTINEL = "${DDL_GOLDEN_RUN_SECRET}"


def connect_password(conn):
    """Resolve a manifest connect credential. Literal passwords are banned:
    only the declared runtime source may supply the ephemeral value."""
    if conn.get("password_source") == "ephemeral-run-secret":
        return RUN_SECRET
    return conn.get("password")


def case_env(spec):
    """Environment for a CLI invocation. `env` entries inject fixed fixture
    values; the RUN_SECRET_ENV_SENTINEL value resolves to the per-run
    ephemeral secret so no literal credential is ever committed."""
    env = dict(os.environ)
    for key, value in (spec.get("env") or {}).items():
        value = str(value)
        if value == RUN_SECRET_ENV_SENTINEL:
            value = RUN_SECRET or ""
        env[key] = value
    return env


def metadata_case_specs(manifest):
    return manifest.get("metadata_cases") or []


# Instance facts a metadata case may pin (issue #83 T04-B): each name maps to
# the live read path the runner executes against the case's anchor, so the
# artifact records real observed values — never fabricated defaults.
INSTANCE_FACT_QUERIES = {
    "innodb_page_size": "show variables like 'innodb_page_size'",
    "innodb_large_prefix": "show variables like 'innodb_large_prefix'",
    "innodb_default_row_format": "show variables like 'innodb_default_row_format'",
    "tidb_max_index_length": "show config where Type = 'tidb' and Name = 'max-index-length'",
    # TiDB CHECK-constraint runtime arm (issue #79 T12): recorded so the
    # audit's observed flag can never masquerade as a guessed default.
    "tidb_enable_check_constraint": "show variables like 'tidb_enable_check_constraint'",
    # MySQL 8.0/8.4 GIPK knobs (issue #85 T06): recorded so a server-generated
    # invisible primary key can never masquerade as a declared PRIMARY KEY.
    "sql_require_primary_key": "show variables like 'sql_require_primary_key'",
    "sql_generate_invisible_primary_key": "show variables like 'sql_generate_invisible_primary_key'",
    "show_gipk_in_create_table_and_information_schema": "show variables like 'show_gipk_in_create_table_and_information_schema'",
    # TiDB clustered-index / layout facts (issue #102 T23): the clustered
    # mode is a session-visible global the product provider reads; the two
    # config rows are tidb-server config, reachable only through SHOW
    # CONFIG — a missing row must stay unobserved, never default-guessed.
    "tidb_enable_clustered_index": "show variables like 'tidb_enable_clustered_index'",
    "tidb_alter_primary_key": "show config where Type = 'tidb' and Name = 'alter-primary-key'",
    "tidb_split_region_max_num": "show config where Type = 'tidb' and Name = 'split-region-max-num'",
    # InnoDB tablespace-encryption prerequisite (issue #79 T25): the
    # ENCRYPTION member executes only when a keyring plugin is loaded —
    # a missing row stays unobserved so the bounded-refusal arm's
    # attribution is evidence, not a guessed default.
    "keyring_file_plugin_status": "select plugin_status from information_schema.plugins where plugin_name='keyring_file'",
}


def read_instance_fact(anchor, fact):
    """Read one live instance fact through the anchor's fixture client.
    Numeric facts return ints, on/off variables return the raw token; a failed
    or empty read returns None so an unreadable fact can never masquerade as
    an observed value."""
    query = INSTANCE_FACT_QUERIES.get(fact)
    if query is None and anchor.get("product") == "postgresql":
        # PostgreSQL facts are GUC settings read through SHOW; the `pg.`
        # prefix keys the manifest fact name to the setting name. The strict
        # charset keeps the interpolated SQL surface identifier-shaped.
        match = re.fullmatch(r"pg\.([a-zA-Z0-9_.]+)", fact or "")
        if match:
            query = f"SHOW {match.group(1)}"
    if query is None:
        return None
    rc, out, _ = db_exec(anchor, query)
    if rc != 0:
        return None
    lines = [line for line in out.strip().splitlines() if line.strip()]
    if not lines:
        return None
    raw = lines[0].split("\t")[-1].strip()
    try:
        return int(raw)
    except ValueError:
        return raw or None


def metadata_case_spec_for(manifest, case):
    case_name = case.get("cli_case") or case.get("metadata_case")
    for spec in metadata_case_specs(manifest):
        if spec.get("id") == case_name:
            return spec
    return None


def _fixture_key(step):
    """Ownership key a step binds to — multi-object cases name each
    object explicitly; the original single-table T07 steps share the
    default key unchanged."""
    return step.get("fixture_key") or "default"


DEPLOYMENT_FACT_QUERIES = {
    "mysql": {"target": "SELECT @@server_uuid", "version": "SELECT @@version"},
    "tidb": {"target": "SELECT @@server_uuid", "version": "SELECT @@version"},
    # PostgreSQL has no @@server_uuid; pg_control_system().system_identifier
    # is the cluster's immutable initdb identity, serving the same
    # provenance-binding role for deployment-evidence targets.
    "postgresql": {"target": "SELECT system_identifier::text FROM pg_control_system()",
                   "version": "SELECT version()"},
}


def capture_deployment_evidence(anchor, spec):
    """Probe the live anchor for the target-bound deployment facts a
    --deployment-evidence-file case needs (T24/#103): the file must carry the
    container's CURRENT server_uuid — a committed copy is provenance only,
    never a reusable credential — so the runner regenerates it per run.
    Facts: target=@@server_uuid, version=@@version, host_vcpus=nproc inside
    the container, priority_capable=CAP_SYS_NICE(bit 23) in /proc/1 CapEff,
    product/source from the manifest declaration."""
    container = anchor["container"]
    probes = []
    queries = DEPLOYMENT_FACT_QUERIES.get(anchor.get("product"))
    if queries is None:
        return None, [{"name": "product_facts", "rc": 1,
                       "stdout": "", "stderr": f"no deployment fact queries for product {anchor.get('product')!r}"}]

    def probe(name, argv=None, sql=None):
        if sql is not None:
            rc, out, err = db_exec(anchor, sql, database=anchor["database"], silent=False)
            probes.append({"name": name, "sql": sql, "rc": rc, "stdout": out.strip(), "stderr": err.strip()})
        else:
            rc, out, err = run_cmd(["docker", "exec", container, *argv])
            probes.append({"name": name, "argv": argv, "rc": rc, "stdout": out.strip(), "stderr": err.strip()})
        value = out.strip().rsplit("\n", 1)[-1].strip() if sql is not None else out.strip()
        return rc, value

    uuid_rc, server_uuid = probe("server_uuid", sql=queries["target"])
    ver_rc, version = probe("version", sql=queries["version"])
    nproc_rc, nproc = probe("host_vcpus", argv=["nproc"])
    cap_rc, capline = probe("priority_caps", argv=["sh", "-c", "grep CapEff /proc/1/status"])
    if any(rc != 0 for rc in (uuid_rc, ver_rc, nproc_rc, cap_rc)):
        return None, probes
    try:
        host_vcpus = int(nproc)
        cap_eff = int(capline.rsplit("\t", 1)[-1].strip(), 16)
    except (ValueError, IndexError):
        return None, probes
    evidence = {
        "host_vcpus": host_vcpus,
        "priority_capable": bool(cap_eff & (1 << 23)),  # CAP_SYS_NICE
        "product": anchor["product"],
        "source": spec["source"],
        "target": server_uuid,
        "version": version,
    }
    path = ROOT_DIR / spec["path"]
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8") as handle:
        json.dump(evidence, handle, indent=2, sort_keys=True)
        handle.write("\n")
    probes.append({"name": "evidence_file", "path": spec["path"], "rc": 0,
                   "stdout": "written", "stderr": ""})
    return evidence, probes


def execute_metadata_case(manifest, anchor_key, binary, policies, spec):
    fixture_spec = spec.get("fixture") or {}
    if manifest.get("task_id") != "T07" and not fixture_spec:
        return _execute_metadata_case(manifest, anchor_key, binary, policies, spec)
    task_id = manifest.get("task_id") or "?"
    fixture = {"created": set(), "absent": set(), "case": None}
    try:
        return _execute_metadata_case(manifest, anchor_key, binary, policies, spec, fixture=fixture)
    except Exception as error:
        case = fixture["case"]
        if case is None:
            raise
        case["actual"]["fixture_error"] = {"type": type(error).__name__, "message": str(error)}
        case["assertions"].append({"name": f"{task_id} fixture primary error", "ok": False, "detail": type(error).__name__})
        case["status"] = "fail"
        return case
    finally:
        if fixture["created"]:
            case = fixture["case"]
            anchor = manifest["anchors"][anchor_key]
            if fixture_spec:
                # Descriptor cleanup: run each entry only for an
                # identity this run still provably owns; the entry's own
                # verify proves the post-state rather than the drop rc.
                cleanup = {}
                cleanup_ok = True
                for entry in fixture_spec.get("cleanup") or []:
                    key = entry.get("fixture_key") or "default"
                    if key not in fixture["created"]:
                        cleanup[entry["name"]] = {"skipped": f"unowned identity {key!r} preserved"}
                        continue
                    depends_on = entry.get("depends_on")
                    if depends_on and not (cleanup.get(depends_on) or {}).get("ok"):
                        cleanup[entry["name"]] = {"skipped": f"dependency {depends_on!r} unsatisfied — residual {key!r} preserved"}
                        cleanup_ok = False
                        continue
                    record = {"sql": entry["sql"]}
                    try:
                        rc, out, err = db_exec(anchor, entry["sql"], database=anchor["database"])
                        record.update({"rc": rc, "stdout": out, "stderr": err})
                    except Exception as error:
                        record.update({"exception_type": type(error).__name__, "exception_message": str(error)})
                    entry_ok = False
                    if entry.get("verify"):
                        try:
                            vrec, vok, vtimeout = run_verify_check(anchor, entry["verify"], database=anchor["database"])
                            record["verify"] = vrec
                            if vtimeout:
                                record["timeout"] = True
                        except Exception as error:
                            record["verify_exception"] = {"type": type(error).__name__, "message": str(error)}
                            vok = False
                        entry_ok = vok
                    elif type(record.get("rc")) is int:
                        entry_ok = record["rc"] == entry.get("expect_rc", 0)
                    record["ok"] = entry_ok
                    cleanup_ok = cleanup_ok and entry_ok
                    cleanup[entry["name"]] = record
                case["actual"]["owned_cleanup"] = cleanup
                case["assertions"].append({"name": f"{task_id} owned fallback cleanup", "ok": cleanup_ok,
                                           "detail": "fixture cleanup verifies owned identities removed"})
                if not cleanup_ok:
                    case["status"] = "fail"
            else:
                cleanup = {}
                for name, sql in (("drop", "DROP TABLE t;"), ("count", "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='golden' AND table_name='t'")):
                    try:
                        rc, out, err = db_exec(anchor, sql, database=anchor["database"])
                        cleanup[name] = {"sql": sql, "rc": rc, "stdout": out, "stderr": err}
                    except Exception as error:
                        cleanup[name] = {"sql": sql, "exception_type": type(error).__name__, "exception_message": str(error)}
                case["actual"]["owned_cleanup"] = cleanup
                ok = type(cleanup["drop"].get("rc")) is int and cleanup["drop"]["rc"] == 0 and type(cleanup["count"].get("rc")) is int and cleanup["count"]["rc"] == 0 and cleanup["count"].get("stdout", "").strip() == "0"
                case["assertions"].append({"name": "T07 owned fallback cleanup", "ok": ok, "detail": "owned table DROP and final COUNT"})
                if not ok:
                    case["status"] = "fail"


def _execute_metadata_case(manifest, anchor_key, binary, policies, spec, fixture=None):
    """Run the freshly built CLI audit against a live anchor database: fixture
    setup and teardown stay test-driven, the audit only reads metadata, and
    post_verify steps prove the audited object was not mutated."""
    anchor = manifest["anchors"][anchor_key]
    task_id = manifest.get("task_id") or "?"
    case_id = f"{manifest['task_id']}.meta.{spec['id']}"
    profile_name, policy = policy_for_case(manifest, policies, spec)
    conn = spec["connect"]
    case = {
        "case_id": case_id,
        "kind": "cli_metadata",
        "cli_case": spec["id"],
        "anchor": anchor_key,
        "dialect": spec["dialect"],
        "input_sql": spec["sql"],
        "policy_profile": profile_name,
        "policy_path": policy["path"],
        "connect": {k: v for k, v in conn.items() if k != "password"},
        "expected": spec["expect"],
        "actual": {"database": {}, "setup": [], "post_verify": [], "execute": [], "structure": [], "teardown": []},
        "assertions": [],
        "status": "pass",
    }
    if fixture is not None:
        fixture["case"] = case

    database = {
        "product": anchor["product"],
        "image": anchor["image"],
        "image_digest": image_digest(anchor["image"]),
        "container": anchor["container"],
        "reachable": False,
        "version": "",
    }
    rc, out, _ = db_exec(anchor, "SELECT VERSION()")
    database["reachable"] = rc == 0
    database["version"] = out.strip()
    case["actual"]["database"] = database
    case["assertions"].append({
        "name": "database reachable with expected version",
        "ok": rc == 0 and anchor["version_contains"] in database["version"],
        "detail": f"SELECT VERSION() rc={rc} version={database['version']!r} expected_contains={anchor['version_contains']!r}",
    })
    if not database["reachable"] or fixture is not None and (type(rc) is not int or anchor["version_contains"] not in database["version"]):
        case["status"] = "fail"
        return case

    for step in spec.get("setup") or []:
        if step.get("deployment_evidence"):
            ev, probes = capture_deployment_evidence(anchor, step["deployment_evidence"])
            record = {"name": step["name"],
                      "deployment_evidence": step["deployment_evidence"].get("path"),
                      "facts": ev, "probes": probes}
            case["actual"]["setup"].append(record)
            ok = ev is not None and all(p["rc"] == 0 for p in probes)
            case["assertions"].append({
                "name": f"setup {step['name']} deployment evidence capture",
                "ok": ok,
                "detail": f"probes={probes!r} facts={ev!r}"})
            if not ok:
                case["status"] = "fail"
                return case
            continue
        if fixture is not None and step.get("creates_fixture") and _fixture_key(step) not in fixture["absent"]:
            case["assertions"].append({"name": f"{task_id} prior fixture absence required", "ok": False, "detail": f"no successful absence proof for {_fixture_key(step)!r}"})
            case["status"] = "fail"
            return case
        src, sout, serr = db_exec(anchor, step["sql"], database=anchor["database"], silent=False)
        if fixture is not None and step.get("creates_fixture") and type(src) is int and src == 0:
            fixture["created"].add(_fixture_key(step))
        step_ok = type(src) is int and src == step.get("expect_rc", 0)
        record = {"name": step["name"], "sql": step["sql"], "rc": src, "stdout": sout.strip(), "stderr": serr.strip()}
        case["actual"]["setup"].append(record)
        case["assertions"].append({
            "name": f"setup {step['name']} return code",
            "ok": src == step.get("expect_rc", 0),
            "detail": f"rc={src} expected={step.get('expect_rc', 0)} stderr={serr.strip()!r}",
        })
        for verify in step.get("verify") or []:
            vrec, vok, vtimeout = run_verify_check(anchor, verify, database=anchor["database"])
            record.setdefault("verify", []).append(vrec)
            assertion = {
                "name": f"setup {step['name']}: {verify['assert']}",
                "ok": vok,
                "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(verify)}",
            }
            if vtimeout:
                assertion["timeout"] = True
            if vrec.get("error"):
                assertion["error"] = True
            case["assertions"].append(assertion)
            step_ok = step_ok and vok
        if fixture is not None and step.get("requires_absence") and step_ok:
            fixture["absent"].add(_fixture_key(step))
        if not step_ok:
            case["status"] = "fail"
            return case

    args = [
        binary, "audit",
        "--dialect", spec["dialect"],
        "--sql", spec["sql"],
        "--config", policy["path"],
        "--format", "json",
        "--host", conn["host"],
        "--port", str(conn["port"]),
        "--user", conn["user"],
    ]
    if conn.get("database"):
        # PostgreSQL keeps database and schema distinct; mysql/tidb use
        # --schema alone so existing manifests stay byte-identical.
        args += ["--database", conn["database"]]
    if conn.get("password_env"):
        args += ["--password-env", conn["password_env"]]
    if conn.get("password_file"):
        args += ["--password-file", conn["password_file"]]
    if conn.get("schema"):
        args += ["--schema", conn["schema"]]
    args.extend(spec.get("args") or [])
    env = case_env(spec)
    conn_password = connect_password(conn)
    if conn.get("password_env") and conn_password is not None:
        env[conn["password_env"]] = str(conn_password)
    rc, out, err = run_cmd(args, cwd=ROOT_DIR, timeout=180, env=env)
    case["command"] = args
    case["actual"].update({"exit": rc, "stdout": out, "stderr": err})
    parsed = {}
    try:
        parsed = json.loads(out)
    except json.JSONDecodeError:
        parsed = None
    case["actual"]["parsed"] = parsed
    case["actual"]["version_evidence"] = version_evidence_record(
        spec, parsed, observed_banner=database.get("version"), observed_product=anchor["product"],
    )
    declared_facts = (spec.get("expect") or {}).get("instance_facts")
    if declared_facts is not None:
        observed_facts = {}
        for fact_name, want in declared_facts.items():
            observed_facts[fact_name] = read_instance_fact(anchor, fact_name)
            case["assertions"].append({
                "name": f"instance fact {fact_name}",
                "ok": observed_facts[fact_name] == want,
                "detail": f"{fact_name}={observed_facts[fact_name]!r} expected={want!r}",
            })
        case["actual"]["instance_facts"] = observed_facts
    for name, ok, detail in cli_case_expect_checks(parsed, rc, spec["expect"]):
        case["assertions"].append({"name": name, "ok": bool(ok), "detail": detail})

    for check in spec.get("post_verify") or []:
        vrec, vok, vtimeout = run_verify_check(anchor, check, database=anchor["database"])
        case["actual"]["post_verify"].append(vrec)
        assertion = {
            "name": f"post-verify {check['assert']}",
            "ok": vok,
            "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(check)}",
        }
        if vtimeout:
            assertion["timeout"] = True
        if vrec.get("error"):
            assertion["error"] = True
        case["assertions"].append(assertion)

    # The test driver applies the audited statements itself, statement by
    # statement — the product only ever reads; the fixture must prove the
    # audited SQL actually works on this anchor (issue #84 T05 oracle).
    for step in spec.get("execute") or []:
        move = step.get("moves_fixture") or {}
        if fixture is not None and move and move.get("from") not in fixture["created"]:
            case["assertions"].append({"name": f"{task_id} rename requires current fixture ownership", "ok": False,
                                       "detail": f"unowned identity {move.get('from')!r} preserved"})
            case["status"] = "fail"
            return case
        if fixture is not None and step.get("creates_fixture") and _fixture_key(step) not in fixture["absent"]:
            case["assertions"].append({"name": f"{task_id} driver prior absence required", "ok": False, "detail": f"no successful absence proof for {_fixture_key(step)!r}"})
            case["status"] = "fail"
            return case
        if fixture is not None and step.get("drops_fixture") and _fixture_key(step) not in fixture["created"]:
            case["assertions"].append({"name": f"{task_id} drop requires current fixture ownership", "ok": False, "detail": f"unowned identity {_fixture_key(step)!r} preserved"})
            case["status"] = "fail"
            return case
        via_stdin = step.get("via") == "stdin"
        erc, eout, eerr = db_exec(anchor, step["sql"], database=anchor["database"], silent=False, via_stdin=via_stdin)
        if fixture is not None and step.get("creates_fixture") and type(erc) is int and erc == 0:
            fixture["created"].add(_fixture_key(step))
        if fixture is not None and step.get("drops_fixture") and type(erc) is int and erc == 0:
            fixture["created"].discard(_fixture_key(step))
        if fixture is not None and step.get("moves_fixture") and type(erc) is int and erc == 0:
            move = step["moves_fixture"]
            if move.get("from") in fixture["created"]:
                fixture["created"].discard(move["from"])
                fixture["created"].add(move["to"])
        step_ok = type(erc) is int and erc == step.get("expect_rc", 0)
        record = {"name": step["name"], "sql": step["sql"], "rc": erc, "stdout": eout.strip(), "stderr": eerr.strip()}
        if via_stdin:
            record["via"] = "stdin"
        case["actual"]["execute"].append(record)
        case["assertions"].append({
            "name": f"execute {step['name']} return code",
            "ok": erc == step.get("expect_rc", 0),
            "detail": f"rc={erc} expected={step.get('expect_rc', 0)} stderr={eerr.strip()!r}",
        })
        for marker in step.get("stderr_contains") or []:
            case["assertions"].append({"name": f"execute {step['name']} stderr marker",
                                       "ok": marker in eerr, "detail": marker})
        for marker in step.get("stdout_contains") or []:
            case["assertions"].append({"name": f"execute {step['name']} stdout marker",
                                       "ok": marker in eout, "detail": marker})
        if "expect_stdout" in step:
            case["assertions"].append({
                "name": f"execute {step['name']} stdout exact",
                "ok": eout.strip() == step["expect_stdout"],
                "detail": f"stdout={eout.strip()!r} expected={step['expect_stdout']!r}",
            })
        for verify in step.get("verify") or []:
            vrec, vok, vtimeout = run_verify_check(anchor, verify, database=anchor["database"])
            record.setdefault("verify", []).append(vrec)
            assertion = {
                "name": f"execute {step['name']}: {verify['assert']}",
                "ok": vok,
                "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(verify)}",
            }
            if vtimeout:
                assertion["timeout"] = True
            if vrec.get("error"):
                assertion["error"] = True
            case["assertions"].append(assertion)
            step_ok = step_ok and vok
        if fixture is not None and not step_ok:
            case["status"] = "fail"
            return case

    # Structure oracle: after the driver applies the audited statements the
    # resulting schema must match the frozen expectation exactly — column
    # type, index membership/order, primary key membership/order.
    for check in spec.get("structure") or []:
        vrec, vok, vtimeout = run_verify_check(anchor, check, database=anchor["database"])
        case["actual"]["structure"].append(vrec)
        assertion = {
            "name": f"structure {check['assert']}",
            "ok": vok,
            "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(check)}",
        }
        if vtimeout:
            assertion["timeout"] = True
        if vrec.get("error"):
            assertion["error"] = True
        case["assertions"].append(assertion)

    for step in spec.get("teardown") or []:
        if fixture is not None and step.get("drops_fixture") and _fixture_key(step) not in fixture["created"]:
            case["assertions"].append({"name": f"{task_id} drop requires current fixture ownership", "ok": False, "detail": f"unowned identity {_fixture_key(step)!r} preserved"})
            case["status"] = "fail"
            return case
        trc, tout, terr = db_exec(anchor, step["sql"], database=anchor["database"], silent=False)
        if fixture is not None and step.get("drops_fixture") and type(trc) is int and trc == 0:
            fixture["created"].discard(_fixture_key(step))
        record = {"name": step["name"], "sql": step["sql"], "rc": trc, "stderr": terr.strip()}
        case["actual"]["teardown"].append(record)
        case["assertions"].append({
            "name": f"teardown {step['name']} return code",
            "ok": trc == step.get("expect_rc", 0),
            "detail": f"rc={trc} expected={step.get('expect_rc', 0)} stderr={terr.strip()!r}",
        })
        for verify in step.get("verify") or []:
            vrec, vok, vtimeout = run_verify_check(anchor, verify, database=anchor["database"])
            record.setdefault("verify", []).append(vrec)
            assertion = {
                "name": f"teardown {step['name']}: {verify['assert']}",
                "ok": vok,
                "detail": f"rc={vrec['rc']} output={vrec['output']!r} expected={_expect_repr(verify)}",
            }
            if vtimeout:
                assertion["timeout"] = True
            if vrec.get("error"):
                assertion["error"] = True
            case["assertions"].append(assertion)

    if not all(a["ok"] for a in case["assertions"]):
        case["status"] = "fail"
    return case


def error_case_specs(manifest):
    return manifest.get("error_cases") or []


def error_case_spec_for(manifest, case):
    for spec in error_case_specs(manifest):
        if spec.get("id") == (case.get("cli_case") or case.get("error_case")):
            return spec
    return None


def execute_error_case(manifest, binary, policies, spec):
    """Run a CLI invocation expected to fail before producing an audit result —
    for example a real connection refusal — asserting only the exit code and
    bounded stderr markers, never parsing stdout as a result."""
    case_id = f"{manifest['task_id']}.clierr.{spec['id']}"
    profile_name, policy = policy_for_case(manifest, policies, spec)
    args = [
        binary, "audit",
        "--dialect", spec["dialect"],
        "--sql", spec["sql"],
        "--config", policy["path"],
        "--format", "json",
    ]
    args.extend(spec.get("args") or [])
    rc, out, err = run_cmd(args, cwd=ROOT_DIR, timeout=120, env=case_env(spec))
    # Anchored error cases record the observed server banner they conflicted
    # with, so the validator can re-derive the canonical identity behind a
    # version/product mismatch instead of trusting stderr text alone.
    anchor = (manifest.get("anchors") or {}).get(spec.get("anchor") or "")
    observed_banner = None
    observed_product = None
    if anchor is not None:
        brc, bout, _ = db_exec(anchor, "SELECT VERSION()")
        if brc == 0:
            observed_banner = bout.strip()
            observed_product = anchor["product"]
    case = {
        "case_id": case_id,
        "kind": "cli_error",
        "cli_case": spec["id"],
        "dialect": spec["dialect"],
        "input_sql": spec["sql"],
        "policy_profile": profile_name,
        "policy_path": policy["path"],
        "command": args,
        "expected": spec["expect"],
        "actual": {"exit": rc, "stdout": out, "stderr": err,
                   "version_evidence": version_evidence_record(
                       spec, None, observed_banner=observed_banner, observed_product=observed_product)},
        "assertions": [],
        "status": "pass",
    }
    if anchor is not None:
        case["anchor"] = spec["anchor"]
        case["actual"]["observed_banner"] = observed_banner
        case["assertions"].append({
            "name": "observed banner evidence",
            "ok": observed_banner is not None,
            "detail": f"SELECT VERSION() on {spec['anchor']} returned {observed_banner!r}",
        })
    expect = spec["expect"]
    case["assertions"].append({
        "name": "exit code",
        "ok": rc == expect["exit"],
        "detail": f"rc={rc} expected={expect['exit']}",
    })
    for marker in expect.get("stderr_contains") or []:
        case["assertions"].append({
            "name": f"stderr contains {marker!r}",
            "ok": marker in err,
            "detail": f"stderr={err.strip()!r} marker={marker!r}",
        })
    if not all(a["ok"] for a in case["assertions"]):
        case["status"] = "fail"
    return case


def parse_generated_policy(text):
    """Explicit state machine for the restricted, deterministic policy YAML
    shape make_policies renders — stdlib-only, no third-party dependency.
    Grammar: exactly one `rules:` header as the first non-empty line; rule
    blocks only after it; per rule at most one `enabled`, one `level`, and
    one `params:` block (field order fixed: enabled/level before params);
    each params key at most once. Unknown lines, entries outside a rule
    block, duplicate headers/fields/param keys/rule IDs, and non-JSON param
    values all raise ValueError, so a hand-tampered file with different
    structure is rejected rather than silently mis-parsed."""
    rules = {}
    saw_header = False
    current = None
    in_params = False
    seen_enabled = seen_level = seen_params = False
    param_keys = set()
    for lineno, raw in enumerate(text.splitlines(), 1):
        if not raw.strip():
            continue
        if not saw_header:
            if raw == "rules:":
                saw_header = True
                continue
            raise ValueError(f"line {lineno}: first non-empty line must be 'rules:', got {raw!r}")
        m = re.match(r'^  ("(?:[^"\\]|\\.)*"):\s*$', raw)
        if m:
            current = json.loads(m.group(1))
            if current in rules:
                raise ValueError(f"line {lineno}: duplicate rule id {current!r}")
            rules[current] = {}
            in_params = False
            seen_enabled = seen_level = seen_params = False
            param_keys = set()
            continue
        if current is None:
            raise ValueError(f"line {lineno}: entry outside a rule block: {raw!r}")
        m = re.match(r'^    enabled: (true|false)\s*$', raw)
        if m:
            if in_params or seen_enabled:
                raise ValueError(f"line {lineno}: duplicate or misplaced enabled in {current!r}")
            rules[current]["enabled"] = m.group(1) == "true"
            seen_enabled = True
            continue
        m = re.match(r'^    level: (\S+)\s*$', raw)
        if m:
            if in_params or seen_level:
                raise ValueError(f"line {lineno}: duplicate or misplaced level in {current!r}")
            rules[current]["level"] = m.group(1)
            seen_level = True
            continue
        if raw == "    params:":
            if seen_params:
                raise ValueError(f"line {lineno}: duplicate params block in {current!r}")
            rules[current]["params"] = {}
            seen_params = True
            in_params = True
            continue
        m = re.match(r'^      ([^\s:]+): (.*)$', raw)
        if m and in_params:
            key = m.group(1)
            if key in param_keys:
                raise ValueError(f"line {lineno}: duplicate param key {key!r} in {current!r}")
            param_keys.add(key)
            rules[current]["params"][key] = json.loads(m.group(2))
            continue
        raise ValueError(f"line {lineno}: unrecognized policy line: {raw!r}")
    if not saw_header:
        raise ValueError("policy file has no top-level rules: map")
    return rules


def policy_semantics_failures(profile, record, path, expected_enable, catalog_ids):
    """Re-derive a generated policy's semantics from the YAML on disk and the
    live rules catalog — never from artifact fields alone. expected_enable is
    the manifest-declared enabled map for the isolated profile and {} for
    every other profile, so an emptied or re-leveled file fails even when its
    sha256 was regenerated. The file is parsed with the stdlib-only restricted
    parser matching the runner's own generated grammar."""
    failures = []
    try:
        rules = parse_generated_policy(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        failures.append(f"policy {profile}: unreadable/invalid policy YAML: {exc}")
        return failures
    if catalog_ids is not None:
        if sorted(rules.keys()) != catalog_ids:
            failures.append(f"policy {profile}: YAML rule set differs from live rules catalog")
        if record.get("catalog_rules") != len(catalog_ids):
            failures.append(f"policy {profile}: catalog_rules {record.get('catalog_rules')!r} != live catalog {len(catalog_ids)}")
    elif record.get("catalog_rules") is not None and len(rules) != record["catalog_rules"]:
        failures.append(f"policy {profile}: YAML rule count {len(rules)} != recorded catalog_rules {record['catalog_rules']}")
    enabled_actual = {}
    for rid, cfg in rules.items():
        if not isinstance(cfg, dict):
            failures.append(f"policy {profile}: rule {rid!r} has non-map config")
            continue
        if cfg.get("enabled") is True:
            enabled_actual[rid] = cfg
        elif cfg.get("enabled") is not False:
            failures.append(f"policy {profile}: rule {rid!r} enabled flag is not a boolean")
    if sorted(enabled_actual) != sorted(expected_enable):
        failures.append(f"policy {profile}: enabled rule set {sorted(enabled_actual)!r} != manifest-derived {sorted(expected_enable)!r}")
    for rid, cfg in enabled_actual.items():
        want = expected_enable.get(rid) or {}
        if cfg.get("level") != want.get("level"):
            failures.append(f"policy {profile}: rule {rid!r} level {cfg.get('level')!r} != expected {want.get('level')!r}")
        if (cfg.get("params") or {}) != (want.get("params") or {}):
            failures.append(f"policy {profile}: rule {rid!r} params {cfg.get('params')!r} != expected {want.get('params')!r}")
    if record.get("enabled_rules") != expected_enable:
        failures.append(f"policy {profile}: recorded enabled_rules differ from manifest-derived expectation")
    return failures


def expected_cli_argv(cli_path, spec, policy_path, connect=None):
    """Rebuild the exact argv a case must record, derived from the manifest
    spec, the declared policy file path, and the declared connect target."""
    argv = [cli_path, "audit",
            "--dialect", spec["dialect"],
            "--sql", spec["sql"],
            "--config", policy_path,
            "--format", "json"]
    if connect:
        argv += ["--host", connect["host"], "--port", str(connect["port"]), "--user", connect["user"]]
        if connect.get("database"):
            argv += ["--database", connect["database"]]
        if connect.get("password_env"):
            argv += ["--password-env", connect["password_env"]]
        if connect.get("password_file"):
            argv += ["--password-file", connect["password_file"]]
        if connect.get("schema"):
            argv += ["--schema", connect["schema"]]
    argv += spec.get("args") or []
    return argv


def command_binding_failures(case, command, spec, policy_by_name, cli_path, connect=None):
    """Bind the recorded command to the manifest-derived argv: binary path,
    --dialect/--sql/--config/--format values, declared connect target, and any
    spec args (including --fail-on) must match verbatim."""
    failures = []
    case_id = case.get("case_id")
    if not command:
        failures.append(f"case {case_id}: no recorded command")
        return failures
    profile_name = case.get("policy_profile")
    record = policy_by_name.get(profile_name)
    if record is None or not record.get("path"):
        failures.append(f"case {case_id}: cannot bind --config, policy record for {profile_name!r} has no path")
        return failures
    expected = expected_cli_argv(cli_path, spec, record["path"], connect)
    if command != expected:
        failures.append(f"case {case_id}: recorded command differs from manifest-derived argv\n  expected: {expected!r}\n  recorded: {command!r}")
    return failures


def compose_cleanup():
    rc, out, err = compose("down", "-v", "--remove-orphans", timeout=180)
    rc2, remaining, _ = run_cmd(
        ["docker", "ps", "-aq", "--filter", f"name={COMPOSE_PROJECT}"],
        timeout=30,
    )
    residual = [line for line in remaining.splitlines() if line.strip()]
    return {
        "compose_down_rc": rc,
        "compose_down_stderr": err.strip(),
        "residual_containers": residual,
    }


def manifest_expected(manifest, case):
    """Rebuild a case's expected record from the manifest, never the artifact."""
    kind = case.get("kind")
    if kind == "db_ddl":
        return ddl_step_expectations(manifest)
    if kind == "db_syntax_negative":
        return manifest["syntax_negative"]["expect"]
    if kind == "cli_audit":
        spec = cli_case_spec_for(manifest, case)
        if spec is None:
            return None
        return spec["expect"]
    if kind == "cli_metadata":
        spec = metadata_case_spec_for(manifest, case)
        if spec is None:
            return None
        return spec["expect"]
    if kind == "cli_error":
        spec = error_case_spec_for(manifest, case)
        if spec is None:
            return None
        return spec["expect"]
    return None


def expected_policy_profile(manifest, case, spec):
    """The profile a case must record, derived from the manifest alone."""
    if spec is not None and spec.get("policy"):
        return spec["policy"]
    return manifest.get("policy_profile", "all-rules-disabled")


def manifest_declared_policy_enables(manifest):
    """{profile: enable_map} for every manifest-declared isolated profile —
    the default `policy.enable` profile plus every `policy.profiles` entry."""
    policy_spec = manifest.get("policy") or {}
    declared = {}
    if (policy_spec.get("enable") or {}):
        declared[manifest.get("policy_profile", "all-rules-disabled")] = policy_spec["enable"]
    for name, spec in (policy_spec.get("profiles") or {}).items():
        declared[name] = spec.get("enable") or {}
    return declared


def version_evidence_failures(case, spec, reparsed, anchor=None):
    """Re-derive version evidence from the manifest spec and raw stdout.

    The recorded version_evidence block is never trusted: target raw input and
    its canonical form must match the declared --target-version arg; observed
    raw/canonical identity must match the live anchor banner; and the emitted
    result version must equal the canonical observed identity online (never a
    caller override, never the TiDB compatibility prefix)."""
    failures = []
    case_id = case.get("case_id")
    actual = case.get("actual") or {}
    evidence = actual.get("version_evidence")
    target_raw = spec_target_version_raw(spec) if spec else None
    target_canonical = canonical_target_version(target_raw)

    if evidence is None:
        if target_raw is not None or reparsed and reparsed.get("version") is not None:
            failures.append(f"case {case_id}: missing version_evidence record")
        return failures

    if evidence.get("target_raw") != target_raw:
        failures.append(f"case {case_id}: recorded target_raw {evidence.get('target_raw')!r} != manifest --target-version {target_raw!r}")
    if evidence.get("target_canonical") != target_canonical:
        failures.append(f"case {case_id}: target_canonical {evidence.get('target_canonical')!r} inconsistent with raw input {target_raw!r}")

    observed_canonical = None
    if anchor is not None:
        # cli_metadata cases record the live banner under actual.database;
        # anchored cli_error cases record it under actual.observed_banner.
        banner = ((actual.get("database") or {}).get("version") or (actual.get("observed_banner") or "")).strip()
        observed_canonical = canonical_observed_version(anchor["product"], banner)
        if not banner:
            failures.append(f"case {case_id}: anchored case is missing the observed server banner")
        if evidence.get("observed_raw") != (banner or None):
            failures.append(f"case {case_id}: observed_raw {evidence.get('observed_raw')!r} != recorded database banner {banner!r}")
        if evidence.get("observed_canonical") != observed_canonical:
            failures.append(f"case {case_id}: observed_canonical {evidence.get('observed_canonical')!r} != canonical banner {observed_canonical!r}")

    reparsed_version = reparsed.get("version") if isinstance(reparsed, dict) else None
    if evidence.get("resolved") != reparsed_version:
        failures.append(f"case {case_id}: recorded resolved version differs from raw stdout version")

    if isinstance(reparsed_version, dict):
        # Public numeric components are always serialized — a zero minor or
        # patch (8.0.46, 8.5.0) must not vanish through omitempty, and the trio
        # must rebuild the canonical version string.
        for component in ("major", "minor", "patch"):
            if component not in reparsed_version:
                failures.append(f"case {case_id}: emitted version missing numeric component {component!r}")
        canonical = reparsed_version.get("version")
        parts = canonical.split(".") if isinstance(canonical, str) else []
        if len(parts) == 3 and all(p.isdigit() for p in parts):
            actual_components = (
                reparsed_version.get("major"),
                reparsed_version.get("minor"),
                reparsed_version.get("patch"),
            )
            if actual_components != (int(parts[0]), int(parts[1]), int(parts[2])):
                failures.append(
                    f"case {case_id}: emitted version components {actual_components!r} "
                    f"disagree with canonical version {canonical!r}")
        product = reparsed_version.get("product")
        version = reparsed_version.get("version")
        source = reparsed_version.get("source")
        if anchor is not None and observed_canonical is not None:
            if (product, version, source) != (observed_canonical["product"], observed_canonical["version"], "observed"):
                failures.append(
                    f"case {case_id}: emitted version {reparsed_version!r} does not match canonical observed identity {observed_canonical!r}")
            if target_canonical is not None and version != target_canonical:
                failures.append(
                    f"case {case_id}: target {target_canonical!r} conflicts with observed {version!r} yet recorded as a successful audit")
        elif anchor is None and target_canonical is not None:
            want_product = {"mysql": "mysql", "tidb": "tidb", "postgresql": "postgresql"}.get((spec or {}).get("dialect"))
            if version != target_canonical or source != "target" or (want_product and product != want_product):
                failures.append(f"case {case_id}: emitted version {reparsed_version!r} inconsistent with canonical target {target_canonical!r}")
        if reparsed_version.get("validated_range") is False:
            coverage = (reparsed.get("coverage") or {}).get("status") if isinstance(reparsed, dict) else None
            if coverage == "complete":
                failures.append(f"case {case_id}: out-of-range version recorded as complete coverage")
    return failures


def cli_stdout_expect_failures(case, spec, failures, anchor=None):
    """Re-parse the recorded raw stdout and re-run the manifest expectation —
    the artifact's stored `parsed` blob is never trusted over raw bytes."""
    raw = case.get("actual", {}).get("stdout")
    try:
        reparsed = json.loads(raw) if isinstance(raw, str) else None
    except json.JSONDecodeError:
        reparsed = None
    if reparsed is None:
        failures.append(f"case {case.get('case_id')}: CLI stdout is not JSON")
        return
    recorded_parsed = case.get("actual", {}).get("parsed")
    if recorded_parsed is not None and recorded_parsed != reparsed:
        failures.append(f"case {case.get('case_id')}: recorded parsed disagrees with raw stdout")
    for name, ok, detail in cli_case_expect_checks(reparsed, case.get("actual", {}).get("exit"), spec["expect"]):
        if not ok:
            failures.append(f"case {case.get('case_id')}: {name}: {detail}")
    failures.extend(version_evidence_failures(case, spec, reparsed, anchor=anchor))


def cli_case_spec_for(manifest, case):
    """Find the manifest CLI spec a recorded case claims to satisfy."""
    case_name = case.get("cli_case") or case.get("dialect")
    for spec in cli_case_specs(manifest):
        if spec.get("id") == case_name:
            return spec
    return None


def t05_a3_contract():
    profile = "t05-drop-recreate-isolated"
    drop_rule = "ddl.table.drop.exists.require"
    index_rule = "ddl.create_index.columns.exists.require"
    enable = {rid: {"enabled": True, "level": "blocker", "params": {}}
              for rid in ("ddl.table.exists.create.forbid", drop_rule,
                          "ddl.table.exists.alter.require", "ddl.alter.add_column.exists.forbid", index_rule)}
    enable[index_rule]["params"] = {"required": True}
    table_query = "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"

    def verify(label, sql, expect):
        return {"assert": label, "sql": sql, "expect": expect}

    def expectation(sqls, verdict="pass", finding=None, gap=False):
        result = {"exit": 0 if verdict == "pass" else 1, "verdict": verdict,
                  "statements": len(sqls), "findings": int(finding is not None),
                  "diagnostics": 0, "unsupported": 0,
                  "coverage": "unverified" if gap else "complete",
                  "statement_coverage": ["unverified" if gap else "complete"] * len(sqls),
                  "statement_sql": [sql + ";" for sql in sqls],
                  "evidence_gaps": int(gap), "fail_on_triggered": verdict != "pass",
                  "rule_summary_loaded": 5, "statement_indices": list(range(len(sqls)))}
        if finding is not None:
            idx, rid, metadata = finding
            result["finding_entries"] = [{"index": idx, "rule_id": rid, "level": "blocker"}]
            result["finding_metadata"] = [{"index": idx, "rule_id": rid, "metadata": metadata}]
        if gap:
            result["evidence_gap_entries"] = [{"index": 0, "rule_id": drop_rule,
                                               "reason_code": "unknown_table_state",
                                               "required_facts": ["target_table.existence"]}]
        return result

    metadata_cases, cli_cases = [], []
    for anchor, port in (("mysql57", 23357), ("mysql80", 23380), ("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        modes = ["drop-recreate", "drop-if-exists-recreate"]
        if anchor in ("mysql84", "tidb85"):
            modes += ["drop-absent", "drop-if-exists-absent", "drop-recreate-old-column"]
        for mode in modes:
            drop = "DROP TABLE IF EXISTS t" if "if-exists" in mode else "DROP TABLE t"
            absent = mode.endswith("absent")
            old_column = mode.endswith("old-column")
            sqls = [drop] if absent else ["CREATE TABLE t (old_c INT PRIMARY KEY)", drop,
                      "CREATE TABLE t (id INT PRIMARY KEY)", "ALTER TABLE t ADD COLUMN c INT",
                      "CREATE INDEX idx_c ON t(c)"]
            if old_column:
                sqls.append("CREATE INDEX ix_old ON t(old_c)")
            finding = None
            if absent and "if-exists" not in mode:
                # A plain DROP on a proven-absent target keeps the
                # existence blocker; IF EXISTS on the same proven absence
                # is the accepted T16 proven no-op — no finding fires.
                finding = (0, drop_rule, {"table": "t", "operation": "drop_table", "exists": False})
            elif old_column:
                finding = (5, index_rule, {"schema": "golden", "table": "t", "index": "ix_old", "column": "old_c", "exists": False})
            connect = {"host": "127.0.0.1", "port": port, "user": "root", "schema": "golden"}
            if dialect == "mysql":
                connect.update(password_env="DS_T05_GOLDEN_PW", password_source="ephemeral-run-secret")
            case = {"id": f"t05-a3-{anchor}-{mode}", "anchor": anchor, "dialect": dialect,
                    "sql": " ".join(sql + ";" for sql in sqls), "policy": profile,
                    "args": ["--fail-on", "warning"], "connect": connect,
                    "setup": [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                               "verify": [verify("t absent before audit", table_query, "0")]}],
                    "expect": expectation(sqls, "reject" if finding else "pass", finding),
                    "post_verify": [verify("audit did not create t", table_query, "0")],
                    "execute": [{"name": f"driver statement {i}", "sql": sql, "expect_rc": 0}
                                for i, sql in enumerate(sqls)],
                    "structure": [],
                    "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                                  "verify": [verify("no residual t", table_query, "0")]}]}
            if absent:
                step = case["execute"][0]
                if "if-exists" in mode:
                    step["sql"] += "; SHOW WARNINGS;"
                    step["stdout_contains"] = ["Note", "1051", "golden.t"]
                else:
                    step["expect_rc"] = 1
                    step["stderr_contains"] = ["ERROR 1051", "golden.t"]
                step["verify"] = [verify("t remains absent", table_query, "0")]
            else:
                case["execute"][1]["verify"] = [verify("t absent between DROP and CREATE", table_query, "0")]
                case["structure"] = [
                    verify("new t exists", table_query, "1"),
                    verify("new columns exactly id and c", "SELECT GROUP_CONCAT(CONCAT(COLUMN_NAME,':',DATA_TYPE) ORDER BY ORDINAL_POSITION SEPARATOR ',') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'", "id:int,c:int"),
                    verify("old_c is absent", "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='old_c'", "0"),
                    verify("new primary key exactly id", "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'", "id"),
                    verify("new idx_c exactly c", "SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='idx_c'", "c"),
                    verify("only the two new indexes", "SELECT COUNT(DISTINCT INDEX_NAME) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'", "2")]
                if old_column:
                    case["execute"][-1].update(expect_rc=1, stderr_contains=["ERROR 1072", "old_c"])
            metadata_cases.append(case)
    for dialect in ("mysql", "tidb"):
        for conditional in (False, True):
            sql = "DROP TABLE IF EXISTS t" if conditional else "DROP TABLE t"
            mode = "drop-if-exists-unknown" if conditional else "drop-unknown"
            cli_cases.append({"id": f"t05-a3-{dialect}-{mode}", "dialect": dialect,
                              "sql": sql + ";", "policy": profile, "args": ["--fail-on", "warning"],
                              "expect": expectation([sql], "review", gap=True)})
    return profile, {"enable": enable}, metadata_cases, cli_cases


def t05_a4_contract():
    """Frozen T05-A4 MODIFY oracle. The 19 cases and their expects are
    independent of the manifest, so shrinking the manifest and artifact together
    still fails. Eighteen are the original ordinary replacement paths. The
    tidb85 primary-key signedness case records the native refusal."""
    profile = "t05-a4-modify-isolated"
    compat = "ddl.alter.modify_column.compatibility.require"
    create_rule = "ddl.table.exists.create.forbid"
    enable = {rid: {"enabled": True, "level": "blocker", "params": {}}
              for rid in (create_rule, "ddl.table.exists.alter.require",
                          "ddl.alter.modify_column.exists.require", compat)}
    enable[compat]["params"] = {"required": True}
    table_query = "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
    columns_query = ("SELECT GROUP_CONCAT(CONCAT(COLUMN_NAME,':',DATA_TYPE) ORDER BY ORDINAL_POSITION SEPARATOR ',') "
                     "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'")
    pk_query = ("SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS "
                "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'")
    varchar_query = ("SELECT CONCAT(DATA_TYPE,':',IFNULL(CHARACTER_MAXIMUM_LENGTH,''),':',IFNULL(CHARACTER_SET_NAME,''),':',"
                     "IFNULL(COLLATION_NAME,''),':',IS_NULLABLE,':',IFNULL(COLUMN_DEFAULT,'<nil>'),':',IFNULL(COLUMN_COMMENT,'')) "
                     "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'")
    int_query = ("SELECT CONCAT(DATA_TYPE,':',IF(COLUMN_TYPE LIKE '%unsigned%','unsigned','signed'),':',IS_NULLABLE,':',"
                 "IFNULL(COLUMN_DEFAULT,'<nil>'),':',IFNULL(COLUMN_COMMENT,'')) "
                 "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'")
    id_query = ("SELECT CONCAT(DATA_TYPE,':',IS_NULLABLE) FROM information_schema.COLUMNS "
                "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='id'")
    id_signed_query = ("SELECT CONCAT(DATA_TYPE,':',IF(COLUMN_TYPE LIKE '%unsigned%','unsigned','signed'),':',IS_NULLABLE) "
                       "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='id'")
    plain_query = ("SELECT CONCAT(DATA_TYPE,':',IS_NULLABLE) FROM information_schema.COLUMNS "
                   "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'")

    def verify(label, sql, expect):
        return {"assert": label, "sql": sql, "expect": expect}

    def varchar_text(length):
        return f"varchar:{length}:utf8mb4:utf8mb4_bin:NO:<nil>:"

    def varchar_sqls(lengths):
        sqls = [f"CREATE TABLE t (id INT PRIMARY KEY, c VARCHAR({lengths[0]}) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL)"]
        sqls.extend(
            f"ALTER TABLE t MODIFY COLUMN c VARCHAR({length}) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
            for length in lengths[1:])
        return sqls

    def expectation(sqls, verdict, coverage, statement_coverage, findings=0, gap_entries=None,
                    finding_entries=None, finding_metadata=None):
        result = {
            "exit": 0 if verdict != "reject" else 1,
            "verdict": verdict,
            "statements": len(sqls),
            "findings": findings,
            "diagnostics": 0,
            "unsupported": 0,
            "coverage": coverage,
            "statement_coverage": statement_coverage,
            "statement_sql": [sql + ";" for sql in sqls],
            "evidence_gaps": len(gap_entries or []),
            "fail_on_triggered": verdict == "reject",
            "rule_summary_loaded": 4,
            "statement_indices": list(range(len(sqls))),
        }
        if finding_entries:
            result["finding_entries"] = finding_entries
        if finding_metadata:
            result["finding_metadata"] = finding_metadata
        if gap_entries:
            result["evidence_gap_entries"] = gap_entries
        return result

    def shrink(index, source, target):
        metadata = {"action": "modify_column", "table": "t", "name": "c", "column_name": "c",
                    "source_length": source, "target_length": target}
        return ([{"index": index, "rule_id": compat, "level": "blocker"}],
                [{"index": index, "rule_id": compat, "metadata": metadata}])

    def attribute(index, metadata):
        payload = {"action": "modify_column", "table": "t", "name": "c", "column_name": "c"}
        payload.update(metadata)
        return ({"index": index, "rule_id": compat, "level": "blocker"},
                {"index": index, "rule_id": compat, "metadata": payload})

    def lifecycle(sqls, lengths, query, values, verdict, finding=None):
        complete = ["complete"] * len(sqls)
        kwargs = {}
        if finding:
            kwargs["finding_entries"], kwargs["finding_metadata"] = finding
            kwargs["findings"] = len(kwargs["finding_entries"])
        return expectation(sqls, verdict, "complete", complete, **kwargs), [
            {"name": f"driver statement {i}", "sql": sql, "expect_rc": 0,
             "verify": [verify(f"definition after statement {i}", query, values[i])]}
            for i, sql in enumerate(sqls)]

    def metadata_case(case_id, anchor, port, dialect, sqls, expect, execute, structure):
        connect = {"host": "127.0.0.1", "port": port, "user": "root", "schema": "golden"}
        if dialect == "mysql":
            connect.update(password_env="DS_T05_GOLDEN_PW", password_source="ephemeral-run-secret")
        return {"id": case_id, "anchor": anchor, "dialect": dialect,
                "sql": " ".join(sql + ";" for sql in sqls), "policy": profile,
                "args": ["--fail-on", "blocker"], "connect": connect,
                "setup": [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                           "verify": [verify("t absent before audit", table_query, "0")]}],
                "expect": expect,
                "post_verify": [verify("audit did not create t", table_query, "0")],
                "execute": execute, "structure": structure,
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                              "verify": [verify("no residual t", table_query, "0")]}]}

    def varchar_case(anchor, port, dialect, suffix, lengths, verdict, finding, columns):
        sqls = varchar_sqls(lengths)
        expect, execute = lifecycle(sqls, lengths, varchar_query, [varchar_text(n) for n in lengths], verdict, finding)
        structure = [
            verify("t exists", table_query, "1"),
            verify("columns stay id then c", columns_query, columns),
            verify("primary key stays id", pk_query, "id"),
            verify("final c definition", varchar_query, varchar_text(lengths[-1]))]
        return metadata_case(f"t05-a4-{anchor}-{suffix}", anchor, port, dialect, sqls, expect, execute, structure)

    metadata_cases = []
    for anchor, port in (("mysql57", 23357), ("mysql80", 23380), ("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        metadata_cases.append(varchar_case(
            anchor, port, dialect, "narrow", [10, 20, 15], "reject", shrink(2, 20, 15), "id:int,c:varchar"))
        metadata_cases.append(varchar_case(
            anchor, port, dialect, "wide", [10, 20, 30], "pass", None, "id:int,c:varchar"))
        if anchor in ("mysql84", "tidb85"):
            metadata_cases.append(varchar_case(
                anchor, port, dialect, "narrow-then-18", [10, 20, 15, 18], "reject", shrink(2, 20, 15), "id:int,c:varchar"))
            metadata_cases.append(varchar_case(
                anchor, port, dialect, "wide-then-25", [10, 20, 30, 25], "reject", shrink(3, 30, 25), "id:int,c:varchar"))
            omit_sqls = ["CREATE TABLE t (id INT PRIMARY KEY, c INT UNSIGNED NOT NULL DEFAULT 1 COMMENT 'old')",
                         "ALTER TABLE t MODIFY COLUMN c INT",
                         "ALTER TABLE t MODIFY COLUMN c INT NOT NULL"]
            signed, signed_meta = attribute(1, {"source_unsigned": True, "target_unsigned": False})
            # T08 §5.4 effective-default transition: MODIFY omitting DEFAULT
            # clears the stored default (native-verified on all four anchors),
            # so statement 1 also emits the literal->none default finding.
            default, default_meta = attribute(1, {"source_default": "literal", "target_default": "none"})
            nullability, null_meta = attribute(2, {"source_not_null": False, "target_not_null": True})
            omit_expect, omit_execute = lifecycle(
                omit_sqls, None, int_query,
                ["int:unsigned:NO:1:old", "int:signed:YES:<nil>:", "int:signed:NO:<nil>:"],
                "reject", ([signed, default, nullability], [signed_meta, default_meta, null_meta]))
            metadata_cases.append(metadata_case(
                f"t05-a4-{anchor}-omit-integer", anchor, port, dialect, omit_sqls, omit_expect, omit_execute, [
                    verify("t exists", table_query, "1"),
                    verify("columns stay id then c", columns_query, "id:int,c:int"),
                    verify("primary key stays id", pk_query, "id"),
                    verify("c lost unsigned default and comment", int_query, "int:signed:NO:<nil>:")]))
            pk_sqls = ["CREATE TABLE t (id INT PRIMARY KEY, c INT)",
                       "ALTER TABLE t MODIFY COLUMN id BIGINT",
                       "ALTER TABLE t MODIFY COLUMN id BIGINT NOT NULL"]
            pk_expect = expectation(pk_sqls, "pass", "complete", ["complete"] * 3)
            pk_execute = [
                {"name": "driver statement 0", "sql": pk_sqls[0], "expect_rc": 0,
                 "verify": [verify("id starts not null", id_query, "int:NO")]},
                {"name": "driver statement 1", "sql": pk_sqls[1], "expect_rc": 0,
                 "verify": [verify("widened primary key stays not null", id_query, "bigint:NO")]},
                {"name": "driver statement 2", "sql": pk_sqls[2], "expect_rc": 0,
                 "verify": [verify("explicit not null primary key stays not null", id_query, "bigint:NO"),
                            verify("unmodified c stays nullable int", plain_query, "int:YES")]}]
            metadata_cases.append(metadata_case(
                f"t05-a4-{anchor}-pk-not-null", anchor, port, dialect, pk_sqls, pk_expect, pk_execute, [
                    verify("t exists", table_query, "1"),
                    verify("columns stay id then c", columns_query, "id:bigint,c:int"),
                    verify("primary key stays id", pk_query, "id"),
                    verify("id remains not null bigint", id_query, "bigint:NO")]))
        if anchor == "tidb85":
            # The third statement is a product-audit successor only. The driver
            # stops after the documented ERROR 8200 and does not send it.
            neg_sqls = ["CREATE TABLE t (id INT PRIMARY KEY)",
                        "ALTER TABLE t MODIFY COLUMN id INT UNSIGNED",
                        "ALTER TABLE t MODIFY COLUMN id BIGINT UNSIGNED"]
            neg_meta = {"action": "modify_column", "table": "t", "name": "id", "column_name": "id",
                        "source_unsigned": False, "target_unsigned": True}
            neg_expect = expectation(
                neg_sqls, "reject", "unverified", ["complete", "complete", "unverified"], findings=1,
                gap_entries=[
                    {"index": 2, "rule_id": compat, "reason_code": "missing_source_column",
                     "required_facts": ["source_column.definition"]},
                    {"index": 2, "rule_id": "ddl.table.exists.alter.require",
                     "reason_code": "unknown_table_state", "required_facts": ["target_table.existence"]},
                    {"index": 2, "rule_id": "ddl.alter.modify_column.exists.require",
                     "reason_code": "unknown_table_state",
                     "required_facts": ["target_table.columns", "target_table.existence"]},
                ],
                finding_entries=[{"index": 1, "rule_id": compat, "level": "blocker"}],
                finding_metadata=[{"index": 1, "rule_id": compat, "metadata": neg_meta}])
            neg_execute = [
                {"name": "driver statement 0", "sql": neg_sqls[0], "expect_rc": 0,
                 "verify": [verify("id starts signed not null", id_signed_query, "int:signed:NO")]},
                {"name": "driver statement 1", "sql": neg_sqls[1], "expect_rc": 1,
                 "stderr_contains": ["ERROR 8200", "column has primary key flag"],
                 "verify": [verify("rejected signedness change leaves signed int", id_signed_query, "int:signed:NO"),
                            verify("primary key stays id after rejection", pk_query, "id")]}]
            metadata_cases.append(metadata_case(
                "t05-a4-tidb85-pk-unsigned", anchor, port, dialect, neg_sqls, neg_expect, neg_execute, [
                    verify("t exists", table_query, "1"),
                    verify("column stays id", columns_query, "id:int"),
                    verify("primary key stays id", pk_query, "id"),
                    verify("id stays signed not null", id_signed_query, "int:signed:NO")]))
    cli_cases = []
    gap = [{"index": 0, "rule_id": create_rule, "reason_code": "unknown_table_state",
            "required_facts": ["target_table.existence"]}]
    narrow = varchar_sqls([10, 20, 15])
    wide = varchar_sqls([10, 20, 30])
    narrow_entries, narrow_meta = shrink(2, 20, 15)
    cli_cases.append({"id": "t05-a4-mysql-narrow-offline", "dialect": "mysql",
                      "sql": " ".join(sql + ";" for sql in narrow), "policy": profile,
                      "args": ["--fail-on", "blocker"],
                      "expect": expectation(narrow, "reject", "unverified",
                                           ["unverified", "complete", "complete"], findings=1,
                                           gap_entries=gap, finding_entries=narrow_entries,
                                           finding_metadata=narrow_meta)})
    cli_cases.append({"id": "t05-a4-tidb-wide-offline", "dialect": "tidb",
                      "sql": " ".join(sql + ";" for sql in wide), "policy": profile,
                      "args": ["--fail-on", "blocker"],
                      "expect": expectation(wide, "review", "unverified",
                                           ["unverified", "complete", "complete"], gap_entries=gap)})
    return profile, {"enable": enable}, metadata_cases, cli_cases


# ---------------------------------------------------------------------------
# T24 required-set contract (issue #103, R6): the required denominator must
# equal the generated case set exactly — every cli/meta case and every
# anchor db cell accounted, no orphans, no uncounted cases. The two NUM-domain
# parser cells added in R4 are additionally frozen by identity so deleting the
# case, gutting its oracle, or dropping only its required entry all fail.
# ---------------------------------------------------------------------------

T24_NUM_DOMAIN_CASES = {
    "mysql-num-domain-vcpu-parse": "CREATE RESOURCE GROUP rg TYPE=USER VCPU=4294967296;",
    "mysql-num-domain-priority-parse": "CREATE RESOURCE GROUP rg TYPE=USER THREAD_PRIORITY=2147483648;",
}


def t24_manifest_failures(manifest):
    if manifest.get("task_id") != "T24":
        return []
    failures = []
    required = manifest.get("required_case_ids") or []
    if len(required) != len(set(required)):
        failures.append("T24 required_case_ids contains duplicates")
    expected = set()
    for case in manifest.get("cli_cases", []):
        expected.add(f"T24.cli.{case['id']}")
    for case in manifest.get("metadata_cases", []):
        expected.add(f"T24.meta.{case['id']}")
    for anchor in manifest.get("anchors", {}):
        expected.add(f"T24.db.{anchor}.ddl")
        expected.add(f"T24.db.{anchor}.syntax_negative")
    required_set = set(required)
    for missing in sorted(expected - required_set):
        failures.append(f"T24 required case missing: {missing}")
    for orphan in sorted(required_set - expected):
        failures.append(f"T24 required id has no case: {orphan}")
    for case_id, sql in T24_NUM_DOMAIN_CASES.items():
        matches = [c for c in manifest.get("cli_cases", []) if c.get("id") == case_id]
        if len(matches) != 1:
            failures.append(f"T24 NUM-domain case missing or duplicated: {case_id}")
            continue
        case = matches[0]
        if case.get("dialect") != "mysql" or case.get("sql") != sql:
            failures.append(f"T24 NUM-domain case input changed: {case_id}")
        expect = case.get("expect") or {}
        if expect.get("statements") != 0 or expect.get("diagnostics") != 1 or expect.get("findings") != 0:
            failures.append(f"T24 NUM-domain oracle changed: {case_id} — the cell must stay a parser diagnostic with zero audited statements")
    return failures


def t05_a3_manifest_failures(manifest):
    if manifest.get("task_id") != "T05":
        return []
    profile, policy, metadata_cases, cli_cases = t05_a3_contract()
    failures = []
    if ((manifest.get("policy") or {}).get("profiles") or {}).get(profile) != policy:
        failures.append("T05-A3 frozen five-rule profile missing or changed")
    required = manifest.get("required_case_ids") or []
    for field, specs, kind in (("metadata_cases", metadata_cases, "meta"), ("cli_cases", cli_cases, "cli")):
        for wanted in specs:
            matches = [s for s in manifest.get(field, []) if s.get("id") == wanted["id"]]
            if len(matches) != 1 or matches[0] != wanted:
                failures.append(f"T05-A3 frozen oracle changed or missing: {wanted['id']}")
            if f"T05.{kind}.{wanted['id']}" not in required:
                failures.append(f"T05-A3 required case missing: {wanted['id']}")
    return failures


def t05_a4_manifest_failures(manifest):
    if manifest.get("task_id") != "T05":
        return []
    profile, policy, metadata_cases, cli_cases = t05_a4_contract()
    failures = []
    if ((manifest.get("policy") or {}).get("profiles") or {}).get(profile) != policy:
        failures.append("T05-A4 frozen four-rule profile missing or changed")
    required = manifest.get("required_case_ids") or []
    for field, specs, kind in (("metadata_cases", metadata_cases, "meta"), ("cli_cases", cli_cases, "cli")):
        for wanted in specs:
            matches = [s for s in manifest.get(field, []) if s.get("id") == wanted["id"]]
            if len(matches) != 1 or matches[0] != wanted:
                failures.append(f"T05-A4 frozen oracle changed or missing: {wanted['id']}")
            if f"T05.{kind}.{wanted['id']}" not in required:
                failures.append(f"T05-A4 required case missing: {wanted['id']}")
    return failures


def t05_a5_contract():
    """Frozen T05-A5 column-identity oracle. The 27 cases and their expects are
    independent of the manifest. The profile is the original eight blockers
    plus the two destination-name checks and the RENAME COLUMN version check."""
    profile = "t05-a5-column-identity-isolated"
    create_rule = "ddl.table.exists.create.forbid"
    alter_rule = "ddl.table.exists.alter.require"
    change_exists = "ddl.alter.change_column.exists.require"
    change_compat = "ddl.alter.change_column.compatibility.require"
    rename_exists = "ddl.alter.rename_column.exists.require"
    modify_exists = "ddl.alter.modify_column.exists.require"
    modify_compat = "ddl.alter.modify_column.compatibility.require"
    index_rule = "ddl.create_index.columns.exists.require"
    change_target = "ddl.alter.change_column.target.exists.forbid"
    rename_target = "ddl.alter.rename_column.target.exists.forbid"
    rename_version = "ddl.alter.rename_column.version.require"
    enable = {rid: {"enabled": True, "level": "blocker", "params": {}} for rid in (
        create_rule, alter_rule, change_exists, change_compat, rename_exists,
        modify_exists, modify_compat, index_rule, change_target, rename_target, rename_version)}
    for rid in (change_compat, modify_compat, index_rule, rename_version):
        enable[rid]["params"] = {"required": True}

    table_query = "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
    columns_query = ("SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY ORDINAL_POSITION SEPARATOR ',') "
                     "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'")

    def column_count(name):
        return ("SELECT COUNT(*) FROM information_schema.COLUMNS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def varchar_query(name):
        return ("SELECT CONCAT(DATA_TYPE,':',IFNULL(CHARACTER_MAXIMUM_LENGTH,''),':',IFNULL(CHARACTER_SET_NAME,''),':',"
                "IFNULL(COLLATION_NAME,''),':',IS_NULLABLE,':',IFNULL(COLUMN_DEFAULT,'<nil>'),':',IFNULL(COLUMN_COMMENT,'')) "
                f"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def int_query(name):
        return ("SELECT CONCAT(DATA_TYPE,':',IS_NULLABLE) FROM information_schema.COLUMNS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def index_query(name):
        return ("SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='{name}'")

    def index_count(name):
        return ("SELECT COUNT(*) FROM information_schema.STATISTICS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='{name}'")

    def verify(label, sql, expect):
        return {"assert": label, "sql": sql, "expect": expect}

    def varchar_text(length):
        return f"varchar:{length}:utf8mb4:utf8mb4_bin:NO:<nil>:"

    def expectation(sqls, verdict, coverage, statement_coverage, findings=0, gap_entries=None,
                    finding_entries=None, finding_metadata=None):
        result = {
            "exit": 0 if verdict != "reject" else 1,
            "verdict": verdict,
            "statements": len(sqls),
            "findings": findings,
            "diagnostics": 0,
            "unsupported": 0,
            "coverage": coverage,
            "statement_coverage": statement_coverage,
            "statement_sql": [sql + ";" for sql in sqls],
            "evidence_gaps": len(gap_entries or []),
            "fail_on_triggered": verdict == "reject",
            "rule_summary_loaded": 11,
            "statement_indices": list(range(len(sqls))),
        }
        if finding_entries:
            result["finding_entries"] = finding_entries
        if finding_metadata:
            result["finding_metadata"] = finding_metadata
        if gap_entries:
            result["evidence_gap_entries"] = gap_entries
        return result

    def absent_setup():
        return [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                 "verify": [verify("t absent before audit", table_query, "0")]}]

    def metadata_case(case_id, anchor, port, dialect, sqls, expect, setup, execute, structure, post_verify):
        connect = {"host": "127.0.0.1", "port": port, "user": "root", "schema": "golden"}
        if dialect == "mysql":
            connect.update(password_env="DS_T05_GOLDEN_PW", password_source="ephemeral-run-secret")
        return {"id": case_id, "anchor": anchor, "dialect": dialect,
                "sql": " ".join(sql + ";" for sql in sqls), "policy": profile,
                "args": ["--fail-on", "blocker"], "connect": connect,
                "setup": setup, "expect": expect, "post_verify": post_verify,
                "execute": execute, "structure": structure,
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                              "verify": [verify("no residual t", table_query, "0")]}]}

    create = "CREATE TABLE t (id INT PRIMARY KEY, c VARCHAR(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL)"
    change = "ALTER TABLE t CHANGE COLUMN c c2 VARCHAR(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    rename = "ALTER TABLE t RENAME COLUMN c TO c2"
    modify = "ALTER TABLE t MODIFY COLUMN c2 VARCHAR(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    idx_new = "CREATE INDEX idx_c2 ON t(c2)"
    idx_old = "CREATE INDEX ix_old ON t(c)"

    def core(second, index_sql):
        return [create, second, modify, index_sql]

    def varchar_steps(sqls, failing_index=False):
        c_def = varchar_query("c")
        c2_def = varchar_query("c2")
        steps = [
            {"name": "driver statement 0", "sql": sqls[0], "expect_rc": 0, "verify": [
                verify("columns are id then c", columns_query, "id,c"),
                verify("c starts at length 10", c_def, varchar_text(10)),
                verify("c2 absent before the rename", column_count("c2"), "0")]},
            {"name": "driver statement 1", "sql": sqls[1], "expect_rc": 0, "verify": [
                verify("columns are id then c2", columns_query, "id,c2"),
                verify("c2 length is 10", c2_def, varchar_text(10)),
                verify("c absent after the rename", column_count("c"), "0")]},
            {"name": "driver statement 2", "sql": sqls[2], "expect_rc": 0, "verify": [
                verify("c2 length is 20", c2_def, varchar_text(20)),
                verify("c stays absent after modify", column_count("c"), "0")]},
        ]
        if failing_index:
            steps.append({"name": "driver statement 3", "sql": sqls[3], "expect_rc": 1,
                          "stderr_contains": ["ERROR 1072"], "verify": [
                              verify("rejected index leaves c absent", column_count("c"), "0"),
                              verify("rejected index leaves c2 at length 20", c2_def, varchar_text(20))]})
        else:
            steps.append({"name": "driver statement 3", "sql": sqls[3], "expect_rc": 0, "verify": [
                verify("idx_c2 references c2", index_query("idx_c2"), "c2")]})
        return steps

    def varchar_structure(index_name):
        checks = [
            verify("t exists", table_query, "1"),
            verify("columns are id then c2", columns_query, "id,c2"),
            verify("c absent", column_count("c"), "0"),
            verify("c2 length is 20", varchar_query("c2"), varchar_text(20)),
            verify("primary key stays id", index_query("PRIMARY"), "id"),
        ]
        if index_name == "idx_c2":
            checks.append(verify("idx_c2 references c2", index_query("idx_c2"), "c2"))
        else:
            checks.append(verify("ix_old was not created", index_count("ix_old"), "0"))
        return checks

    def old_index_expect(sqls):
        metadata = {"table": "t", "index": "ix_old", "column": "c", "exists": False}
        return expectation(
            sqls, "reject", "complete", ["complete"] * 4, findings=1,
            finding_entries=[{"index": 3, "rule_id": index_rule, "level": "blocker"}],
            finding_metadata=[{"index": 3, "rule_id": index_rule, "metadata": metadata}])

    def rebind_steps(sqls):
        return [
            {"name": "driver statement 0", "sql": sqls[0], "expect_rc": 0, "verify": [
                verify("columns are c then k", columns_query, "c,k"),
                verify("primary key is c", index_query("PRIMARY"), "c"),
                verify("idx_c references c", index_query("idx_c"), "c"),
                verify("uk_c_k references c then k", index_query("uk_c_k"), "c,k"),
                verify("c is not null", int_query("c"), "int:NO"),
                verify("k stays nullable", int_query("k"), "int:YES")]},
            {"name": "driver statement 1", "sql": sqls[1], "expect_rc": 0, "verify": [
                verify("columns are c2 then k", columns_query, "c2,k"),
                verify("primary key moved to c2", index_query("PRIMARY"), "c2"),
                verify("idx_c name stays and references c2", index_query("idx_c"), "c2"),
                verify("uk_c_k keeps c2 then k", index_query("uk_c_k"), "c2,k"),
                verify("c2 stays not null", int_query("c2"), "int:NO"),
                verify("old c is gone", column_count("c"), "0"),
                verify("k is unchanged", int_query("k"), "int:YES")]},
            {"name": "driver statement 2", "sql": sqls[2], "expect_rc": 0, "verify": [
                verify("c2 widened and stays not null", int_query("c2"), "bigint:NO")]},
            {"name": "driver statement 3", "sql": sqls[3], "expect_rc": 0, "verify": [
                verify("ix_new references c2", index_query("ix_new"), "c2")]},
        ]

    def rebind_structure():
        return [
            verify("t exists", table_query, "1"),
            verify("columns are c2 then k", columns_query, "c2,k"),
            verify("primary key is c2", index_query("PRIMARY"), "c2"),
            verify("idx_c still named idx_c and references c2", index_query("idx_c"), "c2"),
            verify("uk_c_k keeps order c2,k", index_query("uk_c_k"), "c2,k"),
            verify("c2 is not null bigint", int_query("c2"), "bigint:NO"),
            verify("k stays nullable int", int_query("k"), "int:YES"),
            verify("ix_new references c2", index_query("ix_new"), "c2"),
            verify("old c is absent", column_count("c"), "0"),
        ]

    def conflict_case(case_id, anchor, port, dialect, sql, rule_id, action):
        sqls = [sql]
        metadata = {"table": "t", "action": action, "source_column": "c", "target_column": "c2", "exists": True}
        expect = expectation(
            sqls, "reject", "complete", ["complete"], findings=1,
            finding_entries=[{"index": 0, "rule_id": rule_id, "level": "blocker"}],
            finding_metadata=[{"index": 0, "rule_id": rule_id, "metadata": metadata}])
        setup = [
            {"name": "drop t", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0},
            {"name": "create both columns", "sql": "CREATE TABLE t (c INT, c2 INT)", "expect_rc": 0,
             "verify": [verify("both columns exist before audit", columns_query, "c,c2")]},
        ]
        execute = [{"name": "driver statement 0", "sql": sql, "expect_rc": 1,
                    "stderr_contains": ["ERROR 1060", "Duplicate column"],
                    "verify": [verify("rejected rename leaves both columns", columns_query, "c,c2")]}]
        structure = [
            verify("t still exists", table_query, "1"),
            verify("columns stay c then c2", columns_query, "c,c2"),
            verify("c remains", column_count("c"), "1"),
            verify("c2 remains", column_count("c2"), "1"),
        ]
        return metadata_case(case_id, anchor, port, dialect, sqls, expect, setup, execute, structure,
                             [verify("audit did not rename a column", columns_query, "c,c2")])

    metadata_cases = []
    for anchor, port in (("mysql57", 23357), ("mysql80", 23380), ("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        changed = core(change, idx_new)
        metadata_cases.append(metadata_case(
            f"t05-a5-{anchor}-change", anchor, port, dialect, changed,
            expectation(changed, "pass", "complete", ["complete"] * 4),
            absent_setup(), varchar_steps(changed), varchar_structure("idx_c2"),
            [verify("audit did not create t", table_query, "0")]))
        old = core(change, idx_old)
        metadata_cases.append(metadata_case(
            f"t05-a5-{anchor}-change-old-index", anchor, port, dialect, old, old_index_expect(old),
            absent_setup(), varchar_steps(old, failing_index=True), varchar_structure("ix_old"),
            [verify("audit did not create t", table_query, "0")]))
    for anchor, port in (("mysql80", 23380), ("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        renamed = core(rename, idx_new)
        metadata_cases.append(metadata_case(
            f"t05-a5-{anchor}-rename", anchor, port, dialect, renamed,
            expectation(renamed, "pass", "complete", ["complete"] * 4),
            absent_setup(), varchar_steps(renamed), varchar_structure("idx_c2"),
            [verify("audit did not create t", table_query, "0")]))
        old = core(rename, idx_old)
        metadata_cases.append(metadata_case(
            f"t05-a5-{anchor}-rename-old-index", anchor, port, dialect, old, old_index_expect(old),
            absent_setup(), varchar_steps(old, failing_index=True), varchar_structure("ix_old"),
            [verify("audit did not create t", table_query, "0")]))
    for anchor, port in (("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        for action, second in (("change", "ALTER TABLE t CHANGE COLUMN c c2 INT"),
                               ("rename", "ALTER TABLE t RENAME COLUMN c TO c2")):
            sqls = [
                "CREATE TABLE t (c INT PRIMARY KEY, k INT, KEY idx_c(c), UNIQUE KEY uk_c_k(c, k))",
                second,
                "ALTER TABLE t MODIFY COLUMN c2 BIGINT NOT NULL",
                "CREATE INDEX ix_new ON t(c2)",
            ]
            metadata_cases.append(metadata_case(
                f"t05-a5-{anchor}-{action}-rebind", anchor, port, dialect, sqls,
                expectation(sqls, "pass", "complete", ["complete"] * 4),
                absent_setup(), rebind_steps(sqls), rebind_structure(),
                [verify("audit did not create t", table_query, "0")]))
        metadata_cases.append(conflict_case(
            f"t05-a5-{anchor}-change-conflict", anchor, port, dialect,
            "ALTER TABLE t CHANGE COLUMN c c2 INT", change_target, "change_column"))
        metadata_cases.append(conflict_case(
            f"t05-a5-{anchor}-rename-conflict", anchor, port, dialect,
            "ALTER TABLE t RENAME COLUMN c TO c2", rename_target, "rename_column"))

    version_sqls = ["ALTER TABLE t RENAME COLUMN c TO c2"]
    version_meta = {"action": "rename_column", "product": "mysql", "target_version": "5.7.44",
                    "minimum_supported_version": "8.0.3"}
    version_expect = expectation(
        version_sqls, "reject", "complete", ["complete"], findings=1,
        finding_entries=[{"index": 0, "rule_id": rename_version, "level": "blocker"}],
        finding_metadata=[{"index": 0, "rule_id": rename_version, "metadata": version_meta}])
    version_setup = [
        {"name": "drop t", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0},
        {"name": "create source column", "sql": "CREATE TABLE t (c INT)", "expect_rc": 0,
         "verify": [verify("c exists before audit", int_query("c"), "int:YES")]},
    ]
    version_execute = [{"name": "driver statement 0", "sql": version_sqls[0], "expect_rc": 1,
                        "stderr_contains": ["ERROR 1064"], "verify": [
                            verify("native rejection leaves c", int_query("c"), "int:YES"),
                            verify("native rejection does not create c2", column_count("c2"), "0")]}]
    metadata_cases.append(metadata_case(
        "t05-a5-mysql57-rename-version", "mysql57", 23357, "mysql", version_sqls, version_expect,
        version_setup, version_execute, [
            verify("t still exists", table_query, "1"),
            verify("column stays c", columns_query, "c"),
            verify("c2 was not created", column_count("c2"), "0"),
        ], [verify("audit did not rename c", columns_query, "c")]))

    create_gap = {"index": 0, "rule_id": create_rule, "reason_code": "unknown_table_state",
                  "required_facts": ["target_table.existence"]}

    def offline_rename(reason, facts):
        return [
            create_gap,
            {"index": 1, "rule_id": rename_version, "reason_code": reason, "required_facts": [facts]},
            {"index": 2, "rule_id": modify_compat, "reason_code": "missing_source_column",
             "required_facts": ["source_column.definition"]},
            {"index": 2, "rule_id": alter_rule, "reason_code": "unknown_table_state",
             "required_facts": ["target_table.existence"]},
            {"index": 2, "rule_id": modify_exists, "reason_code": "unknown_table_state",
             "required_facts": ["target_table.columns", "target_table.existence"]},
            {"index": 3, "rule_id": index_rule, "reason_code": "unknown_table_state",
             "required_facts": ["target_table.columns", "target_table.existence"]},
        ]

    renamed = core(rename, idx_new)
    changed = core(change, idx_new)
    cli_cases = [
        {"id": "t05-a5-mysql-rename-offline", "dialect": "mysql",
         "sql": " ".join(sql + ";" for sql in renamed), "policy": profile,
         "args": ["--fail-on", "blocker"],
         "expect": expectation(renamed, "review", "unverified", ["unverified"] * 4,
                               gap_entries=offline_rename("missing_target_version", "target.version"))},
        {"id": "t05-a5-mysql-rename-offline-900", "dialect": "mysql",
         "sql": " ".join(sql + ";" for sql in renamed), "policy": profile,
         "args": ["--fail-on", "blocker", "--target-version", "9.0.0"],
         "expect": expectation(renamed, "review", "unverified", ["unverified"] * 4,
                               gap_entries=offline_rename("target_version_out_of_validated_range",
                                                          "target.version.validated_range"))},
        {"id": "t05-a5-mysql-change-offline", "dialect": "mysql",
         "sql": " ".join(sql + ";" for sql in changed), "policy": profile,
         "args": ["--fail-on", "blocker"],
         "expect": expectation(changed, "review", "unverified",
                               ["unverified", "complete", "complete", "complete"], gap_entries=[create_gap])},
        {"id": "t05-a5-tidb-change-offline", "dialect": "tidb",
         "sql": " ".join(sql + ";" for sql in changed), "policy": profile,
         "args": ["--fail-on", "blocker"],
         "expect": expectation(changed, "review", "unverified",
                               ["unverified", "complete", "complete", "complete"], gap_entries=[create_gap])},
    ]
    return profile, {"enable": enable}, metadata_cases, cli_cases


def t05_a5_manifest_failures(manifest):
    if manifest.get("task_id") != "T05":
        return []
    profile, policy, metadata_cases, cli_cases = t05_a5_contract()
    failures = []
    if ((manifest.get("policy") or {}).get("profiles") or {}).get(profile) != policy:
        failures.append("T05-A5 frozen eleven-rule profile missing or changed")
    required = manifest.get("required_case_ids") or []
    for field, specs, kind in (("metadata_cases", metadata_cases, "meta"), ("cli_cases", cli_cases, "cli")):
        for wanted in specs:
            matches = [s for s in manifest.get(field, []) if s.get("id") == wanted["id"]]
            if len(matches) != 1 or matches[0] != wanted:
                failures.append(f"T05-A5 frozen oracle changed or missing: {wanted['id']}")
            if f"T05.{kind}.{wanted['id']}" not in required:
                failures.append(f"T05-A5 required case missing: {wanted['id']}")
    return failures


def t05_a6_contract():
    """Frozen T05-A6 dependency-free DROP COLUMN oracle. The 16 cases and their
    expects are independent of the manifest. The profile is six existing blockers."""
    profile = "t05-a6-drop-column-isolated"
    create_rule = "ddl.table.exists.create.forbid"
    alter_rule = "ddl.table.exists.alter.require"
    drop_exists = "ddl.alter.drop_column.exists.require"
    modify_exists = "ddl.alter.modify_column.exists.require"
    modify_compat = "ddl.alter.modify_column.compatibility.require"
    index_rule = "ddl.create_index.columns.exists.require"
    enable = {rid: {"enabled": True, "level": "blocker", "params": {}} for rid in (
        create_rule, alter_rule, drop_exists, modify_exists, modify_compat, index_rule)}
    for rid in (modify_compat, index_rule):
        enable[rid]["params"] = {"required": True}

    table_query = "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
    columns_query = ("SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY ORDINAL_POSITION SEPARATOR ',') "
                     "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'")

    def column_count(name):
        return ("SELECT COUNT(*) FROM information_schema.COLUMNS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def varchar_query(name):
        return ("SELECT CONCAT(DATA_TYPE,':',IFNULL(CHARACTER_MAXIMUM_LENGTH,''),':',IFNULL(CHARACTER_SET_NAME,''),':',"
                "IFNULL(COLLATION_NAME,''),':',IS_NULLABLE,':',IFNULL(COLUMN_DEFAULT,'<nil>'),':',IFNULL(COLUMN_COMMENT,'')) "
                f"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def definition_query(name):
        return ("SELECT CONCAT(DATA_TYPE,':',IF(COLUMN_TYPE LIKE '%unsigned%',1,0),':',"
                "IFNULL(COLUMN_DEFAULT,'<nil>'),':',IFNULL(COLUMN_COMMENT,'')) "
                f"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='{name}'")

    def index_query(name):
        return ("SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX SEPARATOR ',') FROM information_schema.STATISTICS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='{name}'")

    def index_count(name):
        return ("SELECT COUNT(*) FROM information_schema.STATISTICS "
                f"WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='{name}'")

    def verify(label, sql, expect):
        return {"assert": label, "sql": sql, "expect": expect}

    def varchar_text(length):
        return f"varchar:{length}:utf8mb4:utf8mb4_bin:NO:<nil>:"

    def expectation(sqls, verdict, coverage, statement_coverage, findings=0, gap_entries=None,
                    finding_entries=None, finding_metadata=None):
        result = {
            "exit": 0 if verdict != "reject" else 1,
            "verdict": verdict,
            "statements": len(sqls),
            "findings": findings,
            "diagnostics": 0,
            "unsupported": 0,
            "coverage": coverage,
            "statement_coverage": statement_coverage,
            "statement_sql": [sql + ";" for sql in sqls],
            "evidence_gaps": len(gap_entries or []),
            "fail_on_triggered": verdict == "reject",
            "rule_summary_loaded": 6,
            "statement_indices": list(range(len(sqls))),
        }
        if finding_entries:
            result["finding_entries"] = finding_entries
        if finding_metadata:
            result["finding_metadata"] = finding_metadata
        if gap_entries:
            result["evidence_gap_entries"] = gap_entries
        return result

    def absent_setup():
        return [{"name": "ensure t absent", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                 "verify": [verify("t absent before audit", table_query, "0")]}]

    def metadata_case(case_id, anchor, port, dialect, sqls, expect, execute, structure):
        connect = {"host": "127.0.0.1", "port": port, "user": "root", "schema": "golden"}
        if dialect == "mysql":
            connect.update(password_env="DS_T05_GOLDEN_PW", password_source="ephemeral-run-secret")
        return {"id": case_id, "anchor": anchor, "dialect": dialect,
                "sql": " ".join(sql + ";" for sql in sqls), "policy": profile,
                "args": ["--fail-on", "blocker"], "connect": connect,
                "setup": absent_setup(), "expect": expect,
                "post_verify": [verify("audit did not create t", table_query, "0")],
                "execute": execute, "structure": structure,
                "teardown": [{"name": "drop fixture", "sql": "DROP TABLE IF EXISTS t", "expect_rc": 0,
                              "verify": [verify("no residual t", table_query, "0")]}]}

    keep10 = "keep_c VARCHAR(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    keep20 = "ALTER TABLE t MODIFY COLUMN keep_c VARCHAR(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    drop_obsolete = "ALTER TABLE t DROP COLUMN obsolete"
    create_plain = f"CREATE TABLE t (id INT PRIMARY KEY, obsolete INT, {keep10})"
    create_indexed = (f"CREATE TABLE t (id INT PRIMARY KEY, obsolete INT, {keep10}, "
                      "KEY idx_existing(keep_c), UNIQUE KEY uk_id_keep(id, keep_c))")
    create_readd = ("CREATE TABLE t (id INT PRIMARY KEY, obsolete INT UNSIGNED NOT NULL DEFAULT 7 "
                    f"COMMENT 'retired', {keep10})")
    idx_keep = "CREATE INDEX idx_keep ON t(keep_c)"
    idx_removed = "CREATE INDEX ix_removed ON t(obsolete)"
    add_new = "ALTER TABLE t ADD COLUMN obsolete VARCHAR(12) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    modify_new = "ALTER TABLE t MODIFY COLUMN obsolete VARCHAR(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
    idx_readded = "CREATE INDEX idx_readded ON t(obsolete)"
    keep_def = varchar_query("keep_c")
    obsolete_def = definition_query("obsolete")
    obsolete_varchar = varchar_query("obsolete")

    def base_steps(sqls, indexed=False, failing_index=False):
        drop_verify = [
            verify("columns are id then keep_c", columns_query, "id,keep_c"),
            verify("obsolete absent after drop", column_count("obsolete"), "0"),
            verify("keep_c stays length 10", keep_def, varchar_text(10)),
            verify("primary key stays id", index_query("PRIMARY"), "id"),
        ]
        modify_verify = [
            verify("keep_c length is 20", keep_def, varchar_text(20)),
            verify("obsolete stays absent after modify", column_count("obsolete"), "0"),
            verify("columns stay id then keep_c", columns_query, "id,keep_c"),
            verify("primary key stays id after modify", index_query("PRIMARY"), "id"),
        ]
        if indexed:
            drop_verify.extend([
                verify("idx_existing stays keep_c", index_query("idx_existing"), "keep_c"),
                verify("uk_id_keep stays id then keep_c", index_query("uk_id_keep"), "id,keep_c"),
            ])
            modify_verify.extend([
                verify("idx_existing stays keep_c after modify", index_query("idx_existing"), "keep_c"),
                verify("uk_id_keep stays id then keep_c after modify", index_query("uk_id_keep"), "id,keep_c"),
            ])
        steps = [
            {"name": "driver statement 0", "sql": sqls[0], "expect_rc": 0, "verify": [
                verify("columns are id, obsolete, keep_c", columns_query, "id,obsolete,keep_c"),
                verify("keep_c starts at length 10", keep_def, varchar_text(10)),
                verify("obsolete is present", column_count("obsolete"), "1"),
                verify("primary key is id", index_query("PRIMARY"), "id")]},
            {"name": "driver statement 1", "sql": sqls[1], "expect_rc": 0, "verify": drop_verify},
            {"name": "driver statement 2", "sql": sqls[2], "expect_rc": 0, "verify": modify_verify},
        ]
        if failing_index:
            steps.append({"name": "driver statement 3", "sql": sqls[3], "expect_rc": 1,
                          "stderr_contains": ["ERROR 1072", "obsolete"], "verify": [
                              verify("rejected index leaves obsolete absent", column_count("obsolete"), "0"),
                              verify("rejected index leaves keep_c at length 20", keep_def, varchar_text(20)),
                              verify("ix_removed was not created", index_count("ix_removed"), "0"),
                              verify("columns stay id then keep_c after rejection", columns_query, "id,keep_c")]})
        else:
            steps.append({"name": "driver statement 3", "sql": sqls[3], "expect_rc": 0, "verify": [
                verify("idx_keep references keep_c", index_query("idx_keep"), "keep_c")]})
        return steps

    def base_structure(index_name, indexed=False):
        checks = [
            verify("t exists", table_query, "1"),
            verify("columns are id then keep_c", columns_query, "id,keep_c"),
            verify("obsolete absent", column_count("obsolete"), "0"),
            verify("keep_c length is 20", keep_def, varchar_text(20)),
            verify("primary key stays id", index_query("PRIMARY"), "id"),
        ]
        if indexed:
            checks.extend([
                verify("idx_existing stays keep_c", index_query("idx_existing"), "keep_c"),
                verify("uk_id_keep stays id then keep_c", index_query("uk_id_keep"), "id,keep_c"),
            ])
        if index_name == "idx_keep":
            checks.append(verify("idx_keep references keep_c", index_query("idx_keep"), "keep_c"))
        else:
            checks.append(verify("ix_removed was not created", index_count("ix_removed"), "0"))
        return checks

    def old_index_expect(sqls, schema):
        metadata = {"schema": schema, "table": "t", "index": "ix_removed", "column": "obsolete", "exists": False}
        return expectation(
            sqls, "reject", "complete", ["complete"] * 4, findings=1,
            finding_entries=[{"index": 3, "rule_id": index_rule, "level": "blocker"}],
            finding_metadata=[{"index": 3, "rule_id": index_rule, "metadata": metadata}])

    def readd_steps(sqls):
        return [
            {"name": "driver statement 0", "sql": sqls[0], "expect_rc": 0, "verify": [
                verify("columns are id, obsolete, keep_c", columns_query, "id,obsolete,keep_c"),
                verify("obsolete starts unsigned with default 7", obsolete_def, "int:1:7:retired"),
                verify("keep_c starts at length 10", keep_def, varchar_text(10)),
                verify("primary key is id", index_query("PRIMARY"), "id")]},
            {"name": "driver statement 1", "sql": sqls[1], "expect_rc": 0, "verify": [
                verify("columns are id then keep_c", columns_query, "id,keep_c"),
                verify("obsolete absent after drop", column_count("obsolete"), "0"),
                verify("keep_c stays length 10", keep_def, varchar_text(10)),
                verify("primary key stays id", index_query("PRIMARY"), "id")]},
            {"name": "driver statement 2", "sql": sqls[2], "expect_rc": 0, "verify": [
                verify("columns are id, keep_c, obsolete", columns_query, "id,keep_c,obsolete"),
                verify("readded obsolete drops the old definition", obsolete_def, "varchar:0:<nil>:"),
                verify("readded obsolete length is 12", obsolete_varchar, varchar_text(12)),
                verify("keep_c stays length 10 after readd", keep_def, varchar_text(10))]},
            {"name": "driver statement 3", "sql": sqls[3], "expect_rc": 0, "verify": [
                verify("readded obsolete length is 20", obsolete_varchar, varchar_text(20)),
                verify("readded obsolete keeps the new definition", obsolete_def, "varchar:0:<nil>:"),
                verify("columns stay id, keep_c, obsolete", columns_query, "id,keep_c,obsolete")]},
            {"name": "driver statement 4", "sql": sqls[4], "expect_rc": 0, "verify": [
                verify("idx_readded references the new obsolete", index_query("idx_readded"), "obsolete")]},
        ]

    def readd_structure():
        return [
            verify("t exists", table_query, "1"),
            verify("columns are id, keep_c, obsolete", columns_query, "id,keep_c,obsolete"),
            verify("obsolete length is 20", obsolete_varchar, varchar_text(20)),
            verify("obsolete keeps the new definition", obsolete_def, "varchar:0:<nil>:"),
            verify("primary key stays id", index_query("PRIMARY"), "id"),
            verify("idx_readded references obsolete", index_query("idx_readded"), "obsolete"),
            verify("keep_c stays length 10", keep_def, varchar_text(10)),
        ]

    metadata_cases = []
    for anchor, port in (("mysql57", 23357), ("mysql80", 23380), ("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        positive = [create_plain, drop_obsolete, keep20, idx_keep]
        metadata_cases.append(metadata_case(
            f"t05-a6-{anchor}-drop", anchor, port, dialect, positive,
            expectation(positive, "pass", "complete", ["complete"] * 4),
            base_steps(positive), base_structure("idx_keep")))
        negative = [create_plain, drop_obsolete, keep20, idx_removed]
        metadata_cases.append(metadata_case(
            f"t05-a6-{anchor}-drop-old-index", anchor, port, dialect, negative,
            old_index_expect(negative, "golden"),
            base_steps(negative, failing_index=True), base_structure("ix_removed")))
    for anchor, port in (("mysql84", 23384), ("tidb85", 24000)):
        dialect = "tidb" if anchor == "tidb85" else "mysql"
        indexed = [create_indexed, drop_obsolete, keep20, idx_keep]
        metadata_cases.append(metadata_case(
            f"t05-a6-{anchor}-unrelated-index", anchor, port, dialect, indexed,
            expectation(indexed, "pass", "complete", ["complete"] * 4),
            base_steps(indexed, indexed=True), base_structure("idx_keep", indexed=True)))
        readded = [create_readd, drop_obsolete, add_new, modify_new, idx_readded]
        metadata_cases.append(metadata_case(
            f"t05-a6-{anchor}-readd", anchor, port, dialect, readded,
            expectation(readded, "pass", "complete", ["complete"] * 5),
            readd_steps(readded), readd_structure()))

    create_gap = {"index": 0, "rule_id": create_rule, "reason_code": "unknown_table_state",
                  "required_facts": ["target_table.existence"]}
    positive = [create_plain, drop_obsolete, keep20, idx_keep]
    negative = [create_plain, drop_obsolete, keep20, idx_removed]
    offline_meta = {"schema": "", "table": "t", "index": "ix_removed", "column": "obsolete", "exists": False}
    offline_negative = expectation(
        negative, "reject", "unverified", ["unverified", "complete", "complete", "complete"], findings=1,
        gap_entries=[create_gap],
        finding_entries=[{"index": 3, "rule_id": index_rule, "level": "blocker"}],
        finding_metadata=[{"index": 3, "rule_id": index_rule, "metadata": offline_meta}])

    def cli_case(case_id, dialect, sqls, expect):
        return {"id": case_id, "dialect": dialect, "sql": " ".join(sql + ";" for sql in sqls),
                "policy": profile, "args": ["--fail-on", "blocker"], "expect": expect}

    cli_cases = [
        cli_case("t05-a6-mysql-drop-offline", "mysql", positive,
                 expectation(positive, "review", "unverified",
                             ["unverified", "complete", "complete", "complete"], gap_entries=[create_gap])),
        cli_case("t05-a6-mysql-drop-old-index-offline", "mysql", negative, offline_negative),
        cli_case("t05-a6-tidb-drop-offline", "tidb", positive,
                 expectation(positive, "review", "unverified",
                             ["unverified", "complete", "complete", "complete"], gap_entries=[create_gap])),
        cli_case("t05-a6-tidb-drop-old-index-offline", "tidb", negative, offline_negative),
    ]
    return profile, {"enable": enable}, metadata_cases, cli_cases


def t05_a6_manifest_failures(manifest):
    if manifest.get("task_id") != "T05":
        return []
    profile, policy, metadata_cases, cli_cases = t05_a6_contract()
    failures = []
    if ((manifest.get("policy") or {}).get("profiles") or {}).get(profile) != policy:
        failures.append("T05-A6 frozen six-rule profile missing or changed")
    required = manifest.get("required_case_ids") or []
    for field, specs, kind in (("metadata_cases", metadata_cases, "meta"), ("cli_cases", cli_cases, "cli")):
        for wanted in specs:
            matches = [s for s in manifest.get(field, []) if s.get("id") == wanted["id"]]
            if len(matches) != 1 or matches[0] != wanted:
                failures.append(f"T05-A6 frozen oracle changed or missing: {wanted['id']}")
            if f"T05.{kind}.{wanted['id']}" not in required:
                failures.append(f"T05-A6 required case missing: {wanted['id']}")
    return failures


# ---------------------------------------------------------------------------
# T03/T04/T05 column-position oracle migration (issue #87): the nine cli cells
# whose frozen pre-T08 expects recorded column_position as unsupported are
# bound here to the authorized post-T08 shape — independent of the manifests —
# so deleting, weakening, or re-fitting a migrated cell on the manifest side
# alone still fails validation.
# ---------------------------------------------------------------------------

POSITION_MIGRATION_COMPAT_RULE = "ddl.alter.modify_column.compatibility.require"


def position_migration_cases(task):
    """Authorized post-T08 expects for the nine position cli cells across
    T03/T04/T05. Position declarations are audited under T08, so the
    unsupported entries and diagnostics are gone everywhere. T03's default
    profile is all-rules-disabled so its MODIFY cell completes outright; the
    T04/T05 compat-isolated defaults keep MODIFY review/unverified on the
    preserved missing_source_column gap — offline audits still cannot read
    the source column, and this migration must not fabricate a provider.
    Statement SQL, dialect, args and case identity are unchanged."""
    def audited_expect(sql):
        return {"exit": 0, "verdict": "pass", "statements": 1, "findings": 0,
                "diagnostics": 0, "unsupported": 0, "coverage": "complete",
                "statement_coverage": ["complete"], "statement_sql": [sql]}

    cases = [
        {"id": "mysql-alter-add-column-position", "dialect": "mysql",
         "sql": "ALTER TABLE t ADD COLUMN c INT FIRST;", "args": ["--fail-on", "none"],
         "expect": audited_expect("ALTER TABLE t ADD COLUMN c INT FIRST;")},
        {"id": "tidb-alter-add-column-position", "dialect": "tidb",
         "sql": "ALTER TABLE t ADD COLUMN c INT AFTER id;", "args": ["--fail-on", "none"],
         "expect": audited_expect("ALTER TABLE t ADD COLUMN c INT AFTER id;")},
    ]
    modify_sql = "ALTER TABLE t MODIFY COLUMN c INT AFTER id;"
    if task == "T03":
        modify_expect = audited_expect(modify_sql)
    else:
        modify_expect = {"exit": 0, "verdict": "review", "statements": 1, "findings": 0,
                         "diagnostics": 0, "unsupported": 0, "coverage": "unverified",
                         "statement_coverage": ["unverified"], "statement_sql": [modify_sql],
                         "evidence_gaps": 1,
                         "evidence_gap_entries": [{
                             "index": 0, "rule_id": POSITION_MIGRATION_COMPAT_RULE,
                             "reason_code": "missing_source_column",
                             "required_facts": ["source_column.definition"]}]}
    cases.append({"id": "mysql-alter-modify-column-position", "dialect": "mysql",
                  "sql": modify_sql, "args": ["--fail-on", "none"], "expect": modify_expect})
    return cases


def position_migration_manifest_failures(manifest):
    task = manifest.get("task_id")
    if task not in ("T03", "T04", "T05"):
        return []
    failures = []
    required = manifest.get("required_case_ids") or []
    for wanted in position_migration_cases(task):
        matches = [s for s in manifest.get("cli_cases", []) if s.get("id") == wanted["id"]]
        if len(matches) != 1 or matches[0] != wanted:
            failures.append(f"{task} position migration oracle changed or missing: {wanted['id']}")
            continue
        if f"{task}.cli.{wanted['id']}" not in required:
            failures.append(f"{task} position migration required case missing: {wanted['id']}")
    return failures


# ---------------------------------------------------------------------------
# T06-A1 frozen oracle (issue #85): CREATE TABLE primary-key presence.
# The 32 required cases, the isolated policy profiles, and the structure
# queries are hardcoded here — independent of the manifest — so deleting or
# rewriting a case, an input SQL, a profile, or a required structure check on
# the manifest and artifact sides at once still fails validation.
# ---------------------------------------------------------------------------

T06_PK_RULE = "ddl.table.primary_key.require"
T06_PK_NN_RULE = "ddl.table.primary_key.not_null.require"
T06_DEFAULT_RULE = "ddl.column.default.require"
T06_ISOLATED_PROFILE = "t06-pk-presence-isolated"
T06_REQUIRED_FALSE_PROFILE = "t06-pk-required-false"
T06_A2_PK_NULL_PROFILE = "t06-a2-pk-nullability-isolated"
T06_A2_DEFAULT_PROFILE = "t06-a2-default-presence-isolated"
T06_NO_PK_SQL = "CREATE TABLE t (id INT);"
T06_INLINE_PK_SQL = "CREATE TABLE t (id INT PRIMARY KEY);"
T06_TABLE_PK_SQL = "CREATE TABLE t (id INT, PRIMARY KEY (id));"
T06_A2_COMPOSITE_PK_SQL = "CREATE TABLE t (a INT, spare INT, b INT, PRIMARY KEY (b,a));"
T06_A2_NULL_TABLE_SQL = "CREATE TABLE t (id INT NULL, PRIMARY KEY (id));"
T06_A2_NULL_INLINE_SQL = "CREATE TABLE t (id INT NULL PRIMARY KEY);"
T06_A2_NO_DEFAULT_SQL = "CREATE TABLE t (c INT);"
T06_A2_DEFAULT_NULL_SQL = "CREATE TABLE t (c INT DEFAULT NULL);"
T06_BASELINE_SQL = (
    "CREATE TABLE golden_t (id INT PRIMARY KEY); "
    "ALTER TABLE golden_t ADD COLUMN c INT; DROP TABLE golden_t;"
)
T06_BASELINE_STATEMENTS = [
    "CREATE TABLE golden_t (id INT PRIMARY KEY);",
    "ALTER TABLE golden_t ADD COLUMN c INT;",
    "DROP TABLE golden_t;",
]

T06_TABLE_COUNT = (
    "SELECT COUNT(*) FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_COLUMN_COUNT = (
    "SELECT COUNT(*) FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_COLUMN_ROW = (
    "SELECT CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, ORDINAL_POSITION, IS_NULLABLE) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' ORDER BY ORDINAL_POSITION"
)
T06_PK_CONSTRAINT = (
    "SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND CONSTRAINT_TYPE='PRIMARY KEY'"
)
T06_PK_PARTS = (
    "SELECT COUNT(*) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'"
)
T06_PK_MEMBER = (
    "SELECT CONCAT_WS(':', COLUMN_NAME, SEQ_IN_INDEX) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY' "
    "ORDER BY SEQ_IN_INDEX"
)
T06_ENGINE = (
    "SELECT ENGINE FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
# Ordered single-row shapes keep multi-column/multi-member assertions scalar.
T06_A2_COLUMN_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, ORDINAL_POSITION, IS_NULLABLE) "
    "ORDER BY ORDINAL_POSITION) FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A2_PK_MEMBERS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, SEQ_IN_INDEX) "
    "ORDER BY SEQ_IN_INDEX) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME='PRIMARY'"
)
# MySQL 8.0/8.4 only: the server could add an invisible PK silently. Recording
# these variables proves none was generated; a generated GIPK would also be
# caught by the structure oracle (id would not be the sole column member).
T06_GIPK_FACTS = {
    "sql_require_primary_key": "OFF",
    "sql_generate_invisible_primary_key": "OFF",
    "show_gipk_in_create_table_and_information_schema": "ON",
}

# T06-A3 (issue #85): SQL DEFAULT NULL typed-identity fix. The CLI matrix
# reuses the A2 default-presence profile; the three-statement drop path gets
# its own isolated four-rule profile so no other rule can mask the seam.
T06_A3_DROP_PROFILE = "t06-a3-null-drop-state-isolated"
T06_A3_NO_DEFAULT_SQL = "CREATE TABLE t (c VARCHAR(8));"
T06_A3_SQL_NULL_SQL = "CREATE TABLE t (c VARCHAR(8) DEFAULT NULL);"
T06_A3_TEXT_NULL_SQL = "CREATE TABLE t (c VARCHAR(8) DEFAULT 'NULL');"
T06_A3_TEXT_NIL_SQL = "CREATE TABLE t (c VARCHAR(8) DEFAULT '<nil>');"
T06_A3_MATRIX_SQL = (
    "CREATE TABLE t (a VARCHAR(8), b VARCHAR(8) DEFAULT NULL, "
    "c VARCHAR(8) DEFAULT 'NULL', d VARCHAR(8) DEFAULT '<nil>');"
)
T06_A3_DROP_STATEMENTS = [
    "CREATE TABLE t (id INT PRIMARY KEY, obsolete INT, keep_c VARCHAR(8) DEFAULT NULL);",
    "ALTER TABLE t DROP COLUMN obsolete;",
    "CREATE INDEX idx_keep ON t(keep_c);",
]
T06_A3_DROP_STATE_SQL = " ".join(T06_A3_DROP_STATEMENTS)
# One ordered row pins every column's NULL flag plus the raw bytes of any
# non-NULL default: `a:1,-`/`b:1,-` are SQL NULL, `c`/`d` carry HEX output so
# a string literal can never masquerade as the null datum.
T06_A3_DEFAULT_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, COLUMN_DEFAULT IS NULL, "
    "IFNULL(HEX(COLUMN_DEFAULT),'-')) ORDER BY ORDINAL_POSITION) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A3_KEEPC_COLUMN = (
    "SELECT CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, CHARACTER_MAXIMUM_LENGTH, "
    "IS_NULLABLE, COLUMN_DEFAULT IS NULL) FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='keep_c'"
)
# BINARY ordering keeps PRIMARY ahead of idx_keep on every anchor: MySQL's
# information_schema columns carry a case-insensitive collation while TiDB
# compares bytes, so a plain ORDER BY INDEX_NAME forks by engine.
T06_A3_INDEX_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', INDEX_NAME, COLUMN_NAME, SEQ_IN_INDEX) "
    "ORDER BY BINARY INDEX_NAME, SEQ_IN_INDEX) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)

# T06-A4 (issue #85): provider default-identity fix. The physical CREATE lives
# in setup — the audited SQL is only DROP COLUMN + CREATE INDEX — so the live
# information_schema snapshot (not the input AST) is what feeds the ordered
# drop-column state. That is what exercises the mysql/tidb provider fix:
# stored literal 'NULL' must not masquerade as SQL NULL.
T06_A4_PROFILE = "t06-a4-provider-defaults-isolated"
T06_A4_TABLE = "t06_a4_defaults"
T06_A4_SETUP_AB_SQL = (
    "CREATE TABLE t06_a4_defaults (id INT PRIMARY KEY, a VARCHAR(8), "
    "b VARCHAR(8) DEFAULT NULL, c VARCHAR(8) DEFAULT 'NULL', "
    "d VARCHAR(8) DEFAULT '<nil>');"
)
# The C control initial state only differs in column c's declaration:
# DEFAULT NULL instead of the 'NULL' string literal.
T06_A4_SETUP_C_SQL = (
    "CREATE TABLE t06_a4_defaults (id INT PRIMARY KEY, a VARCHAR(8), "
    "b VARCHAR(8) DEFAULT NULL, c VARCHAR(8) DEFAULT NULL, "
    "d VARCHAR(8) DEFAULT '<nil>');"
)
T06_A4_DROP_D_STATEMENTS = [
    "ALTER TABLE t06_a4_defaults DROP COLUMN d;",
    "CREATE INDEX idx_b ON t06_a4_defaults(b);",
]
T06_A4_DROP_C_STATEMENTS = [
    "ALTER TABLE t06_a4_defaults DROP COLUMN c;",
    "CREATE INDEX idx_b ON t06_a4_defaults(b);",
]
T06_A4_DROP_D_SQL = "\n".join(T06_A4_DROP_D_STATEMENTS)
T06_A4_DROP_C_SQL = "\n".join(T06_A4_DROP_C_STATEMENTS)
T06_A4_TABLE_COUNT = (
    "SELECT COUNT(*) FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults'"
)
T06_A4_COLUMN_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, ORDINAL_POSITION, IS_NULLABLE) "
    "ORDER BY ORDINAL_POSITION) FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults'"
)
# The frozen oracle covers the four varchar probes only; id carries no default
# in any variant and is pinned separately via the column-order and PRIMARY
# member queries. `1` = COLUMN_DEFAULT IS NULL, `-` is only this query's
# unambiguous display for the SQL NULL datum, not a stored value.
T06_A4_DEFAULT_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, COLUMN_DEFAULT IS NULL, "
    "IFNULL(HEX(COLUMN_DEFAULT),'-')) ORDER BY ORDINAL_POSITION) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults' "
    "AND COLUMN_NAME <> 'id'"
)
T06_A4_PK_MEMBER = (
    "SELECT CONCAT_WS(':', COLUMN_NAME, SEQ_IN_INDEX) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults' AND INDEX_NAME='PRIMARY' "
    "ORDER BY SEQ_IN_INDEX"
)
T06_A4_INDEX_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', INDEX_NAME, COLUMN_NAME, SEQ_IN_INDEX) "
    "ORDER BY BINARY INDEX_NAME, SEQ_IN_INDEX) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults'"
)
T06_A4_IDX_B_COUNT = (
    "SELECT COUNT(*) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t06_a4_defaults' "
    "AND INDEX_NAME='idx_b'"
)
# Frozen oracle rows (issue #85): A/B initial defaults store literal 'NULL' on
# c; the C control stores SQL NULL. Mid-drop rows drop one probe each.
T06_A4_SETUP_COLUMNS = "id:int:1:NO,a:varchar:2:YES,b:varchar:3:YES,c:varchar:4:YES,d:varchar:5:YES"
T06_A4_SETUP_DEFAULTS_AB = "a:1:-,b:1:-,c:0:4E554C4C,d:0:3C6E696C3E"
T06_A4_SETUP_DEFAULTS_C = "a:1:-,b:1:-,c:1:-,d:0:3C6E696C3E"
T06_A4_AFTER_DROP_D_COLUMNS = "id:int:1:NO,a:varchar:2:YES,b:varchar:3:YES,c:varchar:4:YES"
T06_A4_AFTER_DROP_C_COLUMNS = "id:int:1:NO,a:varchar:2:YES,b:varchar:3:YES,d:varchar:4:YES"
T06_A4_AFTER_DROP_D_DEFAULTS_AB = "a:1:-,b:1:-,c:0:4E554C4C"
T06_A4_AFTER_DROP_C_DEFAULTS_AB = "a:1:-,b:1:-,d:0:3C6E696C3E"
T06_A4_AFTER_DROP_D_DEFAULTS_C = "a:1:-,b:1:-,c:1:-"
T06_A4_FINAL_INDEXES = "PRIMARY:id:1,idx_b:b:1"

# T06-A5 (issue #85): declared CHAR/VARCHAR length vs policy threshold.
# The rules compare the declared character count — never bytes, stored data,
# or an index/row-size limit — so every case pins the policy boundary at
# N∈{7,8,9} under limit=8, and the anchored metadata cases pin the catalog's
# two independent length fields (CHARACTER_MAXIMUM_LENGTH=N characters,
# CHARACTER_OCTET_LENGTH=4*N bytes under utf8mb4).
T06_A5_CHAR_PROFILE = "t06-a5-char-length-isolated"
T06_A5_VARCHAR_PROFILE = "t06-a5-varchar-length-isolated"
T06_A5_CHAR_RULE = "ddl.column.char.max_length"
T06_A5_VARCHAR_RULE = "ddl.column.varchar.max_length"
T06_A5_CHAR_MESSAGE = 'char column "c" must not exceed 8 characters'
T06_A5_VARCHAR_MESSAGE = 'varchar column "c" must not exceed 8 characters'


def t06_a5_sql(keyword, n, anchored):
    if anchored:
        return (f"CREATE TABLE t (c {keyword}({n}) "
                "CHARACTER SET utf8mb4 COLLATE utf8mb4_bin);")
    return f"CREATE TABLE t (c {keyword}({n}));"


T06_A5_LENGTH_PAIR = (
    "SELECT CONCAT_WS(':', CHARACTER_MAXIMUM_LENGTH, CHARACTER_OCTET_LENGTH) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"
)
T06_A5_CHARSET = (
    "SELECT CONCAT_WS(':', CHARACTER_SET_NAME, COLLATION_NAME) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"
)

# T06-A7 (issue #85): column charset/collation isolation plus the new
# table-level COLLATE allowlist. The column rules stay untouched — the
# proof isolates each of the three on its own profile; the table rule
# reads the declared table option and is a team policy boundary, never a
# native collation catalog check.
T06_A7_CS_PROFILE = "t06-a7-column-charset-isolated"
T06_A7_CC_PROFILE = "t06-a7-column-collation-isolated"
T06_A7_CM_PROFILE = "t06-a7-column-match-isolated"
T06_A7_TC_PROFILE = "t06-a7-table-collation-optional"
T06_A7_TCR_PROFILE = "t06-a7-table-collation-required"
T06_A7_CS_RULE = "ddl.column.charset.allowlist"
T06_A7_CC_RULE = "ddl.column.collation.allowlist"
T06_A7_CM_RULE = "ddl.column.charset_collation.match.require"
T06_A7_TC_RULE = "ddl.table.collation.allowlist"
T06_A7_CS_MESSAGE = 'column "c" uses unsupported charset "latin1"'
T06_A7_CC_MESSAGE = 'column "c" uses unsupported collation "utf8mb4_general_ci"'
T06_A7_CM_TOGETHER_MESSAGE = (
    'column "c" must specify charset and collation together'
)
T06_A7_CM_MISMATCH_MESSAGE = (
    'column "c" collation "latin1_swedish_ci" must match charset "utf8mb4"'
)
T06_A7_CM_MISMATCH_ANCHOR_MESSAGE = (
    'column "c" collation "latin1_bin" must match charset "utf8mb4"'
)
T06_A7_TC_MESSAGE = "table collation must be one of [utf8mb4_bin]"
T06_A7_TABLE_COLLATION = (
    "SELECT TABLE_COLLATION FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)


def t06_a7_column_sql(declared):
    if declared:
        return "CREATE TABLE t (c VARCHAR(16) " + declared + ");"
    return "CREATE TABLE t (c VARCHAR(16));"

# T06-A8 (issue #85): comment declaration fidelity. Column.Comment stores the
# parser-decoded string content (no SQL quote wrapping), the table comment
# max_length rule counts Unicode code points (utf8.RuneCountInString), and the
# derived CREATE shape carries Table.Comment. The anchored cases pin the raw
# stored comment plus its CHAR_LENGTH/OCTET_LENGTH/HEX triple so a missing row
# or a NULL can never pass as an empty string, and SET NAMES utf8mb4 makes the
# multibyte delivery encoding an explicit recorded fact.
T06_A8_TABLE_PROFILE = "t06-a8-table-comment-required"
T06_A8_COLUMN_PROFILE = "t06-a8-column-comment-required"
T06_A8_LENGTH_PROFILE = "t06-a8-table-comment-length"
T06_A8_TABLE_RULE = "ddl.table.comment.require"
T06_A8_COLUMN_RULE = "ddl.column.comment.require"
T06_A8_LENGTH_RULE = "ddl.table.comment.max_length"
T06_A8_TABLE_MESSAGE = "table comment is required"
T06_A8_COLUMN_MESSAGE = 'column "c" must include a comment'
T06_A8_LENGTH_MESSAGE = "table comment must not exceed 8 characters"
T06_A8_TABLE_COMMENT_STATS = (
    "SELECT CONCAT_WS(':', CHAR_LENGTH(TABLE_COMMENT), "
    "OCTET_LENGTH(TABLE_COMMENT), HEX(TABLE_COMMENT)) "
    "FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A8_COLUMN_COMMENT_STATS = (
    "SELECT CONCAT_WS(':', CHAR_LENGTH(COLUMN_COMMENT), "
    "OCTET_LENGTH(COLUMN_COMMENT), HEX(COLUMN_COMMENT)) "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"
)
T06_A8_TABLE_COMMENT_RAW = (
    "SET NAMES utf8mb4; SELECT TABLE_COMMENT FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A8_COLUMN_COMMENT_RAW = (
    "SET NAMES utf8mb4; SELECT COLUMN_COMMENT FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND COLUMN_NAME='c'"
)
T06_A8_DELIVER_CHARSET = "SET NAMES utf8mb4; SELECT @@character_set_client; "

# T06-A9 (issue #85): explicit audit-time-column roles. The rule recognizes
# roles from typed facts — time-like type + DefaultIsCurrentTimestamp, plus
# OnUpdateCurrentTimestamp for the updated role — never from column names.
# The anchored oracle does not compare version-rendered catalog text for the
# temporal attributes: it asserts semantic booleans computed in SQL (a frozen
# lowercased CURRENT_TIMESTAMP whitelist for the default, a normalized EXTRA
# for the ON UPDATE marker) while a raw ordered column row is still recorded
# for human inspection. fsp stays 0 throughout; `current_timestamp(3)` or any
# unknown rendering fails the whitelist by construction.
T06_A9_PROFILE = "t06-a9-audit-columns-isolated"
T06_A9_RULE = "ddl.table.audit_columns.require"
T06_A9_CREATED_MESSAGE = (
    "table should include a created-time audit column with DEFAULT CURRENT_TIMESTAMP"
)
T06_A9_UPDATED_MESSAGE = (
    "table should include an updated-time audit column "
    "with DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP"
)
# Ordered column identity is deterministic across anchors: DATA_TYPE and
# IS_NULLABLE render identically on all four, and DATETIME_PRECISION is 0 for
# the declared DATETIME columns and NULL (pinned as '-') for INT.
T06_A9_COLUMN_LIST = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, "
    "ORDINAL_POSITION, IS_NULLABLE, IFNULL(DATETIME_PRECISION,'-')) "
    "ORDER BY ORDINAL_POSITION) FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
# Raw rows are recorded verbatim (execute observation step) — never asserted
# — so per-version catalog rendering stays inspectable without relaxing the
# semantic oracle.
T06_A9_COLUMN_RAW_ROWS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, DATA_TYPE, "
    "ORDINAL_POSITION, IS_NULLABLE, COALESCE(DATETIME_PRECISION,'<null>'), "
    "COALESCE(COLUMN_DEFAULT,'<null>'), EXTRA) ORDER BY ORDINAL_POSITION "
    "SEPARATOR '|') FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)


def t06_a9_column_default_ok(column):
    """Semantic boolean: the stored default is a frozen zero-precision
    CURRENT_TIMESTAMP spelling (SQL NULL, literals, fsp>0 and unknown
    expressions all fail)."""
    return (
        "SELECT LOWER(COALESCE(COLUMN_DEFAULT,'<null>')) IN "
        "('current_timestamp','current_timestamp()','current_timestamp(0)') "
        "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
        f"AND TABLE_NAME='t' AND COLUMN_NAME='{column}'"
    )


T06_A9_EXTRA_CREATED_WHITELIST = ("", "default_generated")
T06_A9_EXTRA_UPDATED_WHITELIST = (
    "on update current_timestamp",
    "on update current_timestamp()",
    "on update current_timestamp(0)",
    "default_generated on update current_timestamp",
    "default_generated on update current_timestamp()",
    "default_generated on update current_timestamp(0)",
)
# Distinctive marker emitted for any EXTRA text outside the frozen
# whitelist — it cannot satisfy either audit-column role, so malformed or
# unknown catalog text can never be "repaired" into a passing shape.
T06_A9_EXTRA_SENTINEL = "<unrecognized-extra>"


def t06_a9_extra_case(expr):
    """CASE folding an EXTRA value into the frozen role marker: '' for a
    created column, 'on update current_timestamp' for an updated column,
    and the sentinel for everything else. The complete lower-cased text
    must match a whitelist entry exactly — no substring deletion, token
    removal, or whitespace merging ever rewrites unknown text. The
    comparison is byte-exact: both sides are CAST(... AS BINARY) after
    case folding, so PAD SPACE collations (e.g. the utf8mb3_general_ci
    that MySQL gives information_schema.COLUMNS.EXTRA) can never equate a
    trailing-space input with a whitelist entry."""
    value = f"CAST(LOWER({expr}) AS BINARY)"
    created = "(" + ",".join(
        f"CAST('{v}' AS BINARY)" for v in T06_A9_EXTRA_CREATED_WHITELIST) + ")"
    updated = "(" + ",".join(
        f"CAST('{v}' AS BINARY)" for v in T06_A9_EXTRA_UPDATED_WHITELIST) + ")"
    return (
        f"CASE WHEN {value} IN {created} THEN '' "
        f"WHEN {value} IN {updated} THEN 'on update current_timestamp' "
        f"ELSE '{T06_A9_EXTRA_SENTINEL}' END"
    )


def t06_a9_extra_normalized(column):
    """Stored EXTRA of a DATETIME column folded through the strict
    whitelist CASE — the same expression the literal control SELECTs."""
    return (
        "SELECT " + t06_a9_extra_case("EXTRA") + " "
        "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
        f"AND TABLE_NAME='t' AND COLUMN_NAME='{column}'"
    )


# Read-only scalar control: the whitelist CASE over fixed literals —
# every legal spelling for both roles, then a battery of malformed texts
# that substring-replacement oracles used to accept. The same CASE
# expression as t06_a9_extra_normalized is applied to each literal. The
# last four entries each carry exactly one trailing U+0020: under PAD
# SPACE collations (the catalog EXTRA collation on the MySQL anchors)
# they used to compare equal to a whitelist entry — the byte-exact CASE
# must still reject them.
T06_A9_EXTRA_LITERALS = (
    "", "default_generated", "DEFAULT_GENERATED",
    "on update current_timestamp",
    "ON UPDATE CURRENT_TIMESTAMP()",
    "on update current_timestamp(0)",
    "default_generated on update current_timestamp",
    "default_generated ON UPDATE current_timestamp()",
    "default_generated on update current_timestamp(0)",
    "DEFAULT_GENERATED()",
    "DEFAULT_GENERATEDDEFAULT_GENERATED",
    "()",
    "on update CURRENT_TIMESTAMP(0)()",
    "on update current_default_generatedtimestamp",
    "on update curr()ent_timestamp",
    "on update current_timestamp(3)",
    "stored generated",
    " ",
    "default_generated ",
    "on update current_timestamp ",
    "default_generated on update current_timestamp(0) ",
)
T06_A9_EXTRA_LITERAL_SQL = (
    "SELECT CONCAT_WS('|',"
    + ",".join(
        t06_a9_extra_case("NULL" if lit is None else "'" + lit + "'")
        for lit in (*T06_A9_EXTRA_LITERALS, None))
    + ")"
)


def t06_a9_extra_literal_expect():
    """Frozen CONCAT_WS output for the literal control — computed from
    the same whitelist constants the CASE expression embeds."""
    parts = []
    for lit in T06_A9_EXTRA_LITERALS:
        lowered = lit.lower()
        if lowered in T06_A9_EXTRA_CREATED_WHITELIST:
            parts.append("")
        elif lowered in T06_A9_EXTRA_UPDATED_WHITELIST:
            parts.append("on update current_timestamp")
        else:
            parts.append(T06_A9_EXTRA_SENTINEL)
    parts.append(T06_A9_EXTRA_SENTINEL)  # SQL NULL literal
    return "|".join(parts)


# T06-A9-R2 catalog-context control: folding the stored EXTRA through the
# same CASE must stay byte-exact even when the input carries the catalog
# column's own (possibly PAD SPACE) collation. Appending one U+0020 to the
# real stored EXTRA — CONCAT(EXTRA,' ') — must always yield the sentinel;
# under the pre-BINARY oracle PAD SPACE made it silently match a whitelist
# entry. The GROUP_CONCAT names every existing time column so a missing
# row, a SQL NULL, or an empty result can never pass as a rejection.
T06_A9_PAD_CONTEXT_SQL = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, "
    + t06_a9_extra_case("CONCAT(EXTRA,' ')")
    + ") ORDER BY ORDINAL_POSITION SEPARATOR '|') "
    "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
    "AND TABLE_NAME='t' AND COLUMN_NAME IN ('created_at','updated_at')"
)
T06_A9_PAD_CONTEXT_ASSERT = "extra trailing-space catalog context"


def t06_a9_pad_context_expect(roles):
    """Frozen oracle for the catalog-context control: every existing time
    column of this case, in ordinal order, tagged with the sentinel."""
    return "|".join(f"{column}:{T06_A9_EXTRA_SENTINEL}"
                    for column, _ in roles)


# Observation (never asserted): the real stored EXTRA with its catalog
# charset/collation, the collation the concatenated probe expression
# actually carries, the concatenated bytes, and the folded CASE result.
# Recording COLLATION(CONCAT(EXTRA,' ')) proves the probe really ran in
# the catalog column's comparison context rather than a session NO PAD
# literal context.
T06_A9_PAD_CONTEXT_OBS = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, "
    "COALESCE(HEX(EXTRA),'<null>'), CHARSET(EXTRA), COLLATION(EXTRA), "
    "COLLATION(CONCAT(EXTRA,' ')), HEX(CONCAT(EXTRA,' ')), "
    + t06_a9_extra_case("CONCAT(EXTRA,' ')")
    + ") ORDER BY ORDINAL_POSITION SEPARATOR '|') "
    "FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' "
    "AND TABLE_NAME='t' AND COLUMN_NAME IN ('created_at','updated_at')"
)
T06_A9_PAD_CONTEXT_OBS_NAME = "extra pad-space context observation"

# T06-A10 (issue #85): AUTO_INCREMENT declaration and init-value proof. The
# two frozen rules stay byte-distinct facts: Column.AutoIncrement is the
# column attribute, DDL.Options["auto_increment"] is the explicit table
# option text — neither may fabricate the other.
T06_A10_PK_PROFILE = "t06-a10-pk-auto-increment-isolated"
T06_A10_INIT_PROFILE = "t06-a10-init-value-isolated"
T06_A10_PK_RULE = "ddl.table.primary_key.auto_increment.require"
T06_A10_INIT_RULE = "ddl.table.auto_increment.init_value.require"

T06_A10_PK_AUTO_SQL = (
    "CREATE TABLE t (id BIGINT AUTO_INCREMENT PRIMARY KEY);")
T06_A10_PK_NO_AUTO_SQL = "CREATE TABLE t (id BIGINT PRIMARY KEY);"
T06_A10_COMPOSITE_SQL = (
    "CREATE TABLE t (id BIGINT NOT NULL, tenant_id INT NOT NULL, "
    "PRIMARY KEY (id, tenant_id));")
T06_A10_INIT_MATCH_SQL = (
    "CREATE TABLE t (id BIGINT AUTO_INCREMENT PRIMARY KEY) AUTO_INCREMENT=8;")
T06_A10_INIT_MISMATCH_SQL = (
    "CREATE TABLE t (id BIGINT AUTO_INCREMENT PRIMARY KEY) AUTO_INCREMENT=9;")

T06_A10_PK_FINDING = {
    "rule_id": T06_A10_PK_RULE,
    "message": 'primary key column "id" must use auto_increment',
    "metadata": {"table": "t", "column": "id", "type": "bigint(20)"},
}
T06_A10_INIT_FINDING = {
    "rule_id": T06_A10_INIT_RULE,
    "message": "table auto_increment init value must be 8",
    "metadata": {"table": "t", "required_value": 8, "actual_value": 9},
}


def t06_a10_extra_exact(column, want):
    """Byte-exact EXTRA comparison under the catalog column's own collation:
    CAST(LOWER(EXTRA) AS BINARY) = CAST('<want>' AS BINARY) with no fixed
    length. A missing row yields no output and NULL yields '0', so neither
    can launder as an empty-string match. This role checks the literal
    'auto_increment' marker or the exact empty value — it never reuses the
    A9 time-role whitelist, which is a different semantic."""
    return (
        "SELECT CASE WHEN CAST(LOWER(EXTRA) AS BINARY) = "
        f"CAST('{want}' AS BINARY) THEN '1' ELSE '0' END "
        "FROM information_schema.COLUMNS "
        "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' "
        f"AND COLUMN_NAME='{column}'"
    )


T06_A10_EXTRA_RAW = (
    "SELECT GROUP_CONCAT(CONCAT_WS(':', COLUMN_NAME, "
    "COALESCE(HEX(EXTRA),'<null>'), CHARSET(EXTRA), COLLATION(EXTRA)) "
    "ORDER BY ORDINAL_POSITION SEPARATOR '|') "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A10_EXTRA_RAW_NAME = "column extra raw observation"
# Catalog allocator state is recorded verbatim, never compared to the input
# declaration: 'value:<digits>' is the observed catalog counter (layer 2),
# not the declared init value (layer 1) or the next allocated id (layer 3).
T06_A10_ALLOCATOR_OBS = (
    "SELECT CONCAT('allocator|', TABLE_SCHEMA, '|', TABLE_NAME, '|', "
    "CASE WHEN AUTO_INCREMENT IS NULL THEN 'null' "
    "ELSE CONCAT('value:', CAST(AUTO_INCREMENT AS CHAR)) END) AS observation "
    "FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A10_ALLOCATOR_OBS_NAME = "allocator state observation"
T06_A10_SHOW_CREATE_OBS = "SHOW CREATE TABLE golden.t"
T06_A10_SHOW_CREATE_OBS_NAME = "show create observation"
# Fixed client-side headers observed on all four anchors: the batch client
# prints the select expression / alias as the first line, then exactly one
# data record. Only these known headers may be skipped — an arbitrary first
# line can never masquerade as a table header.
T06_A10_EXTRA_RAW_HEADER = (
    T06_A10_EXTRA_RAW.removeprefix("SELECT ").split(" FROM ", 1)[0])
T06_A10_ALLOCATOR_OBS_HEADER = "observation"
T06_A10_SHOW_CREATE_HEADER = "Table\tCreate Table"
T06_A10_NO_SECONDARY = (
    "SELECT COUNT(*) FROM information_schema.STATISTICS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME<>'PRIMARY'"
)

# T06-A11 (issue #85): single-member primary-key BIGINT/UNSIGNED policies on
# ordinary CREATE TABLE. Two single-rule isolations — BIGINT judges the bound
# member's base type only and never requires UNSIGNED; UNSIGNED judges
# Column.Unsigned only and never requires BIGINT or AUTO_INCREMENT. The
# composite roles record "skip" semantics (the member-count gate evaluates no
# member), never "all members satisfy"; the off roles reuse the
# all-rules-disabled default profile and are distinct from required=false.
T06_A11_BIGINT_PROFILE = "t06-a11-pk-bigint-isolated"
T06_A11_UNSIGNED_PROFILE = "t06-a11-pk-unsigned-isolated"
T06_A11_BIGINT_RULE = "ddl.table.primary_key.bigint.require"
T06_A11_UNSIGNED_RULE = "ddl.table.primary_key.unsigned.require"

T06_A11_BIGINT_PASS_SQL = "CREATE TABLE t (id BIGINT PRIMARY KEY);"
T06_A11_BIGINT_REJECT_SQL = "CREATE TABLE t (id INT PRIMARY KEY);"
T06_A11_BIGINT_COMPOSITE_SQL = (
    "CREATE TABLE t (id INT NOT NULL, tenant_id INT NOT NULL, "
    "PRIMARY KEY (id, tenant_id));")
T06_A11_UNSIGNED_PASS_SQL = "CREATE TABLE t (id BIGINT UNSIGNED PRIMARY KEY);"
T06_A11_UNSIGNED_REJECT_SQL = "CREATE TABLE t (id BIGINT PRIMARY KEY);"
T06_A11_UNSIGNED_COMPOSITE_SQL = (
    "CREATE TABLE t (id BIGINT NOT NULL, tenant_id INT NOT NULL, "
    "PRIMARY KEY (id, tenant_id));")

T06_A11_BIGINT_FINDING = {
    "rule_id": T06_A11_BIGINT_RULE,
    "message": 'primary key column "id" must use bigint',
    "metadata": {"table": "t", "column": "id", "type": "int(11)"},
}
T06_A11_UNSIGNED_FINDING = {
    "rule_id": T06_A11_UNSIGNED_RULE,
    "message": 'primary key column "id" must be unsigned',
    "metadata": {"table": "t", "column": "id", "type": "bigint(20)"},
}

# Anchored COLUMN_TYPE oracle: a finite complete-form whitelist per role,
# compared byte-exact after lower() under the catalog column's own collation —
# never "contains bigint", never an absence-of-unsigned heuristic, and never
# forced equal to the parser's rendered Type text. NULL, a wrong width, a
# zerofill suffix, or any unknown complete form fails the oracle.
T06_A11_COLUMN_TYPE_WHITELISTS = {
    "bigint-pass": ("bigint", "bigint(20)"),
    "bigint-reject": ("int", "int(11)"),
    "unsigned-pass": ("bigint unsigned", "bigint(20) unsigned"),
    "unsigned-reject": ("bigint", "bigint(20)"),
}


def t06_a11_column_type_exact(column, role):
    """Finite-whitelist COLUMN_TYPE comparison for one T06-A11 role:
    CAST(LOWER(COLUMN_TYPE) AS BINARY) IN (CAST('<form>' AS BINARY), ...) with
    no fixed length. A missing row yields no output and NULL or an out-of-
    whitelist rendering yields '0', so neither can launder as a pass."""
    members = ", ".join(
        f"CAST('{form}' AS BINARY)"
        for form in T06_A11_COLUMN_TYPE_WHITELISTS[role])
    return (
        "SELECT CASE WHEN CAST(LOWER(COLUMN_TYPE) AS BINARY) "
        f"IN ({members}) THEN '1' ELSE '0' END "
        "FROM information_schema.COLUMNS "
        "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' "
        f"AND COLUMN_NAME='{column}'"
    )


# Bounded read-only catalog observation for A11: one record per stored column
# carrying schema/table/name, DATA_TYPE, ordinal, nullability, and the raw
# COLUMN_TYPE/EXTRA bytes as HEX so unsigned/zerofill/width renderings stay
# verbatim. Recorded observation only — never declaration provenance.
T06_A11_TYPE_OBS = (
    "SELECT CONCAT('type|', TABLE_SCHEMA, '|', TABLE_NAME, '|', "
    "COLUMN_NAME, '|', DATA_TYPE, '|', ORDINAL_POSITION, '|', IS_NULLABLE, "
    "'|', HEX(COLUMN_TYPE), '|', HEX(EXTRA)) AS observation "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' "
    "ORDER BY ORDINAL_POSITION"
)
T06_A11_TYPE_OBS_NAME = "column type raw observation"
T06_A11_TYPE_OBS_HEADER = "observation"

# T06-A12 (issue #85): ordinary CREATE TABLE non-PK-column NOT NULL policy,
# the allow_time_null exemption, and per-column finding attribution. Three
# single-rule isolations at blocker: strict (required=true,
# allow_time_null=false), time-allow (required=true, allow_time_null=true),
# and not-required (required=false — loaded but inapplicable, distinct from
# the all-rules-disabled control which never loads the rule). The shipped
# defaults (warning, required=true, allow_time_null=true) stay untouched.
# DATETIME and TEXT are the two exemption representatives — this slice never
# claims the full time-like/blob-text-like type matrix.
T06_A12_STRICT_PROFILE = "t06-a12-not-null-strict-isolated"
T06_A12_TIME_ALLOW_PROFILE = "t06-a12-not-null-time-allow-isolated"
T06_A12_NOT_REQUIRED_PROFILE = "t06-a12-not-null-not-required-isolated"
T06_A12_RULE = "ddl.column.not_null.require"

T06_A12_NULLABLE_SQL = "CREATE TABLE t (c INT);"
T06_A12_NOT_NULL_SQL = "CREATE TABLE t (c INT NOT NULL);"
T06_A12_TIME_SQL = "CREATE TABLE t (c DATETIME NULL);"
T06_A12_TEXT_SQL = "CREATE TABLE t (payload TEXT);"
T06_A12_MIXED_SQL = (
    "CREATE TABLE t (ordinary INT, time_c DATETIME NULL, payload TEXT);")

T06_A12_ORDINARY_FINDING = {
    "rule_id": T06_A12_RULE,
    "message": 'column "c" should be declared NOT NULL',
    "metadata": {"table": "t", "column": "c", "type": "int(11)"},
}
T06_A12_TIME_FINDING = {
    "rule_id": T06_A12_RULE,
    "message": 'column "c" should be declared NOT NULL',
    "metadata": {"table": "t", "column": "c", "type": "datetime"},
}
T06_A12_MIXED_FINDING = {
    "rule_id": T06_A12_RULE,
    "message": 'column "ordinary" should be declared NOT NULL',
    "metadata": {"table": "t", "column": "ordinary", "type": "int(11)"},
}

# Ordered column-set oracle (issue #85 T06-A12): one GROUP_CONCAT row binds
# schema/table/name/DATA_TYPE/ordinal/IS_NULLABLE per stored column — the
# whole set, in ordinal order, never an aggregated row count alone. A
# missing, reordered, or re-typed column breaks the string; the independent
# COUNT(*) verify keeps an empty set from laundering as a NULL concat.
T06_A12_COLUMN_SET = (
    "SELECT GROUP_CONCAT(CONCAT(TABLE_SCHEMA, ':', TABLE_NAME, ':', "
    "COLUMN_NAME, ':', DATA_TYPE, ':', ORDINAL_POSITION, ':', IS_NULLABLE) "
    "ORDER BY ORDINAL_POSITION SEPARATOR '|') "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)


# T06-A13 (issue #85): five ordinary CREATE TABLE type-family forbid
# policies, each isolated at blocker under its own on/false profile pair.
# The mixed input carries matching and non-matching columns in one table so
# every role pins per-column attribution — blob/text never absorbs c_json,
# timestamp never absorbs c_datetime, and the two float/double findings keep
# their independent shapes.
T06_A13_MIXED_SQL = (
    "CREATE TABLE t (c_blob BLOB, c_text TEXT, c_json JSON, c_bit BIT(1), "
    "c_float FLOAT, c_double DOUBLE, c_timestamp TIMESTAMP NULL, "
    "c_datetime DATETIME NULL, c_int INT);")
T06_A13_SAFE_SQL = (
    "CREATE TABLE t (c_int INT, c_string VARCHAR(8), c_datetime DATETIME NULL);")

# family key -> (rule_id, family label). The profile names embed the same
# key so a profile/role swap cannot launder; the label is the rule's own
# message family, which differs from the key for blob-text.
T06_A13_RULES = {
    "blob-text": ("ddl.column.blob_text.forbid", "blob/text"),
    "json": ("ddl.column.json.forbid", "json"),
    "bit": ("ddl.column.bit.forbid", "bit"),
    "float-double": ("ddl.column.float_double.forbid", None),
    "timestamp": ("ddl.column.timestamp.forbid", "timestamp"),
}

# Frozen per-column attribution on M — (column, rendered type) pairs in
# declaration order. BLOB renders `blob binary` and BIT keeps its declared
# width: the strings the real extractor produced at baseline, pinned as
# contract constants rather than re-derived from actuals.
T06_A13_HIT_COLUMNS = {
    "blob-text": [("c_blob", "blob binary"), ("c_text", "text")],
    "json": [("c_json", "json")],
    "bit": [("c_bit", "bit(1)")],
    "float-double": [("c_float", "float"), ("c_double", "double")],
    "timestamp": [("c_timestamp", "timestamp")],
}


def t06_a13_profile(family, on=True):
    return f"t06-a13-{family}-{'on' if on else 'false'}-isolated"


def t06_a13_findings(family):
    """Complete expected finding identities for the family's frozen
    attribution on M — rule/message/full metadata map, never a count."""
    rule_id, label = T06_A13_RULES[family]
    out = []
    for column, typ in T06_A13_HIT_COLUMNS[family]:
        if label is None:
            # FLOAT/DOUBLE is an independent implementation: one finding per
            # matched column, named type in the message, no family/charset.
            message = f'column "{column}" should not use {typ}'
            metadata = {"table": "t", "column": column, "type": typ}
        else:
            message = f'column "{column}" must not use the {label} type family'
            metadata = {"table": "t", "column": column, "type": typ,
                        "family": label, "charset": ""}
        out.append({"rule_id": rule_id, "message": message,
                    "metadata": metadata})
    return out


# Ordered column-set oracle (issue #85 T06-A13): one GROUP_CONCAT row binds
# schema/table/name/DATA_TYPE/ordinal per stored column — the whole set, in
# ordinal order. No IS_NULLABLE/DEFAULT/COLUMN_TYPE joins: declared-type
# structure only.
T06_A13_COLUMN_SET = (
    "SELECT GROUP_CONCAT(CONCAT(TABLE_SCHEMA, ':', TABLE_NAME, ':', "
    "COLUMN_NAME, ':', DATA_TYPE, ':', ORDINAL_POSITION) "
    "ORDER BY ORDINAL_POSITION SEPARATOR '|') "
    "FROM information_schema.COLUMNS "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A13_COLUMN_SET_EXPECT = (
    "golden:t:c_blob:blob:1|golden:t:c_text:text:2|golden:t:c_json:json:3|"
    "golden:t:c_bit:bit:4|golden:t:c_float:float:5|golden:t:c_double:double:6|"
    "golden:t:c_timestamp:timestamp:7|golden:t:c_datetime:datetime:8|"
    "golden:t:c_int:int:9"
)


# T06-A14 (issue #85): three ordinary CREATE TABLE table-option allowlist
# policies — engine/charset/row_format — proven as one slice. family ->
# (rule_id, Options key, message label, narrowed slice allowlist value,
# declared denied value). The narrowed values are test configuration, never
# the shipped defaults (charset's real default is utf8+utf8mb4).
T06_A14_RULES = {
    "engine": ("ddl.table.engine.allowlist", "engine", "engine",
               "InnoDB", "MyISAM"),
    "charset": ("ddl.table.charset.allowlist", "charset", "charset",
                "utf8mb4", "latin1"),
    "row-format": ("ddl.table.row_format.allowlist", "row_format",
                   "row format", "DYNAMIC", "COMPACT"),
}

T06_A14_OMITTED_SQL = "CREATE TABLE t (c INT);"
T06_A14_ALLOWED_SQL = {
    "engine": "CREATE TABLE t (c INT) ENGINE=InnoDB;",
    "charset": "CREATE TABLE t (c INT) DEFAULT CHARSET=utf8mb4;",
    "row-format": "CREATE TABLE t (c INT) ROW_FORMAT=DYNAMIC;",
}
T06_A14_DENIED_SQL = {
    "engine": "CREATE TABLE t (c INT) ENGINE=MyISAM;",
    "charset": "CREATE TABLE t (c INT) DEFAULT CHARSET=latin1;",
    "row-format": "CREATE TABLE t (c INT) ROW_FORMAT=COMPACT;",
}


def t06_a14_profile(family, strict=True):
    return f"t06-a14-{family}-{'strict' if strict else 'optional'}-isolated"


def t06_a14_finding(family, actual):
    """Complete expected finding identity for one family/actual pair —
    rule/message/full metadata map, never a count. `actual` is the declared
    option text verbatim (denied roles) or "" (omitted under strict)."""
    rule_id, option, label, allowed, _denied = T06_A14_RULES[family]
    return {
        "rule_id": rule_id,
        "message": f"table {label} must be one of [{allowed}]",
        "metadata": {"table": "t", "option": option,
                     "actual": actual, "allowed": [allowed]},
    }


# Identity-bound catalog scalars: schema:table:value keeps a returned row
# tied to the golden.t target — a bare value from another table or an empty
# result can never satisfy it.
T06_A14_ENGINE_IDENTITY = (
    "SELECT CONCAT_WS(':', TABLE_SCHEMA, TABLE_NAME, ENGINE) "
    "FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
T06_A14_FORMAT_IDENTITY = (
    "SELECT CONCAT_WS(':', TABLE_SCHEMA, TABLE_NAME, ENGINE, ROW_FORMAT) "
    "FROM information_schema.TABLES "
    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'"
)
# The declared table charset is observed through the real collation
# association — never through a column's charset and never split off
# TABLE_COLLATION text. The row-count check pins exactly one mapping row so
# a missing or duplicated association cannot launder as a match.
T06_A14_CHARSET_IDENTITY = (
    "SELECT CONCAT(t.TABLE_SCHEMA, ':', t.TABLE_NAME, ':', "
    "a.CHARACTER_SET_NAME) "
    "FROM information_schema.TABLES AS t "
    "JOIN information_schema.COLLATION_CHARACTER_SET_APPLICABILITY AS a "
    "ON a.COLLATION_NAME = t.TABLE_COLLATION "
    "WHERE t.TABLE_SCHEMA='golden' AND t.TABLE_NAME='t'"
)
T06_A14_CHARSET_ROWS = (
    "SELECT COUNT(*) "
    "FROM information_schema.TABLES AS t "
    "JOIN information_schema.COLLATION_CHARACTER_SET_APPLICABILITY AS a "
    "ON a.COLLATION_NAME = t.TABLE_COLLATION "
    "WHERE t.TABLE_SCHEMA='golden' AND t.TABLE_NAME='t'"
)


def t06_a14_catalog_expect(anchor_key, family, role):
    """Frozen per-product catalog observation for an anchored A14 role.
    MySQL anchors record the real storage/catalog value for the declared
    option; the TiDB anchor records its compatibility-catalog display —
    InnoDB for any ENGINE clause and Compact for any ROW_FORMAT clause —
    which is never promoted to a physical-storage claim."""
    denied = role == "denied-strict"
    if family == "engine":
        if anchor_key == "tidb85":
            return "golden:t:InnoDB"
        return "golden:t:" + ("MyISAM" if denied else "InnoDB")
    if family == "row-format":
        if anchor_key == "tidb85":
            return "golden:t:InnoDB:Compact"
        return "golden:t:InnoDB:" + ("Compact" if denied else "Dynamic")
    return "golden:t:" + ("latin1" if denied else "utf8mb4")


# T06-A15 (issue #85): row-size field-level fact resolution. The rough
# estimate runs whenever every fact it actually consumes is declared or
# supplied — a nil instance object is not a stop condition — and a genuinely
# missing required field surfaces as a missing_instance_fact gap naming only
# the absent field. The twelve roles pin the strict 65535 boundary, the
# column-over-table charset precedence with the table-level metadata
# contract, the declared non-InnoDB scope skip, both missing-fact shapes plus
# the determined-finding-plus-gap combination, required=false, and the
# all-off control. All roles stay offline: these are declaration/projection
# proofs, never physical row-size or database-legality claims.
T06_A15_RULE = "ddl.table.row_size.max_bytes.require"
T06_A15_ON_PROFILE = "t06-a15-row-size-isolated"
T06_A15_NR_PROFILE = "t06-a15-row-size-not-required-isolated"
T06_A15_FACT_CHARSET = "instance.default_charset"
T06_A15_FACT_ROW_FORMAT = "instance.innodb_default_row_format"
T06_A15_GAP_REASON = "missing_instance_fact"
T06_A15_MESSAGE_PREFIX = "estimated row size exceeds 65535 bytes"

T06_A15_SQL = {
    "below": "CREATE TABLE t (c VARCHAR(65532)) ENGINE=InnoDB DEFAULT CHARSET=latin1 ROW_FORMAT=DYNAMIC;",
    "equal": "CREATE TABLE t (c VARCHAR(65533)) ENGINE=InnoDB DEFAULT CHARSET=latin1 ROW_FORMAT=DYNAMIC;",
    "above": "CREATE TABLE t (c VARCHAR(65534)) ENGINE=InnoDB DEFAULT CHARSET=latin1 ROW_FORMAT=DYNAMIC;",
    "column-override": "CREATE TABLE t (c VARCHAR(16384) CHARACTER SET utf8mb4) ENGINE=InnoDB DEFAULT CHARSET=latin1 ROW_FORMAT=DYNAMIC;",
    "non-innodb-skip": "CREATE TABLE t (c VARCHAR(65534)) ENGINE=MyISAM DEFAULT CHARSET=latin1 ROW_FORMAT=DYNAMIC;",
    "missing-charset": "CREATE TABLE t (c VARCHAR(65534)) ENGINE=InnoDB ROW_FORMAT=DYNAMIC;",
    "missing-format-safe": "CREATE TABLE t (c VARCHAR(65532)) ENGINE=InnoDB DEFAULT CHARSET=latin1;",
    "missing-format-over": "CREATE TABLE t (c VARCHAR(65534)) ENGINE=InnoDB DEFAULT CHARSET=latin1;",
    "missing-both": "CREATE TABLE t (c VARCHAR(65534)) ENGINE=InnoDB;",
    "column-only-charset": "CREATE TABLE t (c VARCHAR(16384) CHARACTER SET utf8mb4) ENGINE=InnoDB ROW_FORMAT=DYNAMIC;",
}

# Frozen per-role finding identity: (estimated, charset, row_format) — the
# metadata map is complete, so a dropped or re-sourced key fails the pin.
T06_A15_FINDINGS = {
    "above": (65536, "latin1", "DYNAMIC"),
    "column-override": (65538, "latin1", "DYNAMIC"),
    "column-only-charset": (65538, "", "DYNAMIC"),
    "missing-format-over": (65536, "latin1", ""),
}

# Frozen per-role gap facts: one gap per statement, required_facts in the
# fixed declaration order — default_charset first, then the row format.
T06_A15_GAPS = {
    "missing-charset": [T06_A15_FACT_CHARSET],
    "missing-format-safe": [T06_A15_FACT_ROW_FORMAT],
    "missing-format-over": [T06_A15_FACT_ROW_FORMAT],
    "missing-both": [T06_A15_FACT_CHARSET, T06_A15_FACT_ROW_FORMAT],
}

T06_A15_ALL_ROLES = list(T06_A15_SQL) + ["not-required", "disabled"]


def t06_a15_role_shape(local_id):
    """Decode an A15 local case id into its role; returns None for unknown
    ids so an injected or renamed case can never launder past the oracle."""
    tail = local_id[len("t06-a15-"):]
    for token in ("mysql", "tidb"):
        if tail.startswith(token + "-"):
            tail = tail[len(token) + 1:]
            break
    return tail if tail in T06_A15_ALL_ROLES else None


def t06_a15_finding(role):
    """Complete expected finding identity for one A15 finding role — rule,
    message, and the full metadata map including the resolved table-level
    charset ("" when undeclared and unused) and the row format ("" when the
    declaration resolved nothing and the branch stayed unverified)."""
    estimated, charset, row_format = T06_A15_FINDINGS[role]
    return {
        "rule_id": T06_A15_RULE,
        "level": "blocker",
        "message": f"{T06_A15_MESSAGE_PREFIX} ({estimated})",
        "metadata": {"table": "t", "charset": charset,
                     "row_format": row_format, "estimated": estimated,
                     "limit": 65535},
    }


def t06_a15_expect(role):
    """Frozen offline expectation for one A15 role — the verdict, coverage,
    finding/gap identities, and rule_summary shape are re-derived from the
    role constants here, never from a mutable spec."""
    sql = T06_A15_SQL.get(role, T06_A15_SQL["above"])
    expect = {
        "exit": 0,
        "verdict": "pass",
        "statements": 1,
        "findings": 0,
        "diagnostics": 0,
        "unsupported": 0,
        "coverage": "complete",
        "statement_coverage": ["complete"],
        "statement_sql": [sql],
        "statement_indices": [0],
        "evidence_gaps": 0,
        "fail_on_triggered": False,
    }
    if role == "disabled":
        # The all-off control: no rules load, so rule_summary is absent —
        # never a present-but-empty object.
        return expect
    if role == "not-required":
        expect["rule_summary_loaded"] = 1
        expect["rule_summary_applicable"] = 0
        return expect
    expect["rule_summary_loaded"] = 1
    expect["rule_summary_applicable"] = 1
    if role in T06_A15_FINDINGS:
        expect["exit"] = 1
        expect["verdict"] = "reject"
        expect["findings"] = 1
        expect["fail_on_triggered"] = True
        finding = t06_a15_finding(role)
        expect["finding_entries_full"] = [{
            "index": 0, "rule_id": finding["rule_id"],
            "level": finding["level"], "message": finding["message"],
            "metadata": dict(finding["metadata"]), "line": 1, "column": 1}]
    if role in T06_A15_GAPS:
        expect["coverage"] = "unverified"
        expect["statement_coverage"] = ["unverified"]
        expect["evidence_gaps"] = 1
        expect["evidence_gap_entries"] = [{
            "index": 0, "rule_id": T06_A15_RULE,
            "reason_code": T06_A15_GAP_REASON,
            "required_facts": list(T06_A15_GAPS[role])}]
        if role not in T06_A15_FINDINGS:
            # A gap alone never triggers --fail-on blocker.
            expect["verdict"] = "review"
    return expect


T06_ANCHORS = {
    "mysql57": {
        "service": "mysql57",
        "container": "deltascope-ddl-golden-mysql57",
        "image": "mysql:5.7.44",
        "product": "mysql",
        "version_contains": "5.7.44",
        "database": "golden",
        "exec_client": ["mysql",
                        "--defaults-extra-file=/etc/deltascope-golden-client.cnf",
                        "-uroot"],
        "client_option_file": {
            "container_path": "/etc/deltascope-golden-client.cnf",
            "user": "root",
            "password_source": "ephemeral-run-secret",
        },
        "needs_database_create": False,
    },
    "mysql80": {
        "service": "mysql80",
        "container": "deltascope-ddl-golden-mysql80",
        "image": "mysql:8.0.46",
        "product": "mysql",
        "version_contains": "8.0.46",
        "database": "golden",
        "exec_client": ["mysql",
                        "--defaults-extra-file=/etc/deltascope-golden-client.cnf",
                        "-uroot"],
        "client_option_file": {
            "container_path": "/etc/deltascope-golden-client.cnf",
            "user": "root",
            "password_source": "ephemeral-run-secret",
        },
        "needs_database_create": False,
    },
    "mysql84": {
        "service": "mysql84",
        "container": "deltascope-ddl-golden-mysql84",
        "image": "mysql:8.4.10",
        "product": "mysql",
        "version_contains": "8.4.10",
        "database": "golden",
        "exec_client": ["mysql",
                        "--defaults-extra-file=/etc/deltascope-golden-client.cnf",
                        "-uroot"],
        "client_option_file": {
            "container_path": "/etc/deltascope-golden-client.cnf",
            "user": "root",
            "password_source": "ephemeral-run-secret",
        },
        "needs_database_create": False,
    },
    "tidb85": {
        "service": "tidb85",
        "container": "deltascope-ddl-golden-tidb85",
        "client_container": "deltascope-ddl-golden-tidb85-client",
        "client_service": "tidb85-client",
        "image": "pingcap/tidb:v8.5.0",
        "product": "tidb",
        "version_contains": "v8.5.0",
        "database": "golden",
        "exec_client": ["mysql", "--protocol=tcp", "-h", "tidb85", "-P", "4000", "-uroot"],
        "needs_database_create": True,
    },
}

# The baseline execution block is the T02 contract verbatim: same statements,
# same verify queries, same negative case. It proves connectivity and the
# audit/execute split on this anchor set — it is not T06 semantic evidence.
T06_DDL_STEPS = [
    {
        "name": "create",
        "sql": "CREATE TABLE golden_t (id INT PRIMARY KEY)",
        "expect_rc": 0,
        "verify": [
            {
                "assert": "table exists",
                "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='golden_t'",
                "expect": "1",
            },
            {
                "assert": "primary key exists",
                "sql": "SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='golden_t' AND CONSTRAINT_TYPE='PRIMARY KEY'",
                "expect": "1",
            },
        ],
    },
    {
        "name": "alter",
        "sql": "ALTER TABLE golden_t ADD COLUMN c INT",
        "expect_rc": 0,
        "verify": [
            {
                "assert": "column c exists",
                "sql": "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='golden_t' AND COLUMN_NAME='c'",
                "expect": "1",
            },
        ],
    },
    {
        "name": "drop",
        "sql": "DROP TABLE golden_t",
        "expect_rc": 0,
        "verify": [
            {
                "assert": "table absent",
                "sql": "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='golden_t'",
                "expect": "0",
            },
        ],
    },
]

T06_SYNTAX_NEGATIVE = {
    "sql": "CREATE TABLE golden_broken (",
    "expect": {
        "rc_nonzero": True,
        "error_class": "1064",
        "forbidden_markers": [
            "ERROR 1045",
            "ERROR 1044",
            "ERROR 1049",
            "ERROR 1142",
            "ERROR 1143",
            "ERROR 2002",
            "ERROR 2003",
            "ERROR 2005",
            "Access denied",
            "Unknown database",
            "Can't connect",
            "Connection refused",
            "already exists",
        ],
    },
}


def t06_a1_contract():
    """Frozen T06 oracle (issue #85): the accepted A1 32-case subset, the
    A2 24-case subset, the A3 16-case subset, the A4 12-case subset, the
    A5 40-case subset, the A7 64-case subset, the A8 40-case subset, the
    A9 28-case subset, the A10 36-case subset, the A11 32-case subset, and
    the A12 36-case subset — 360 cases total.
    The A8 subset pins comment
    declaration fidelity: a 24-case offline matrix isolates the two presence
    rules and the code-point length rule across both dialects, and 16
    anchored roles prove stored comments arrive losslessly (raw text plus
    CHAR_LENGTH/OCTET_LENGTH/HEX) even when the policy rejects the audit.

    The A9 subset pins explicit audit-time-column roles under a single
    isolated profile: a 12-case offline matrix covers the complete pair, each
    single-role miss, the two-finding missing-both shape (the frozen
    expectation is a complete finding-entry multiset), the NOW() synonym
    spellings, and the all-off control; 16 anchored roles prove the driver
    stores the declared columns — per-column default whitelist booleans,
    normalized EXTRA markers, PK membership, engine — regardless of the
    product policy verdict.

    A1 baseline cases reuse the T02 batch verbatim; the offline controls pin
    the isolated policy profiles; the anchored cases pin the
    information_schema structure oracle.

    The A2 subset pins primary-key member nullability normalization: legal
    table-level and composite members pass the isolated not-null rule, while
    explicit NULL members keep exactly one policy blocker and the driver
    rejects them with ERROR 1171. DEFAULT presence keeps its exact contract —
    an absent clause reports, explicit DEFAULT NULL satisfies.

    The A3 subset pins typed DEFAULT NULL identity: a four-spelling CLI
    matrix reuses the default-presence profile, a four-column representation
    case proves via COLUMN_DEFAULT NULL flags and HEX bytes that the server
    stored `b` as SQL NULL and `c`/`d` as strings, and a three-statement
    CREATE→DROP COLUMN→CREATE INDEX path proves a sibling DEFAULT NULL no
    longer poisons the drop-column state projection.

    The A4 subset pins provider default-identity: the physical fixture lives
    in setup, so the audited DROP+INDEX batch can only be answered from the
    live information_schema snapshot — a stored 'NULL'/'<nil>' literal keeps
    the conservative unknown_table_state gap while a stored SQL NULL stays
    precise.

    The A5 subset pins declared CHAR/VARCHAR length policy: a 16-cell offline
    matrix (2 types × 2 dialects × {below,at,above,off}) plus 24 anchored
    metadata cases prove the threshold compares declared characters, the
    product never executes the audited CREATE (post_verify), and the driver
    replay always succeeds — even for the rejected N=9 — with
    CHARACTER_MAXIMUM_LENGTH=N and CHARACTER_OCTET_LENGTH=4·N recorded as two
    independent facts.

    MySQL 8.0/8.4 cases additionally record the GIPK-related server variables
    so a server-generated invisible primary key can never masquerade as a
    declared PRIMARY KEY.

    The A10 subset pins AUTO_INCREMENT declaration proof: a 16-case offline
    matrix isolates the single-member PK require rule and the init-value
    equality rule across both dialects (composite PKs skip the member check,
    omitted table options stay silent, and neither disabled policy fires),
    and 20 anchored roles prove the stored column carries EXTRA
    'auto_increment' byte-exact while the driver replay succeeds even when
    the policy rejects. The catalog allocator value and SHOW CREATE are
    recorded as bound observations — never promoted to an oracle, never
    equated with the declared init value or the next allocated id.

    The A12 subset pins ordinary non-PK-column NOT NULL policy: a 16-case
    offline matrix isolates ddl.column.not_null.require under strict,
    time-allow, and not-required single-rule blocker profiles plus the
    all-off control (per-column finding attribution on the mixed table,
    loaded/applicable per role, absent rule_summary when nothing loads),
    and 20 anchored roles prove the ordered column set — name, DATA_TYPE,
    ordinal, IS_NULLABLE — plus zero PK constraints and no secondary indexes
    regardless of the policy verdict: a policy-rejected nullable column is
    stored IS_NULLABLE=YES, and an exempted time/TEXT column is YES too."""

    def verify(label, sql, expect):
        return {"assert": label, "sql": sql, "expect": expect}

    def audit_expect(sql, rejects, loaded=None, applicable=None, finding=None):
        expect = {
            "exit": 1 if rejects else 0,
            "verdict": "reject" if rejects else "pass",
            "statements": 1,
            "findings": 1 if rejects else 0,
            "diagnostics": 0,
            "unsupported": 0,
            "coverage": "complete",
            "statement_coverage": ["complete"],
            "statement_sql": [sql],
            "statement_indices": [0],
            "evidence_gaps": 0,
            "fail_on_triggered": bool(rejects),
        }
        if loaded is not None:
            expect["rule_summary_loaded"] = loaded
        if applicable is not None:
            # Optional pin: loaded-but-inapplicable (required=false) vs the
            # absent summary of the all-off control — never equated.
            expect["rule_summary_applicable"] = applicable
        if rejects:
            items = finding if isinstance(finding, list) else [finding or {}]
            expect["findings"] = len(items)
            expect["finding_entries"] = [
                {"index": 0,
                 "rule_id": item.get("rule_id") or T06_PK_RULE,
                 "level": "blocker"}
                for item in items
            ]
            expect["finding_metadata"] = [
                {"index": 0,
                 "rule_id": item.get("rule_id") or T06_PK_RULE,
                 "metadata": item.get("metadata") or {"table": "t"}}
                for item in items
            ]
            expect["finding_locations"] = [
                {"index": 0, "line": 1, "column": 1} for _ in items
            ]
            if len(items) == 1:
                expect["finding_message"] = items[0].get(
                    "message") or "primary key is required"
            else:
                # Multi-finding cases pin complete entries as a multiset —
                # statement index, rule_id, level, message, the whole
                # metadata map, and location per entry — so two findings on
                # one rule can never be merged or cross-swapped.
                expect["finding_entries_full"] = [
                    {"index": 0,
                     "rule_id": item.get("rule_id") or T06_PK_RULE,
                     "level": "blocker",
                     "message": item.get("message") or "primary key is required",
                     "metadata": item.get("metadata") or {"table": "t"},
                     "line": 1, "column": 1}
                    for item in items
                ]
        return expect

    baseline_expect = {
        "exit": 0,
        "verdict": "pass",
        "statements": 3,
        "findings": 0,
        "diagnostics": 0,
        "unsupported": 0,
        "coverage": "complete",
        "statement_coverage": ["complete", "complete", "complete"],
        "statement_sql": list(T06_BASELINE_STATEMENTS),
        "statement_indices": [0, 1, 2],
        "evidence_gaps": 0,
        "fail_on_triggered": False,
    }

    cli_cases = []
    for dialect in ("mysql", "tidb"):
        cli_cases.append({
            "id": dialect,
            "dialect": dialect,
            "sql": T06_BASELINE_SQL,
            "expect": dict(baseline_expect),
        })
    for dialect in ("mysql", "tidb"):
        cli_cases += [
            {
                "id": f"t06-{dialect}-no-pk",
                "dialect": dialect,
                "sql": T06_NO_PK_SQL,
                "policy": T06_ISOLATED_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_NO_PK_SQL, True, loaded=1),
            },
            {
                "id": f"t06-{dialect}-inline-pk",
                "dialect": dialect,
                "sql": T06_INLINE_PK_SQL,
                "policy": T06_ISOLATED_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_INLINE_PK_SQL, False, loaded=1),
            },
            {
                "id": f"t06-{dialect}-table-pk",
                "dialect": dialect,
                "sql": T06_TABLE_PK_SQL,
                "policy": T06_ISOLATED_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_TABLE_PK_SQL, False, loaded=1),
            },
            {
                "id": f"t06-{dialect}-rule-off",
                "dialect": dialect,
                "sql": T06_NO_PK_SQL,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_NO_PK_SQL, False),
            },
            {
                "id": f"t06-{dialect}-required-false",
                "dialect": dialect,
                "sql": T06_NO_PK_SQL,
                "policy": T06_REQUIRED_FALSE_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_NO_PK_SQL, False, loaded=1),
            },
        ]
    pk_nn_finding = {
        "rule_id": T06_PK_NN_RULE,
        "message": 'primary key column "id" must be NOT NULL',
        "metadata": {"table": "t", "column": "id"},
    }
    default_finding = {
        "rule_id": T06_DEFAULT_RULE,
        "message": 'column "c" should define a default value',
        "metadata": {"table": "t", "column": "c", "type": "int(11)"},
    }
    for dialect in ("mysql", "tidb"):
        cli_cases += [
            {
                "id": f"t06-a2-{dialect}-table-single",
                "dialect": dialect,
                "sql": T06_TABLE_PK_SQL,
                "policy": T06_A2_PK_NULL_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_TABLE_PK_SQL, False, loaded=1),
            },
            {
                "id": f"t06-a2-{dialect}-table-composite",
                "dialect": dialect,
                "sql": T06_A2_COMPOSITE_PK_SQL,
                "policy": T06_A2_PK_NULL_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_A2_COMPOSITE_PK_SQL, False, loaded=1),
            },
            {
                "id": f"t06-a2-{dialect}-no-default",
                "dialect": dialect,
                "sql": T06_A2_NO_DEFAULT_SQL,
                "policy": T06_A2_DEFAULT_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_A2_NO_DEFAULT_SQL, True, loaded=1,
                                       finding=default_finding),
            },
            {
                "id": f"t06-a2-{dialect}-default-null",
                "dialect": dialect,
                "sql": T06_A2_DEFAULT_NULL_SQL,
                "policy": T06_A2_DEFAULT_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_A2_DEFAULT_NULL_SQL, False, loaded=1),
            },
        ]
    a3_default_finding = {
        "rule_id": T06_DEFAULT_RULE,
        "message": 'column "c" should define a default value',
        "metadata": {"table": "t", "column": "c", "type": "varchar(8)"},
    }
    for dialect in ("mysql", "tidb"):
        for variant, sql, rejects in (
            ("no-default", T06_A3_NO_DEFAULT_SQL, True),
            ("sql-null", T06_A3_SQL_NULL_SQL, False),
            ("text-null", T06_A3_TEXT_NULL_SQL, False),
            ("text-nil", T06_A3_TEXT_NIL_SQL, False),
        ):
            cli_cases.append({
                "id": f"t06-a3-{dialect}-{variant}",
                "dialect": dialect,
                "sql": sql,
                "policy": T06_A2_DEFAULT_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(sql, rejects, loaded=1,
                                       finding=a3_default_finding if rejects else None),
            })

    # T06-A5 (issue #85): declared-length threshold proof. The 16-cell
    # offline matrix pins 7/8/9 under limit=8 plus the all-off control for
    # both types and dialects; the "off" case intentionally carries no
    # policy key so it binds the manifest's all-rules-disabled default.
    a5_findings = {
        "CHAR": {"rule_id": T06_A5_CHAR_RULE,
                 "message": T06_A5_CHAR_MESSAGE,
                 "metadata": {"table": "t", "column": "c", "limit": 8, "actual": 9}},
        "VARCHAR": {"rule_id": T06_A5_VARCHAR_RULE,
                    "message": T06_A5_VARCHAR_MESSAGE,
                    "metadata": {"table": "t", "column": "c", "limit": 8, "actual": 9}},
    }
    a5_profiles = {"CHAR": T06_A5_CHAR_PROFILE, "VARCHAR": T06_A5_VARCHAR_PROFILE}
    for dialect in ("mysql", "tidb"):
        for keyword in ("CHAR", "VARCHAR"):
            for variant, n in (("below", 7), ("at", 8), ("above", 9), ("off", 9)):
                sql = t06_a5_sql(keyword, n, anchored=False)
                case = {
                    "id": f"t06-a5-{dialect}-{keyword.lower()}-{variant}",
                    "dialect": dialect,
                    "sql": sql,
                    "args": ["--fail-on", "blocker"],
                }
                if variant == "off":
                    case["expect"] = audit_expect(sql, False)
                elif variant == "above":
                    case["policy"] = a5_profiles[keyword]
                    case["expect"] = audit_expect(sql, True, loaded=1, finding=a5_findings[keyword])
                else:
                    case["policy"] = a5_profiles[keyword]
                    case["expect"] = audit_expect(sql, False, loaded=1)
                cli_cases.append(case)

    # T06-A7 (issue #85): sixteen offline roles on each dialect pin the
    # column charset/collation rules in isolation and the new table
    # collation allowlist under both require_explicit values plus the
    # all-off control. The "off" cells bind the manifest's default
    # all-rules-disabled policy — capability classification no longer
    # depends on an enabled rule finding the declared option.
    a7_charset_finding = {
        "rule_id": T06_A7_CS_RULE,
        "message": T06_A7_CS_MESSAGE,
        "metadata": {
            "table": "t", "column": "c", "field": "charset",
            "value": "latin1", "allowed": ["utf8mb4"],
        },
    }
    a7_collation_finding = {
        "rule_id": T06_A7_CC_RULE,
        "message": T06_A7_CC_MESSAGE,
        "metadata": {
            "table": "t", "column": "c", "field": "collation",
            "value": "utf8mb4_general_ci", "allowed": ["utf8mb4_bin"],
        },
    }
    a7_together_finding = {
        "rule_id": T06_A7_CM_RULE,
        "message": T06_A7_CM_TOGETHER_MESSAGE,
        "metadata": {
            "table": "t", "column": "c", "charset": "",
            "collation": "utf8mb4_bin",
        },
    }
    a7_mismatch_finding = {
        "rule_id": T06_A7_CM_RULE,
        "message": T06_A7_CM_MISMATCH_MESSAGE,
        "metadata": {
            "table": "t", "column": "c", "charset": "utf8mb4",
            "collation": "latin1_swedish_ci",
        },
    }
    a7_table_finding = {
        "rule_id": T06_A7_TC_RULE,
        "message": T06_A7_TC_MESSAGE,
        "metadata": {
            "table": "t", "option": "collate",
            "actual": "utf8mb4_general_ci", "allowed": ["utf8mb4_bin"],
        },
    }
    a7_table_required_finding = {
        "rule_id": T06_A7_TC_RULE,
        "message": T06_A7_TC_MESSAGE,
        "metadata": {
            "table": "t", "option": "collate",
            "actual": "", "allowed": ["utf8mb4_bin"],
        },
    }
    a7_column_matrix = (
        ("cs-ok", T06_A7_CS_PROFILE, "CHARACTER SET utf8mb4 COLLATE utf8mb4_bin", None),
        ("cs-denied", T06_A7_CS_PROFILE, "CHARACTER SET latin1 COLLATE latin1_bin",
         a7_charset_finding),
        ("cs-off", None, "CHARACTER SET latin1 COLLATE latin1_bin", None),
        ("cc-ok", T06_A7_CC_PROFILE, "CHARACTER SET utf8mb4 COLLATE utf8mb4_bin", None),
        ("cc-denied", T06_A7_CC_PROFILE, "CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci",
         a7_collation_finding),
        ("cc-off", None, "CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", None),
        ("match-pair", T06_A7_CM_PROFILE, "CHARACTER SET utf8mb4 COLLATE utf8mb4_bin", None),
        ("match-single", T06_A7_CM_PROFILE, "COLLATE utf8mb4_bin",
         a7_together_finding),
        ("match-empty", T06_A7_CM_PROFILE, None, None),
        ("match-mismatch", T06_A7_CM_PROFILE,
         "CHARACTER SET utf8mb4 COLLATE latin1_swedish_ci", a7_mismatch_finding),
        ("match-off", None, "CHARACTER SET utf8mb4 COLLATE latin1_swedish_ci", None),
    )
    a7_table_matrix = (
        ("table-ok", T06_A7_TC_PROFILE,
         "CREATE TABLE t (c INT) COLLATE=utf8mb4_bin;", None),
        ("table-denied", T06_A7_TC_PROFILE,
         "CREATE TABLE t (c INT) COLLATE=utf8mb4_general_ci;", a7_table_finding),
        ("table-empty", T06_A7_TC_PROFILE, "CREATE TABLE t (c INT);", None),
        ("table-required", T06_A7_TCR_PROFILE,
         "CREATE TABLE t (c INT);", a7_table_required_finding),
        ("table-off", None,
         "CREATE TABLE t (c INT) COLLATE=utf8mb4_general_ci;", None),
    )
    for dialect in ("mysql", "tidb"):
        for variant, profile, declared, finding in a7_column_matrix:
            sql = t06_a7_column_sql(declared)
            case = {
                "id": f"t06-a7-{dialect}-{variant}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            else:
                case["expect"] = audit_expect(sql, False)
            cli_cases.append(case)
        for variant, profile, sql, finding in a7_table_matrix:
            case = {
                "id": f"t06-a7-{dialect}-{variant}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            else:
                case["expect"] = audit_expect(sql, False)
            cli_cases.append(case)

    # T06-A8 (issue #85): twelve offline roles pin comment declaration
    # semantics — presence rules stay per-field (a table comment never
    # satisfies the column rule and vice versa), explicit empty and
    # whitespace-only column comments are "missing" because the require rule
    # trims the decoded content, and the max_length rule counts code points
    # so a three-rune Chinese comment is under the limit where nine UTF-8
    # bytes used to reject it.
    a8_table_finding = {
        "rule_id": T06_A8_TABLE_RULE,
        "message": T06_A8_TABLE_MESSAGE,
        "metadata": {"table": "t"},
    }
    a8_column_finding = {
        "rule_id": T06_A8_COLUMN_RULE,
        "message": T06_A8_COLUMN_MESSAGE,
        "metadata": {"table": "t", "column": "c"},
    }
    a8_length_finding = {
        "rule_id": T06_A8_LENGTH_RULE,
        "message": T06_A8_LENGTH_MESSAGE,
        "metadata": {"table": "t", "limit": 8, "actual": 9},
    }
    a8_matrix = (
        ("table-missing", T06_A8_TABLE_PROFILE,
         "CREATE TABLE t (c INT);", a8_table_finding),
        ("table-present", T06_A8_TABLE_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='中文注';", None),
        ("column-missing", T06_A8_COLUMN_PROFILE,
         "CREATE TABLE t (c INT);", a8_column_finding),
        ("column-present", T06_A8_COLUMN_PROFILE,
         "CREATE TABLE t (c INT COMMENT '中文注');", None),
        ("column-empty", T06_A8_COLUMN_PROFILE,
         "CREATE TABLE t (c INT COMMENT '');", a8_column_finding),
        ("column-blank", T06_A8_COLUMN_PROFILE,
         "CREATE TABLE t (c INT COMMENT '   ');", a8_column_finding),
        ("length-at", T06_A8_LENGTH_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='12345678';", None),
        ("length-above", T06_A8_LENGTH_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='123456789';", a8_length_finding),
        ("length-multibyte", T06_A8_LENGTH_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='中文注';", None),
        ("length-multibyte-at", T06_A8_LENGTH_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='中文注中文注ab';", None),
        ("length-multibyte-above", T06_A8_LENGTH_PROFILE,
         "CREATE TABLE t (c INT) COMMENT='中文注中文注abc';", a8_length_finding),
        ("length-off", None,
         "CREATE TABLE t (c INT) COMMENT='123456789';", None),
    )
    for dialect in ("mysql", "tidb"):
        for variant, profile, sql, finding in a8_matrix:
            case = {
                "id": f"t06-a8-{dialect}-{variant}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            else:
                case["expect"] = audit_expect(sql, False)
            cli_cases.append(case)

    # T06-A9 (issue #85): explicit audit-time-column roles. The six frozen
    # inputs pin role attribution from extracted facts — complete pair,
    # each single-role miss, the two-finding missing-both shape, the NOW()
    # synonym spellings, and the all-off control. missing-both is the first
    # T06 case whose frozen expectation is a two-entry finding multiset.
    a9_created_finding = {
        "rule_id": T06_A9_RULE,
        "message": T06_A9_CREATED_MESSAGE,
        "metadata": {"table": "t", "kind": "created"},
    }
    a9_updated_finding = {
        "rule_id": T06_A9_RULE,
        "message": T06_A9_UPDATED_MESSAGE,
        "metadata": {"table": "t", "kind": "updated"},
    }
    a9_matrix = (
        ("complete-pair",
         "CREATE TABLE t (id INT PRIMARY KEY, created_at DATETIME NOT NULL "
         "DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT "
         "CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP);",
         None),
        ("missing-created",
         "CREATE TABLE t (id INT PRIMARY KEY, updated_at DATETIME NOT NULL "
         "DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP);",
         a9_created_finding),
        ("missing-updated",
         "CREATE TABLE t (id INT PRIMARY KEY, created_at DATETIME NOT NULL "
         "DEFAULT CURRENT_TIMESTAMP);",
         a9_updated_finding),
        ("missing-both",
         "CREATE TABLE t (id INT PRIMARY KEY);",
         [a9_created_finding, a9_updated_finding]),
        ("now-spelling",
         "CREATE TABLE t (id INT PRIMARY KEY, created_at DATETIME NOT NULL "
         "DEFAULT NOW(), updated_at DATETIME NOT NULL DEFAULT NOW() "
         "ON UPDATE NOW());",
         None),
        ("disabled", "CREATE TABLE t (id INT PRIMARY KEY);", None),
    )
    for dialect in ("mysql", "tidb"):
        for variant, sql, finding in a9_matrix:
            case = {
                "id": f"t06-a9-{dialect}-{variant}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if variant == "disabled":
                case["expect"] = audit_expect(sql, False)
            else:
                case["policy"] = T06_A9_PROFILE
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            cli_cases.append(case)

    # T06-A10 (issue #85): the eight frozen roles pin declaration-level
    # AUTO_INCREMENT facts under two single-rule blocker profiles. composite
    # records "skip" semantics — the applicable PK rule finds two bound
    # members and evaluates none — never "satisfied". pk-off/init-off reuse
    # the all-rules-disabled default profile.
    a10_matrix = (
        ("pk-auto", T06_A10_PK_AUTO_SQL, T06_A10_PK_PROFILE, None),
        ("pk-no-auto", T06_A10_PK_NO_AUTO_SQL, T06_A10_PK_PROFILE,
         T06_A10_PK_FINDING),
        ("composite", T06_A10_COMPOSITE_SQL, T06_A10_PK_PROFILE, None),
        ("pk-off", T06_A10_PK_NO_AUTO_SQL, None, None),
        ("init-match", T06_A10_INIT_MATCH_SQL, T06_A10_INIT_PROFILE, None),
        ("init-mismatch", T06_A10_INIT_MISMATCH_SQL, T06_A10_INIT_PROFILE,
         T06_A10_INIT_FINDING),
        ("init-omitted", T06_A10_PK_AUTO_SQL, T06_A10_INIT_PROFILE, None),
        ("init-off", T06_A10_INIT_MISMATCH_SQL, None, None),
    )
    for dialect in ("mysql", "tidb"):
        for role, sql, profile, finding in a10_matrix:
            case = {
                "id": f"t06-a10-{dialect}-{role}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile is None:
                case["expect"] = audit_expect(sql, False)
            else:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            cli_cases.append(case)

    # T06-A11 (issue #85): the eight frozen roles pin single-member-PK
    # BIGINT and UNSIGNED policies under two single-rule blocker profiles.
    # composite-skip records the member-count gate — two bound members means
    # Evaluate checks none — never "every member satisfies". The off roles
    # reuse the all-rules-disabled default profile and stay distinct from
    # required=false. bigint-pass and unsigned-reject share one SQL on
    # purpose: the same declaration passes BIGINT policy and fails UNSIGNED
    # policy, so role identity is bound by (sql, profile, verdict), never by
    # SQL text alone.
    a11_matrix = (
        ("bigint-pass", T06_A11_BIGINT_PASS_SQL, T06_A11_BIGINT_PROFILE,
         None),
        ("bigint-reject", T06_A11_BIGINT_REJECT_SQL, T06_A11_BIGINT_PROFILE,
         T06_A11_BIGINT_FINDING),
        ("bigint-composite-skip", T06_A11_BIGINT_COMPOSITE_SQL,
         T06_A11_BIGINT_PROFILE, None),
        ("bigint-off", T06_A11_BIGINT_REJECT_SQL, None, None),
        ("unsigned-pass", T06_A11_UNSIGNED_PASS_SQL,
         T06_A11_UNSIGNED_PROFILE, None),
        ("unsigned-reject", T06_A11_UNSIGNED_REJECT_SQL,
         T06_A11_UNSIGNED_PROFILE, T06_A11_UNSIGNED_FINDING),
        ("unsigned-composite-skip", T06_A11_UNSIGNED_COMPOSITE_SQL,
         T06_A11_UNSIGNED_PROFILE, None),
        ("unsigned-off", T06_A11_UNSIGNED_REJECT_SQL, None, None),
    )
    for dialect in ("mysql", "tidb"):
        for role, sql, profile, finding in a11_matrix:
            case = {
                "id": f"t06-a11-{dialect}-{role}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile is None:
                case["expect"] = audit_expect(sql, False)
            else:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, finding=finding)
            cli_cases.append(case)

    # T06-A12 (issue #85): the eight frozen roles pin ordinary non-PK-column
    # NOT NULL policy under three single-rule blocker profiles plus the
    # all-off control. time-exempt and time-required share one SQL on purpose
    # — the same DATETIME NULL declaration is exempt under allow_time_null and
    # rejected without it, so role identity binds (sql, profile, verdict),
    # never the SQL text alone. Reject roles pin the complete single finding
    # entry through finding_entries_full, and every isolated-policy role pins
    # loaded/applicable — required=false loads the rule but applies to
    # nothing, while disabled records no rule_summary at all.
    a12_matrix = (
        ("ordinary-nullable", T06_A12_NULLABLE_SQL, T06_A12_STRICT_PROFILE,
         T06_A12_ORDINARY_FINDING, 1),
        ("ordinary-not-null", T06_A12_NOT_NULL_SQL, T06_A12_STRICT_PROFILE,
         None, 1),
        ("time-exempt", T06_A12_TIME_SQL, T06_A12_TIME_ALLOW_PROFILE,
         None, 1),
        ("time-required", T06_A12_TIME_SQL, T06_A12_STRICT_PROFILE,
         T06_A12_TIME_FINDING, 1),
        ("text-exempt", T06_A12_TEXT_SQL, T06_A12_STRICT_PROFILE,
         None, 1),
        ("mixed-attribution", T06_A12_MIXED_SQL, T06_A12_TIME_ALLOW_PROFILE,
         T06_A12_MIXED_FINDING, 1),
        ("required-false", T06_A12_NULLABLE_SQL, T06_A12_NOT_REQUIRED_PROFILE,
         None, 0),
        ("disabled", T06_A12_NULLABLE_SQL, None, None, None),
    )
    for dialect in ("mysql", "tidb"):
        for role, sql, profile, finding, applicable in a12_matrix:
            case = {
                "id": f"t06-a12-{dialect}-{role}",
                "dialect": dialect,
                "sql": sql,
                "args": ["--fail-on", "blocker"],
            }
            if profile is None:
                case["expect"] = audit_expect(sql, False)
            else:
                case["policy"] = profile
                case["expect"] = audit_expect(
                    sql, finding is not None, loaded=1, applicable=applicable,
                    finding=finding)
                if finding is not None:
                    case["expect"]["finding_entries_full"] = [{
                        "index": 0,
                        "rule_id": finding["rule_id"],
                        "level": "blocker",
                        "message": finding["message"],
                        "metadata": dict(finding["metadata"]),
                        "line": 1, "column": 1,
                    }]
            cli_cases.append(case)

    # T06-A13 (issue #85): five type-family forbid policies, each isolated at
    # blocker under its own on/false profile pair plus the reused all-off
    # control. mixed-hit and forbid-false share the same SQL M on purpose —
    # role identity binds (sql, profile, verdict, findings), never the SQL
    # text alone. Every isolated-policy role pins loaded/applicable, the
    # finding_entries_full multiset pins complete per-column identity, and
    # the all-off role records no rule_summary at all.
    for dialect in ("mysql", "tidb"):
        for family in T06_A13_RULES:
            findings = t06_a13_findings(family)
            hit_expect = audit_expect(
                T06_A13_MIXED_SQL, True, loaded=1, applicable=1,
                finding=findings)
            hit_expect["finding_entries_full"] = [
                {"index": 0, "rule_id": item["rule_id"], "level": "blocker",
                 "message": item["message"],
                 "metadata": dict(item["metadata"]),
                 "line": 1, "column": 1}
                for item in findings
            ]
            cli_cases.append({
                "id": f"t06-a13-{dialect}-{family}-mixed-hit",
                "dialect": dialect,
                "sql": T06_A13_MIXED_SQL,
                "policy": t06_a13_profile(family),
                "args": ["--fail-on", "blocker"],
                "expect": hit_expect,
            })
            cli_cases.append({
                "id": f"t06-a13-{dialect}-{family}-safe",
                "dialect": dialect,
                "sql": T06_A13_SAFE_SQL,
                "policy": t06_a13_profile(family),
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(
                    T06_A13_SAFE_SQL, False, loaded=1, applicable=1),
            })
            cli_cases.append({
                "id": f"t06-a13-{dialect}-{family}-forbid-false",
                "dialect": dialect,
                "sql": T06_A13_MIXED_SQL,
                "policy": t06_a13_profile(family, on=False),
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(
                    T06_A13_MIXED_SQL, False, loaded=1, applicable=0),
            })
        cli_cases.append({
            "id": f"t06-a13-{dialect}-mixed-off",
            "dialect": dialect,
            "sql": T06_A13_MIXED_SQL,
            "args": ["--fail-on", "blocker"],
            "expect": audit_expect(T06_A13_MIXED_SQL, False),
        })

    # T06-A14 (issue #85): three table-option allowlist policies, each
    # isolated at blocker under its own strict/optional profile pair plus
    # the reused all-off control. Six roles per family pin the complete
    # require_explicit contract: denied-optional proves the switch exempts
    # omission only, omitted-optional keeps loaded=1/applicable=1 — never
    # the forbid=false 1/0 state — and denied-off binds the manifest's
    # all-rules-disabled default. Every reject pins the complete finding
    # entry (rule/message/full metadata/location) through
    # finding_entries_full.
    for dialect in ("mysql", "tidb"):
        for family in T06_A14_RULES:
            strict = t06_a14_profile(family)
            optional = t06_a14_profile(family, strict=False)
            denied_value = T06_A14_RULES[family][4]
            denied_finding = t06_a14_finding(family, denied_value)
            omitted_finding = t06_a14_finding(family, "")

            def reject_expect(sql, finding):
                expect = audit_expect(sql, True, loaded=1, applicable=1,
                                      finding=finding)
                expect["finding_entries_full"] = [{
                    "index": 0, "rule_id": finding["rule_id"],
                    "level": "blocker", "message": finding["message"],
                    "metadata": dict(finding["metadata"]),
                    "line": 1, "column": 1}]
                return expect

            for role, sql, profile, expect in (
                ("allowed-strict", T06_A14_ALLOWED_SQL[family], strict,
                 audit_expect(T06_A14_ALLOWED_SQL[family], False,
                              loaded=1, applicable=1)),
                ("denied-strict", T06_A14_DENIED_SQL[family], strict,
                 reject_expect(T06_A14_DENIED_SQL[family], denied_finding)),
                ("omitted-strict", T06_A14_OMITTED_SQL, strict,
                 reject_expect(T06_A14_OMITTED_SQL, omitted_finding)),
                ("omitted-optional", T06_A14_OMITTED_SQL, optional,
                 audit_expect(T06_A14_OMITTED_SQL, False,
                              loaded=1, applicable=1)),
                ("denied-optional", T06_A14_DENIED_SQL[family], optional,
                 reject_expect(T06_A14_DENIED_SQL[family], denied_finding)),
            ):
                cli_cases.append({
                    "id": f"t06-a14-{dialect}-{family}-{role}",
                    "dialect": dialect,
                    "sql": sql,
                    "policy": profile,
                    "args": ["--fail-on", "blocker"],
                    "expect": expect,
                })
            cli_cases.append({
                "id": f"t06-a14-{dialect}-{family}-denied-off",
                "dialect": dialect,
                "sql": T06_A14_DENIED_SQL[family],
                "args": ["--fail-on", "blocker"],
                "expect": audit_expect(T06_A14_DENIED_SQL[family], False),
            })

    # T06-A15 (issue #85): twelve roles per dialect pin the row-size
    # field-level fact contract — declaration-complete inputs compute
    # without an instance object, missing required fields surface as
    # missing_instance_fact gaps, and a determined over-limit finding
    # coexists with the row-format gap (missing-format-over). All roles
    # run offline: no schema, no target version, no provider.
    for dialect in ("mysql", "tidb"):
        for role in T06_A15_SQL:
            cli_cases.append({
                "id": f"t06-a15-{dialect}-{role}",
                "dialect": dialect,
                "sql": T06_A15_SQL[role],
                "policy": T06_A15_ON_PROFILE,
                "args": ["--fail-on", "blocker"],
                "expect": t06_a15_expect(role),
            })
        cli_cases.append({
            "id": f"t06-a15-{dialect}-not-required",
            "dialect": dialect,
            "sql": T06_A15_SQL["above"],
            "policy": T06_A15_NR_PROFILE,
            "args": ["--fail-on", "blocker"],
            "expect": t06_a15_expect("not-required"),
        })
        cli_cases.append({
            "id": f"t06-a15-{dialect}-disabled",
            "dialect": dialect,
            "sql": T06_A15_SQL["above"],
            "args": ["--fail-on", "blocker"],
            "expect": t06_a15_expect("disabled"),
        })

    connects = {
        "mysql57": {
            "host": "127.0.0.1", "port": 23357, "user": "root",
            "password_env": "DS_T06_GOLDEN_PW", "password_source": "ephemeral-run-secret",
            "schema": "golden",
        },
        "mysql80": {
            "host": "127.0.0.1", "port": 23380, "user": "root",
            "password_env": "DS_T06_GOLDEN_PW", "password_source": "ephemeral-run-secret",
            "schema": "golden",
        },
        "mysql84": {
            "host": "127.0.0.1", "port": 23384, "user": "root",
            "password_env": "DS_T06_GOLDEN_PW", "password_source": "ephemeral-run-secret",
            "schema": "golden",
        },
        "tidb85": {
            "host": "127.0.0.1", "port": 24000, "user": "root",
            "schema": "golden",
        },
    }

    def structure(anchor_key, pk):
        rows = [
            verify("exactly one user table", T06_TABLE_COUNT, "1"),
            verify("exactly one user column", T06_COLUMN_COUNT, "1"),
            verify(
                "column id identity",
                T06_COLUMN_ROW,
                "id:int:1:" + ("NO" if pk else "YES"),
            ),
            verify("primary key constraint count", T06_PK_CONSTRAINT, "1" if pk else "0"),
            verify("primary index part count", T06_PK_PARTS, "1" if pk else "0"),
        ]
        if pk:
            rows.append(verify("primary key member", T06_PK_MEMBER, "id:1"))
        if anchor_key != "tidb85":
            rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
        return rows

    def a2_structure(anchor_key, variant):
        rows = [verify("exactly one user table", T06_TABLE_COUNT, "1")]
        if variant == "table-composite":
            rows += [
                verify("exactly three user columns", T06_COLUMN_COUNT, "3"),
                verify(
                    "composite column order and nullability",
                    T06_A2_COLUMN_ROWS,
                    "a:int:1:NO,spare:int:2:YES,b:int:3:NO",
                ),
                verify("primary key constraint count", T06_PK_CONSTRAINT, "1"),
                verify("primary index part count", T06_PK_PARTS, "2"),
                verify("primary key members in key order", T06_A2_PK_MEMBERS, "b:1,a:2"),
            ]
        else:
            rows += [
                verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                verify("column id identity", T06_COLUMN_ROW, "id:int:1:NO"),
                verify("primary key constraint count", T06_PK_CONSTRAINT, "1"),
                verify("primary index part count", T06_PK_PARTS, "1"),
                verify("primary key member", T06_PK_MEMBER, "id:1"),
            ]
        if anchor_key != "tidb85":
            rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
        return rows

    def a2_metadata_case(anchor_key, dialect, variant, sql, rejects):
        expect = audit_expect(sql, rejects, loaded=1,
                              finding=pk_nn_finding if rejects else None)
        if anchor_key in ("mysql80", "mysql84"):
            expect["instance_facts"] = dict(T06_GIPK_FACTS)
        case = {
            "id": f"t06-a2-{anchor_key}-{variant}",
            "anchor": anchor_key,
            "dialect": dialect,
            "sql": sql,
            "policy": T06_A2_PK_NULL_PROFILE,
            "connect": dict(connects[anchor_key]),
            "args": ["--fail-on", "blocker"],
            "setup": [
                {
                    "name": "ensure t absent",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                },
            ],
            "expect": expect,
            "post_verify": [
                verify("audit did not create t", T06_TABLE_COUNT, "0"),
            ],
            "teardown": [
                {
                    "name": "drop fixture",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                },
            ],
        }
        if rejects:
            # The explicit-NULL declaration conflict is a real native negative:
            # the driver must fail with ERROR 1171 (not a connectivity or
            # permission error) and the table must stay absent afterwards.
            case["execute"] = [
                {
                    "name": "driver rejects explicit-null primary key",
                    "sql": sql,
                    "expect_rc": 1,
                    "stderr_contains": ["ERROR 1171"],
                    "verify": [
                        verify("t absent after rejected create", T06_TABLE_COUNT, "0"),
                    ],
                },
            ]
        else:
            case["execute"] = [
                {
                    "name": "driver applies the audited create",
                    "sql": sql,
                    "expect_rc": 0,
                },
            ]
            case["structure"] = a2_structure(anchor_key, variant)
        return case

    metadata_cases = []
    for anchor_key in ("mysql57", "mysql80", "mysql84", "tidb85"):
        dialect = "tidb" if anchor_key == "tidb85" else "mysql"
        for variant, sql, has_pk in (
            ("no-pk", T06_NO_PK_SQL, False),
            ("inline-pk", T06_INLINE_PK_SQL, True),
            ("table-pk", T06_TABLE_PK_SQL, True),
        ):
            expect = audit_expect(sql, not has_pk, loaded=1)
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            metadata_cases.append({
                "id": f"t06-{anchor_key}-{variant}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": sql,
                "policy": T06_ISOLATED_PROFILE,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": sql,
                        "expect_rc": 0,
                    },
                ],
                "structure": structure(anchor_key, has_pk),
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })
        for variant, sql, rejects in (
            ("table-single", T06_TABLE_PK_SQL, False),
            ("table-composite", T06_A2_COMPOSITE_PK_SQL, False),
            ("explicit-null-table", T06_A2_NULL_TABLE_SQL, True),
            ("explicit-null-inline", T06_A2_NULL_INLINE_SQL, True),
        ):
            metadata_cases.append(a2_metadata_case(anchor_key, dialect, variant, sql, rejects))
        # A3 default-representation: the presence policy must still reject
        # only column `a`, while the server-side oracle distinguishes SQL
        # NULL (a and b store COLUMN_DEFAULT IS NULL) from the string
        # literals 'NULL' and '<nil>' via HEX bytes. The driver CREATE must
        # succeed even though the product audit rejects.
        a3_matrix_expect = audit_expect(T06_A3_MATRIX_SQL, True, loaded=1, finding={
            "rule_id": T06_DEFAULT_RULE,
            "message": 'column "a" should define a default value',
            "metadata": {"table": "t", "column": "a", "type": "varchar(8)"},
        })
        if anchor_key in ("mysql80", "mysql84"):
            a3_matrix_expect["instance_facts"] = dict(T06_GIPK_FACTS)
        metadata_cases.append({
            "id": f"t06-a3-{anchor_key}-default-representation",
            "anchor": anchor_key,
            "dialect": dialect,
            "sql": T06_A3_MATRIX_SQL,
            "policy": T06_A2_DEFAULT_PROFILE,
            "connect": dict(connects[anchor_key]),
            "args": ["--fail-on", "blocker"],
            "setup": [
                {
                    "name": "ensure t absent",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                },
            ],
            "expect": a3_matrix_expect,
            "post_verify": [
                verify("audit did not create t", T06_TABLE_COUNT, "0"),
            ],
            "execute": [
                {
                    "name": "driver applies the audited create",
                    "sql": T06_A3_MATRIX_SQL,
                    "expect_rc": 0,
                },
            ],
            "structure": [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exactly four user columns", T06_COLUMN_COUNT, "4"),
                verify(
                    "four varchar(8) columns in declared order",
                    T06_A2_COLUMN_ROWS,
                    "a:varchar:1:YES,b:varchar:2:YES,c:varchar:3:YES,d:varchar:4:YES",
                ),
                verify(
                    "all four varchar lengths",
                    "SELECT GROUP_CONCAT(CHARACTER_MAXIMUM_LENGTH ORDER BY ORDINAL_POSITION) "
                    "FROM information_schema.COLUMNS "
                    "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t'",
                    "8,8,8,8",
                ),
                verify("no primary key constraint", T06_PK_CONSTRAINT, "0"),
                verify(
                    "default null flags and raw bytes",
                    T06_A3_DEFAULT_ROWS,
                    "a:1:-,b:1:-,c:0:4E554C4C,d:0:3C6E696C3E",
                ),
            ],
            "teardown": [
                {
                    "name": "drop fixture",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                },
            ],
        })
        # A3 null-drop-state: with the typed NULL fix the sibling DEFAULT NULL
        # column is provably independent of the dropped column, so the whole
        # three-statement batch stays complete/pass while the driver replays
        # each statement against the live anchor.
        a3_drop_expect = {
            "exit": 0,
            "verdict": "pass",
            "statements": 3,
            "findings": 0,
            "diagnostics": 0,
            "unsupported": 0,
            "coverage": "complete",
            "statement_coverage": ["complete", "complete", "complete"],
            "statement_sql": list(T06_A3_DROP_STATEMENTS),
            "statement_indices": [0, 1, 2],
            "evidence_gaps": 0,
            "fail_on_triggered": False,
            "rule_summary_loaded": 4,
        }
        if anchor_key in ("mysql80", "mysql84"):
            a3_drop_expect["instance_facts"] = dict(T06_GIPK_FACTS)
        metadata_cases.append({
            "id": f"t06-a3-{anchor_key}-null-drop-state",
            "anchor": anchor_key,
            "dialect": dialect,
            "sql": T06_A3_DROP_STATE_SQL,
            "policy": T06_A3_DROP_PROFILE,
            "connect": dict(connects[anchor_key]),
            "args": ["--fail-on", "blocker"],
            "setup": [
                {
                    "name": "ensure t absent",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                },
            ],
            "expect": a3_drop_expect,
            "post_verify": [
                verify("audit did not create t", T06_TABLE_COUNT, "0"),
            ],
            "execute": [
                {
                    "name": "driver applies audited create",
                    "sql": T06_A3_DROP_STATEMENTS[0],
                    "expect_rc": 0,
                    "verify": [
                        verify(
                            "three columns after create",
                            T06_A2_COLUMN_ROWS,
                            "id:int:1:NO,obsolete:int:2:YES,keep_c:varchar:3:YES",
                        ),
                        verify(
                            "keep_c stores SQL NULL default",
                            T06_A3_KEEPC_COLUMN,
                            "keep_c:varchar:8:YES:1",
                        ),
                        verify("primary key member", T06_PK_MEMBER, "id:1"),
                    ],
                },
                {
                    "name": "driver drops obsolete",
                    "sql": T06_A3_DROP_STATEMENTS[1],
                    "expect_rc": 0,
                    "verify": [
                        verify(
                            "obsolete dropped, order id/keep_c",
                            T06_A2_COLUMN_ROWS,
                            "id:int:1:NO,keep_c:varchar:2:YES",
                        ),
                        verify(
                            "keep_c still SQL NULL default",
                            T06_A3_KEEPC_COLUMN,
                            "keep_c:varchar:8:YES:1",
                        ),
                        verify("primary key member", T06_PK_MEMBER, "id:1"),
                    ],
                },
                {
                    "name": "driver creates index on keep_c",
                    "sql": T06_A3_DROP_STATEMENTS[2],
                    "expect_rc": 0,
                },
            ],
            "structure": [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify(
                    "final columns id and keep_c",
                    T06_A2_COLUMN_ROWS,
                    "id:int:1:NO,keep_c:varchar:2:YES",
                ),
                verify(
                    "indexes PRIMARY(id) and idx_keep(keep_c)",
                    T06_A3_INDEX_ROWS,
                    "PRIMARY:id:1,idx_keep:keep_c:1",
                ),
            ],
            "teardown": [
                {
                    "name": "drop fixture",
                    "sql": "DROP TABLE IF EXISTS t",
                    "expect_rc": 0,
                    "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                },
            ],
        })

        # T06-A4 (issue #85): provider default-identity on a live snapshot.
        # Unlike every earlier metadata case the physical CREATE lives in
        # setup, so the audited batch can only be answered from the real
        # information_schema read — the input AST carries no defaults at all.
        # Variants: drop-d-text-null = A (stored 'NULL' sibling stays
        # conservative → review/unverified), drop-c-text-nil = B (drop the
        # literal column itself, '<nil>' sibling also conservative), and
        # drop-d-null-control = C (stored SQL NULL sibling → pass/complete).
        for variant, setup_sql, setup_defaults, drop_sql, drop_statements, dropped, remaining_columns, remaining_defaults, expect in (
            (
                "drop-d-text-null", T06_A4_SETUP_AB_SQL, T06_A4_SETUP_DEFAULTS_AB,
                T06_A4_DROP_D_SQL, T06_A4_DROP_D_STATEMENTS, "d",
                T06_A4_AFTER_DROP_D_COLUMNS, T06_A4_AFTER_DROP_D_DEFAULTS_AB,
                {
                    "exit": 0,
                    "verdict": "review",
                    "statements": 2,
                    "findings": 0,
                    "diagnostics": 0,
                    "unsupported": 0,
                    "coverage": "unverified",
                    "statement_coverage": ["complete", "unverified"],
                    "statement_sql": list(T06_A4_DROP_D_STATEMENTS),
                    "statement_indices": [0, 1],
                    "evidence_gaps": 1,
                    "evidence_gap_entries": [{
                        "index": 1,
                        "rule_id": "ddl.create_index.columns.exists.require",
                        "reason_code": "unknown_table_state",
                        "required_facts": ["target_table.columns", "target_table.existence"],
                    }],
                    "fail_on_triggered": False,
                    "rule_summary_loaded": 3,
                },
            ),
            (
                "drop-c-text-nil", T06_A4_SETUP_AB_SQL, T06_A4_SETUP_DEFAULTS_AB,
                T06_A4_DROP_C_SQL, T06_A4_DROP_C_STATEMENTS, "c",
                T06_A4_AFTER_DROP_C_COLUMNS, T06_A4_AFTER_DROP_C_DEFAULTS_AB,
                {
                    "exit": 0,
                    "verdict": "review",
                    "statements": 2,
                    "findings": 0,
                    "diagnostics": 0,
                    "unsupported": 0,
                    "coverage": "unverified",
                    "statement_coverage": ["complete", "unverified"],
                    "statement_sql": list(T06_A4_DROP_C_STATEMENTS),
                    "statement_indices": [0, 1],
                    "evidence_gaps": 1,
                    "evidence_gap_entries": [{
                        "index": 1,
                        "rule_id": "ddl.create_index.columns.exists.require",
                        "reason_code": "unknown_table_state",
                        "required_facts": ["target_table.columns", "target_table.existence"],
                    }],
                    "fail_on_triggered": False,
                    "rule_summary_loaded": 3,
                },
            ),
            (
                "drop-d-null-control", T06_A4_SETUP_C_SQL, T06_A4_SETUP_DEFAULTS_C,
                T06_A4_DROP_D_SQL, T06_A4_DROP_D_STATEMENTS, "d",
                T06_A4_AFTER_DROP_D_COLUMNS, T06_A4_AFTER_DROP_D_DEFAULTS_C,
                {
                    "exit": 0,
                    "verdict": "pass",
                    "statements": 2,
                    "findings": 0,
                    "diagnostics": 0,
                    "unsupported": 0,
                    "coverage": "complete",
                    "statement_coverage": ["complete", "complete"],
                    "statement_sql": list(T06_A4_DROP_D_STATEMENTS),
                    "statement_indices": [0, 1],
                    "evidence_gaps": 0,
                    "fail_on_triggered": False,
                    "rule_summary_loaded": 3,
                },
            ),
        ):
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            metadata_cases.append({
                "id": f"t06-a4-{anchor_key}-{variant}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": drop_sql,
                "policy": T06_A4_PROFILE,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure fixture absent",
                        "sql": f"DROP TABLE IF EXISTS {T06_A4_TABLE}",
                        "expect_rc": 0,
                        "verify": [verify("fixture absent before setup", T06_A4_TABLE_COUNT, "0")],
                    },
                    {
                        "name": "driver builds the audited initial state",
                        "sql": setup_sql,
                        "expect_rc": 0,
                        "verify": [
                            verify("five columns in declared order", T06_A4_COLUMN_ROWS, T06_A4_SETUP_COLUMNS),
                            verify("default null flags and raw bytes", T06_A4_DEFAULT_ROWS, setup_defaults),
                            verify("primary key member", T06_A4_PK_MEMBER, "id:1"),
                        ],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not change columns", T06_A4_COLUMN_ROWS, T06_A4_SETUP_COLUMNS),
                    verify("audit did not change defaults", T06_A4_DEFAULT_ROWS, setup_defaults),
                    verify("audit kept primary key member", T06_A4_PK_MEMBER, "id:1"),
                    verify("audit did not create idx_b", T06_A4_IDX_B_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": f"driver drops {dropped}",
                        "sql": drop_statements[0],
                        "expect_rc": 0,
                        "verify": [
                            verify(f"{dropped} dropped, order pinned", T06_A4_COLUMN_ROWS, remaining_columns),
                            verify("remaining defaults unchanged", T06_A4_DEFAULT_ROWS, remaining_defaults),
                            verify("primary key member", T06_A4_PK_MEMBER, "id:1"),
                        ],
                    },
                    {
                        "name": "driver creates index idx_b on b",
                        "sql": drop_statements[1],
                        "expect_rc": 0,
                    },
                ],
                "structure": [
                    verify("exactly one user table", T06_A4_TABLE_COUNT, "1"),
                    verify("final columns after replay", T06_A4_COLUMN_ROWS, remaining_columns),
                    verify("indexes PRIMARY(id) and idx_b(b)", T06_A4_INDEX_ROWS, T06_A4_FINAL_INDEXES),
                ],
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": f"DROP TABLE IF EXISTS {T06_A4_TABLE}",
                        "expect_rc": 0,
                        "verify": [verify("no residual fixture", T06_A4_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A5 (issue #85): declared-length policy on a live connection.
        # The audited CREATE declares N under utf8mb4; the policy boundary
        # (reject for N=9, pass for 7/8) must coexist with the native CREATE
        # always succeeding — a team policy is not a database refusal. The
        # post-audit catalog proves the product never executed the DDL, then
        # the driver replays it and the structure oracle pins characters vs
        # octets as two independent fields.
        for kind_key, keyword, rule_id, profile, message in (
            ("char", "CHAR", T06_A5_CHAR_RULE, T06_A5_CHAR_PROFILE, T06_A5_CHAR_MESSAGE),
            ("varchar", "VARCHAR", T06_A5_VARCHAR_RULE, T06_A5_VARCHAR_PROFILE, T06_A5_VARCHAR_MESSAGE),
        ):
            for variant, n in (("below", 7), ("at", 8), ("above", 9)):
                sql = t06_a5_sql(keyword, n, anchored=True)
                expect = audit_expect(sql, n > 8, loaded=1, finding={
                    "rule_id": rule_id,
                    "message": message,
                    "metadata": {"table": "t", "column": "c", "limit": 8, "actual": 9},
                } if n > 8 else None)
                if anchor_key in ("mysql80", "mysql84"):
                    expect["instance_facts"] = dict(T06_GIPK_FACTS)
                structure_rows = [
                    verify("exactly one user table", T06_TABLE_COUNT, "1"),
                    verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                    verify(
                        "column c identity",
                        T06_COLUMN_ROW,
                        f"c:{kind_key}:1:YES",
                    ),
                    verify(
                        "declared chars and octets are independent fields",
                        T06_A5_LENGTH_PAIR,
                        f"{n}:{4 * n}",
                    ),
                    verify(
                        "utf8mb4 charset and binary collation",
                        T06_A5_CHARSET,
                        "utf8mb4:utf8mb4_bin",
                    ),
                    verify("primary key constraint count", T06_PK_CONSTRAINT, "0"),
                    verify("primary index part count", T06_PK_PARTS, "0"),
                ]
                if anchor_key != "tidb85":
                    structure_rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
                metadata_cases.append({
                    "id": f"t06-a5-{anchor_key}-{kind_key}-{variant}",
                    "anchor": anchor_key,
                    "dialect": dialect,
                    "sql": sql,
                    "policy": profile,
                    "connect": dict(connects[anchor_key]),
                    "args": ["--fail-on", "blocker"],
                    "setup": [
                        {
                            "name": "ensure t absent",
                            "sql": "DROP TABLE IF EXISTS t",
                            "expect_rc": 0,
                            "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                        },
                    ],
                    "expect": expect,
                    "post_verify": [
                        verify("audit did not create t", T06_TABLE_COUNT, "0"),
                    ],
                    "execute": [
                        {
                            "name": "driver applies the audited create",
                            "sql": sql,
                            "expect_rc": 0,
                        },
                    ],
                    "structure": structure_rows,
                    "teardown": [
                        {
                            "name": "drop fixture",
                            "sql": "DROP TABLE IF EXISTS t",
                            "expect_rc": 0,
                            "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                        },
                    ],
                })

        # T06-A7 (issue #85): eight anchored roles separate product-side
        # declared-declaration facts from the native resolved metadata —
        # an empty product field is "not declared", never an observed
        # server default. The mismatch case is a true native negative
        # (ERROR 1253, table stays absent); every other role proves the
        # driver replay succeeds even under a product reject, because a
        # team policy is not a database refusal.
        a7_metadata_specs = (
            {
                "variant": "column-pair",
                "policy": T06_A7_CS_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16) CHARACTER SET utf8mb4 "
                        "COLLATE utf8mb4_bin) CHARACTER SET utf8mb4 "
                        "COLLATE=utf8mb4_general_ci;"),
                "expect_reject": False,
                "finding": None,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_bin",
                "table_collate": "utf8mb4_general_ci",
            },
            {
                "variant": "column-charset-denied",
                "policy": T06_A7_CS_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16) CHARACTER SET latin1 "
                        "COLLATE latin1_bin) CHARACTER SET utf8mb4 "
                        "COLLATE=utf8mb4_bin;"),
                "expect_reject": True,
                "finding": a7_charset_finding,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:16",
                "column_cc": "latin1:latin1_bin",
                "table_collate": "utf8mb4_bin",
            },
            {
                "variant": "column-collation-denied",
                "policy": T06_A7_CC_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16) CHARACTER SET utf8mb4 "
                        "COLLATE utf8mb4_general_ci) CHARACTER SET utf8mb4 "
                        "COLLATE=utf8mb4_bin;"),
                "expect_reject": True,
                "finding": a7_collation_finding,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_general_ci",
                "table_collate": "utf8mb4_bin",
            },
            {
                "variant": "column-partial",
                "policy": T06_A7_CM_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16) COLLATE utf8mb4_bin) "
                        "CHARACTER SET latin1 COLLATE=latin1_bin;"),
                "expect_reject": True,
                "finding": a7_together_finding,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_bin",
                "table_collate": "latin1_bin",
            },
            {
                "variant": "column-mismatch",
                "policy": T06_A7_CM_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16) CHARACTER SET utf8mb4 "
                        "COLLATE latin1_bin);"),
                "expect_reject": True,
                "finding": {
                    "rule_id": T06_A7_CM_RULE,
                    "message": T06_A7_CM_MISMATCH_ANCHOR_MESSAGE,
                    "metadata": {
                        "table": "t", "column": "c", "charset": "utf8mb4",
                        "collation": "latin1_bin",
                    },
                },
                "native_rc": 1,
                "native_stderr": ["ERROR 1253"],
                "column_row": None,
                "length_pair": None,
                "column_cc": None,
                "table_collate": None,
            },
            {
                "variant": "table-allowed",
                "policy": T06_A7_TC_PROFILE,
                "sql": "CREATE TABLE t (c VARCHAR(16)) COLLATE=utf8mb4_bin;",
                "expect_reject": False,
                "finding": None,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_bin",
                "table_collate": "utf8mb4_bin",
            },
            {
                "variant": "table-denied",
                "policy": T06_A7_TC_PROFILE,
                "sql": "CREATE TABLE t (c VARCHAR(16)) COLLATE=utf8mb4_general_ci;",
                "expect_reject": True,
                "finding": a7_table_finding,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_general_ci",
                "table_collate": "utf8mb4_general_ci",
            },
            {
                "variant": "table-inheritance",
                "policy": T06_A7_CM_PROFILE,
                "sql": ("CREATE TABLE t (c VARCHAR(16)) CHARACTER SET utf8mb4 "
                        "COLLATE=utf8mb4_bin;"),
                "expect_reject": False,
                "finding": None,
                "native_rc": 0,
                "column_row": "c:varchar:1:YES",
                "length_pair": "16:64",
                "column_cc": "utf8mb4:utf8mb4_bin",
                "table_collate": "utf8mb4_bin",
            },
        )
        for spec_row in a7_metadata_specs:
            expect = audit_expect(
                spec_row["sql"], spec_row["expect_reject"], loaded=1,
                finding=spec_row["finding"])
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            case = {
                "id": f"t06-a7-{anchor_key}-{spec_row['variant']}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": spec_row["sql"],
                "policy": spec_row["policy"],
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            }
            if spec_row["native_rc"] == 0:
                case["execute"] = [
                    {
                        "name": "driver applies the audited create",
                        "sql": spec_row["sql"],
                        "expect_rc": 0,
                    },
                ]
                structure_rows = [
                    verify("exactly one user table", T06_TABLE_COUNT, "1"),
                    verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                    verify("column c identity", T06_COLUMN_ROW,
                           spec_row["column_row"]),
                    verify(
                        "declared chars and octets are independent fields",
                        T06_A5_LENGTH_PAIR, spec_row["length_pair"]),
                    verify(
                        "resolved column charset and collation",
                        T06_A5_CHARSET, spec_row["column_cc"]),
                    verify(
                        "resolved table collation",
                        T06_A7_TABLE_COLLATION, spec_row["table_collate"]),
                    verify("primary key constraint count", T06_PK_CONSTRAINT, "0"),
                    verify("primary index part count", T06_PK_PARTS, "0"),
                ]
                if anchor_key != "tidb85":
                    structure_rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
                case["structure"] = structure_rows
            else:
                case["execute"] = [
                    {
                        "name": "driver rejects the mismatched collation",
                        "sql": spec_row["sql"],
                        "expect_rc": 1,
                        "stderr_contains": list(spec_row["native_stderr"]),
                        "verify": [
                            verify("t absent after rejected create",
                                   T06_TABLE_COUNT, "0"),
                        ],
                    },
                ]
            metadata_cases.append(case)

        # T06-A8 (issue #85): four anchored roles prove comment content is a
        # decoded string fact, not SQL literal text — the driver replays the
        # same audited CREATE under an explicit utf8mb4 session (recorded via
        # @@character_set_client stdout) and the structure oracle pins the
        # raw comment plus CHAR_LENGTH/OCTET_LENGTH/HEX so a missing row can
        # never masquerade as an empty comment. The expected HEX constants
        # below are frozen UTF-8 encodings of the declared literals, never
        # derived from product output.
        a8_metadata_specs = (
            {
                "variant": "column-empty",
                "policy": T06_A8_COLUMN_PROFILE,
                "sql": "CREATE TABLE t (c INT COMMENT '');",
                "expect_reject": True,
                "finding": a8_column_finding,
                "column_row": "c:int:1:YES",
                "table_comment": "",
                "table_stats": "0:0:",
                "column_comment": "",
                "column_stats": "0:0:",
            },
            {
                "variant": "column-decoded",
                "policy": T06_A8_COLUMN_PROFILE,
                "sql": ("CREATE TABLE t (c INT COMMENT 'it''s 中文') "
                        "COMMENT='表注';"),
                "expect_reject": False,
                "finding": None,
                "column_row": "c:int:1:YES",
                "table_comment": "表注",
                "table_stats": "2:6:E8A1A8E6B3A8",
                "column_comment": "it's 中文",
                "column_stats": "7:11:6974277320E4B8ADE69687",
            },
            {
                "variant": "table-rune-at",
                "policy": T06_A8_LENGTH_PROFILE,
                "sql": ("CREATE TABLE t (c INT COMMENT 'col') "
                        "COMMENT='中文注中文注ab';"),
                "expect_reject": False,
                "finding": None,
                "column_row": "c:int:1:YES",
                "table_comment": "中文注中文注ab",
                "table_stats": "8:20:E4B8ADE69687E6B3A8E4B8ADE69687E6B3A86162",
                "column_comment": "col",
                "column_stats": "3:3:636F6C",
            },
            {
                "variant": "table-rune-above",
                "policy": T06_A8_LENGTH_PROFILE,
                "sql": ("CREATE TABLE t (c INT COMMENT 'col') "
                        "COMMENT='中文注中文注abc';"),
                "expect_reject": True,
                "finding": a8_length_finding,
                "column_row": "c:int:1:YES",
                "table_comment": "中文注中文注abc",
                "table_stats": "9:21:E4B8ADE69687E6B3A8E4B8ADE69687E6B3A8616263",
                "column_comment": "col",
                "column_stats": "3:3:636F6C",
            },
        )
        for spec_row in a8_metadata_specs:
            expect = audit_expect(
                spec_row["sql"], spec_row["expect_reject"], loaded=1,
                finding=spec_row["finding"])
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            structure_rows = [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                verify("column c identity", T06_COLUMN_ROW,
                       spec_row["column_row"]),
                verify("raw table comment", T06_A8_TABLE_COMMENT_RAW,
                       spec_row["table_comment"]),
                verify("table comment chars:octets:hex",
                       T06_A8_TABLE_COMMENT_STATS, spec_row["table_stats"]),
                verify("raw column comment", T06_A8_COLUMN_COMMENT_RAW,
                       spec_row["column_comment"]),
                verify("column comment chars:octets:hex",
                       T06_A8_COLUMN_COMMENT_STATS, spec_row["column_stats"]),
                verify("primary key constraint count", T06_PK_CONSTRAINT, "0"),
                verify("primary index part count", T06_PK_PARTS, "0"),
            ]
            if anchor_key != "tidb85":
                structure_rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a8-{anchor_key}-{spec_row['variant']}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": spec_row["sql"],
                "policy": spec_row["policy"],
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": T06_A8_DELIVER_CHARSET + spec_row["sql"],
                        "expect_rc": 0,
                        "stdout_contains": ["utf8mb4"],
                    },
                ],
                "structure": structure_rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A9 (issue #85): four anchored roles prove the driver stores the
        # declared audit columns — the product policy verdict (including the
        # single-role rejects B/C) never substitutes for native execution.
        # The oracle pins semantic booleans (frozen CURRENT_TIMESTAMP default
        # whitelist, normalized EXTRA for the ON UPDATE marker) while the raw
        # ordered column rows are recorded verbatim as an observation step.
        a9_pair_sql = (
            "CREATE TABLE t (id INT PRIMARY KEY, created_at DATETIME NOT NULL "
            "DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT "
            "CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP);"
        )
        a9_metadata_specs = (
            {
                "variant": "complete-pair",
                "sql": a9_pair_sql,
                "expect_reject": False,
                "finding": None,
                "column_list": "id:int:1:NO:-,created_at:datetime:2:NO:0,updated_at:datetime:3:NO:0",
                "column_count": "3",
                "roles": (("created_at", ""), ("updated_at", "on update current_timestamp")),
            },
            {
                "variant": "missing-created",
                "sql": ("CREATE TABLE t (id INT PRIMARY KEY, updated_at "
                        "DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP "
                        "ON UPDATE CURRENT_TIMESTAMP);"),
                "expect_reject": True,
                "finding": a9_created_finding,
                "column_list": "id:int:1:NO:-,updated_at:datetime:2:NO:0",
                "column_count": "2",
                "roles": (("updated_at", "on update current_timestamp"),),
            },
            {
                "variant": "missing-updated",
                "sql": ("CREATE TABLE t (id INT PRIMARY KEY, created_at "
                        "DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);"),
                "expect_reject": True,
                "finding": a9_updated_finding,
                "column_list": "id:int:1:NO:-,created_at:datetime:2:NO:0",
                "column_count": "2",
                "roles": (("created_at", ""),),
            },
            {
                "variant": "now-spelling",
                "sql": ("CREATE TABLE t (id INT PRIMARY KEY, created_at "
                        "DATETIME NOT NULL DEFAULT NOW(), updated_at "
                        "DATETIME NOT NULL DEFAULT NOW() ON UPDATE NOW());"),
                "expect_reject": False,
                "finding": None,
                "column_list": "id:int:1:NO:-,created_at:datetime:2:NO:0,updated_at:datetime:3:NO:0",
                "column_count": "3",
                "roles": (("created_at", ""), ("updated_at", "on update current_timestamp")),
            },
        )
        for spec_row in a9_metadata_specs:
            expect = audit_expect(
                spec_row["sql"], spec_row["expect_reject"], loaded=1,
                finding=spec_row["finding"])
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            structure_rows = [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exactly expected columns", T06_COLUMN_COUNT,
                       spec_row["column_count"]),
                verify("ordered column identity", T06_A9_COLUMN_LIST,
                       spec_row["column_list"]),
            ]
            for column, want_extra in spec_row["roles"]:
                structure_rows += [
                    verify(f"{column} default is frozen CURRENT_TIMESTAMP spelling",
                           t06_a9_column_default_ok(column), "1"),
                    verify(f"{column} extra normalized", t06_a9_extra_normalized(column),
                           want_extra),
                ]
            structure_rows += [
                verify("primary key constraint count", T06_PK_CONSTRAINT, "1"),
                verify("primary index part count", T06_PK_PARTS, "1"),
                verify("primary key member order", T06_PK_MEMBER, "id:1"),
                verify("no extra indexes",
                       "SELECT COUNT(*) FROM information_schema.STATISTICS "
                       "WHERE TABLE_SCHEMA='golden' AND TABLE_NAME='t' AND INDEX_NAME<>'PRIMARY'",
                       "0"),
                # Read-only scalar control: the same whitelist CASE over
                # legal and malformed literals must emit the frozen join —
                # proves the strict query, not a Python-side test oracle.
                verify("extra whitelist literal control",
                       T06_A9_EXTRA_LITERAL_SQL,
                       t06_a9_extra_literal_expect()),
                # Catalog-context control (T06-A9-R2): the stored EXTRA of
                # each existing time column with one appended U+0020 still
                # folds to the sentinel — a PAD SPACE false-accept in the
                # catalog column's own collation is caught here, where the
                # literal control cannot reach it.
                verify(T06_A9_PAD_CONTEXT_ASSERT,
                       T06_A9_PAD_CONTEXT_SQL,
                       t06_a9_pad_context_expect(spec_row["roles"])),
            ]
            if anchor_key != "tidb85":
                structure_rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a9-{anchor_key}-{spec_row['variant']}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": spec_row["sql"],
                "policy": T06_A9_PROFILE,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit", T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": spec_row["sql"],
                        "expect_rc": 0,
                    },
                    {
                        "name": "raw column rows observation",
                        "sql": T06_A9_COLUMN_RAW_ROWS,
                        "expect_rc": 0,
                    },
                    {
                        "name": T06_A9_PAD_CONTEXT_OBS_NAME,
                        "sql": T06_A9_PAD_CONTEXT_OBS,
                        "expect_rc": 0,
                    },
                ],
                "structure": structure_rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A10 (issue #85): declaration-level AUTO_INCREMENT roles on real
        # catalog. pk-no-auto/init-mismatch reject on the product side while
        # the same CREATE must still succeed on the driver — a policy verdict
        # never stands in for the server's own legality check. EXTRA uses the
        # same byte-exact binary comparison proven in A9-R2, but checks the
        # distinct 'auto_increment'/empty role, never the A9 time whitelist.
        # The allocator row and SHOW CREATE are recorded observations only:
        # the catalog counter (layer 2) is never promoted to an oracle and no
        # next-INSERT id (layer 3) is claimed.
        a10_meta_roles = (
            ("pk-auto", T06_A10_PK_AUTO_SQL, T06_A10_PK_PROFILE, None, "auto"),
            ("pk-no-auto", T06_A10_PK_NO_AUTO_SQL, T06_A10_PK_PROFILE,
             T06_A10_PK_FINDING, "empty"),
            ("composite", T06_A10_COMPOSITE_SQL, T06_A10_PK_PROFILE, None,
             "composite"),
            ("init-match", T06_A10_INIT_MATCH_SQL, T06_A10_INIT_PROFILE, None,
             "auto"),
            ("init-mismatch", T06_A10_INIT_MISMATCH_SQL, T06_A10_INIT_PROFILE,
             T06_A10_INIT_FINDING, "auto"),
        )
        for role, sql, profile, finding, shape in a10_meta_roles:
            expect = audit_expect(
                sql, finding is not None, loaded=1, finding=finding)
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            rows = [verify("exactly one user table", T06_TABLE_COUNT, "1")]
            if shape == "composite":
                rows += [
                    verify("exactly two user columns", T06_COLUMN_COUNT, "2"),
                    verify("ordered column identity", T06_A2_COLUMN_ROWS,
                           "id:bigint:1:NO,tenant_id:int:2:NO"),
                    verify("id extra exactly empty",
                           t06_a10_extra_exact("id", ""), "1"),
                    verify("tenant_id extra exactly empty",
                           t06_a10_extra_exact("tenant_id", ""), "1"),
                    verify("primary key constraint count", T06_PK_CONSTRAINT,
                           "1"),
                    verify("primary index part count", T06_PK_PARTS, "2"),
                    verify("primary key members in key order",
                           T06_A2_PK_MEMBERS, "id:1,tenant_id:2"),
                ]
            else:
                want_extra = "auto_increment" if shape == "auto" else ""
                rows += [
                    verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                    verify("column id identity", T06_COLUMN_ROW,
                           "id:bigint:1:NO"),
                    verify("id extra byte-exact",
                           t06_a10_extra_exact("id", want_extra), "1"),
                    verify("primary key constraint count", T06_PK_CONSTRAINT,
                           "1"),
                    verify("primary index part count", T06_PK_PARTS, "1"),
                    verify("primary key member", T06_PK_MEMBER, "id:1"),
                ]
            rows.append(verify("no extra indexes", T06_A10_NO_SECONDARY, "0"))
            if anchor_key != "tidb85":
                rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a10-{anchor_key}-{role}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": sql,
                "policy": profile,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit",
                                          T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": sql,
                        "expect_rc": 0,
                    },
                    {
                        "name": T06_A10_EXTRA_RAW_NAME,
                        "sql": T06_A10_EXTRA_RAW,
                        "expect_rc": 0,
                    },
                    {
                        "name": T06_A10_ALLOCATOR_OBS_NAME,
                        "sql": T06_A10_ALLOCATOR_OBS,
                        "expect_rc": 0,
                    },
                    {
                        "name": T06_A10_SHOW_CREATE_OBS_NAME,
                        "sql": T06_A10_SHOW_CREATE_OBS,
                        "expect_rc": 0,
                    },
                ],
                "structure": rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A11 (issue #85): single-member-PK BIGINT/UNSIGNED roles on real
        # catalog. bigint-reject/unsigned-reject fail on the product side
        # while the same CREATE must still succeed on the driver — a policy
        # verdict never stands in for the server's own legality check.
        # DATA_TYPE and COLUMN_TYPE stay separate oracles: bigint+int
        # prove the family, the finite complete-form whitelist proves the
        # exact rendering (unsigned is a COLUMN_TYPE fact, never inferred
        # from DATA_TYPE or the product's spec.Unsigned), and the verbatim
        # record keeps the original bytes. EXTRA must be byte-exact empty —
        # no auto_increment or generated marker may ride along.
        a11_meta_roles = (
            ("bigint-pass", T06_A11_BIGINT_PASS_SQL, T06_A11_BIGINT_PROFILE,
             None, "bigint"),
            ("bigint-reject", T06_A11_BIGINT_REJECT_SQL,
             T06_A11_BIGINT_PROFILE, T06_A11_BIGINT_FINDING, "int"),
            ("unsigned-pass", T06_A11_UNSIGNED_PASS_SQL,
             T06_A11_UNSIGNED_PROFILE, None, "bigint"),
            ("unsigned-reject", T06_A11_UNSIGNED_REJECT_SQL,
             T06_A11_UNSIGNED_PROFILE, T06_A11_UNSIGNED_FINDING, "bigint"),
        )
        for role, sql, profile, finding, data_type in a11_meta_roles:
            expect = audit_expect(
                sql, finding is not None, loaded=1, finding=finding)
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            rows = [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                verify("column id identity", T06_COLUMN_ROW,
                       f"id:{data_type}:1:NO"),
                verify("id column_type whitelist",
                       t06_a11_column_type_exact("id", role), "1"),
                verify("id extra byte-exact",
                       t06_a10_extra_exact("id", ""), "1"),
                verify("primary key constraint count", T06_PK_CONSTRAINT,
                       "1"),
                verify("primary index part count", T06_PK_PARTS, "1"),
                verify("primary key member", T06_PK_MEMBER, "id:1"),
                verify("no extra indexes", T06_A10_NO_SECONDARY, "0"),
            ]
            if anchor_key != "tidb85":
                rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a11-{anchor_key}-{role}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": sql,
                "policy": profile,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit",
                                          T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": sql,
                        "expect_rc": 0,
                    },
                    {
                        "name": T06_A11_TYPE_OBS_NAME,
                        "sql": T06_A11_TYPE_OBS,
                        "expect_rc": 0,
                    },
                ],
                "structure": rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A12 (issue #85): ordinary-column NOT NULL roles on real
        # catalog. ordinary-nullable/time-required/mixed-attribution reject on
        # the product side while the same CREATE must still succeed on the
        # driver — a policy verdict never stands in for the server's own
        # legality check. The structure oracle binds the complete ordered
        # column set (name/DATA_TYPE/ordinal/IS_NULLABLE) plus independent
        # count/PK/index checks: IS_NULLABLE=YES on a policy-rejected column
        # is the declared fact, and an exempted time/TEXT column is YES too —
        # neither path rewrites the stored declaration. No PK is declared in
        # any role, so the GIPK facts are recorded on MySQL 8.0/8.4.
        a12_meta_roles = (
            ("ordinary-nullable", T06_A12_NULLABLE_SQL, T06_A12_STRICT_PROFILE,
             T06_A12_ORDINARY_FINDING,
             "1", "golden:t:c:int:1:YES"),
            ("ordinary-not-null", T06_A12_NOT_NULL_SQL, T06_A12_STRICT_PROFILE,
             None,
             "1", "golden:t:c:int:1:NO"),
            ("time-exempt", T06_A12_TIME_SQL, T06_A12_TIME_ALLOW_PROFILE,
             None,
             "1", "golden:t:c:datetime:1:YES"),
            ("time-required", T06_A12_TIME_SQL, T06_A12_STRICT_PROFILE,
             T06_A12_TIME_FINDING,
             "1", "golden:t:c:datetime:1:YES"),
            ("mixed-attribution", T06_A12_MIXED_SQL, T06_A12_TIME_ALLOW_PROFILE,
             T06_A12_MIXED_FINDING,
             "3", "golden:t:ordinary:int:1:YES|golden:t:time_c:datetime:2:YES|"
             "golden:t:payload:text:3:YES"),
        )
        for role, sql, profile, finding, column_count, column_set in a12_meta_roles:
            expect = audit_expect(
                sql, finding is not None, loaded=1, applicable=1,
                finding=finding)
            if finding is not None:
                expect["finding_entries_full"] = [{
                    "index": 0,
                    "rule_id": finding["rule_id"],
                    "level": "blocker",
                    "message": finding["message"],
                    "metadata": dict(finding["metadata"]),
                    "line": 1, "column": 1,
                }]
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            rows = [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exact user column count", T06_COLUMN_COUNT, column_count),
                verify("ordered column set", T06_A12_COLUMN_SET, column_set),
                verify("primary key constraint count", T06_PK_CONSTRAINT, "0"),
                verify("primary index part count", T06_PK_PARTS, "0"),
                verify("no extra indexes", T06_A10_NO_SECONDARY, "0"),
            ]
            if anchor_key != "tidb85":
                rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a12-{anchor_key}-{role}",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": sql,
                "policy": profile,
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit",
                                          T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": sql,
                        "expect_rc": 0,
                    },
                ],
                "structure": rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A13 (issue #85): five type-family forbid roles per anchor. All
        # five replay the identical M create — same SQL, distinct
        # rule/profile/finding identity — and every product reject must be
        # matched by a successful driver CREATE: a policy verdict never
        # stands in for native legality. The structure oracle binds the
        # complete ordered 9-column set (name/DATA_TYPE/ordinal) plus the
        # independent count/PK/index checks.
        for family in T06_A13_RULES:
            findings = t06_a13_findings(family)
            expect = audit_expect(
                T06_A13_MIXED_SQL, True, loaded=1, applicable=1,
                finding=findings)
            expect["finding_entries_full"] = [
                {"index": 0, "rule_id": item["rule_id"], "level": "blocker",
                 "message": item["message"],
                 "metadata": dict(item["metadata"]),
                 "line": 1, "column": 1}
                for item in findings
            ]
            if anchor_key in ("mysql80", "mysql84"):
                expect["instance_facts"] = dict(T06_GIPK_FACTS)
            rows = [
                verify("exactly one user table", T06_TABLE_COUNT, "1"),
                verify("exact user column count", T06_COLUMN_COUNT, "9"),
                verify("ordered column set", T06_A13_COLUMN_SET,
                       T06_A13_COLUMN_SET_EXPECT),
                verify("primary key constraint count", T06_PK_CONSTRAINT, "0"),
                verify("primary index part count", T06_PK_PARTS, "0"),
                verify("no extra indexes", T06_A10_NO_SECONDARY, "0"),
            ]
            if anchor_key != "tidb85":
                rows.append(verify("storage engine", T06_ENGINE, "InnoDB"))
            metadata_cases.append({
                "id": f"t06-a13-{anchor_key}-{family}-mixed-hit",
                "anchor": anchor_key,
                "dialect": dialect,
                "sql": T06_A13_MIXED_SQL,
                "policy": t06_a13_profile(family),
                "connect": dict(connects[anchor_key]),
                "args": ["--fail-on", "blocker"],
                "setup": [
                    {
                        "name": "ensure t absent",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("t absent before audit",
                                          T06_TABLE_COUNT, "0")],
                    },
                ],
                "expect": expect,
                "post_verify": [
                    verify("audit did not create t", T06_TABLE_COUNT, "0"),
                ],
                "execute": [
                    {
                        "name": "driver applies the audited create",
                        "sql": T06_A13_MIXED_SQL,
                        "expect_rc": 0,
                    },
                ],
                "structure": rows,
                "teardown": [
                    {
                        "name": "drop fixture",
                        "sql": "DROP TABLE IF EXISTS t",
                        "expect_rc": 0,
                        "verify": [verify("no residual t", T06_TABLE_COUNT, "0")],
                    },
                ],
            })

        # T06-A14 (issue #85): two strict roles per family per anchor — the
        # allowed and the denied declaration. A denied product verdict never
        # stands in for native legality: every rejected CREATE must still
        # replay on the driver with rc=0, and the catalog oracle records the
        # product-specific fact — MySQL's real storage/catalog value, TiDB's
        # compatibility display, charset via the real TABLE_COLLATION
        # association — never a declaration-to-physical-storage inference.
        # Common rows pin the shared fixture shape (one table, one nullable
        # INT column, no PK, no secondary index); only the family oracle
        # differs per role. The engine family never reuses the shared
        # "all InnoDB" structure helper — MyISAM is a legal denied role.
        for family in T06_A14_RULES:
            for role in ("allowed-strict", "denied-strict"):
                denied = role == "denied-strict"
                sql = (T06_A14_DENIED_SQL[family] if denied
                       else T06_A14_ALLOWED_SQL[family])
                finding = (t06_a14_finding(family, T06_A14_RULES[family][4])
                           if denied else None)
                expect = audit_expect(
                    sql, denied, loaded=1, applicable=1, finding=finding)
                if finding is not None:
                    expect["finding_entries_full"] = [{
                        "index": 0, "rule_id": finding["rule_id"],
                        "level": "blocker", "message": finding["message"],
                        "metadata": dict(finding["metadata"]),
                        "line": 1, "column": 1}]
                if anchor_key in ("mysql80", "mysql84"):
                    expect["instance_facts"] = dict(T06_GIPK_FACTS)
                rows = [
                    verify("exactly one user table", T06_TABLE_COUNT, "1"),
                    verify("exactly one user column", T06_COLUMN_COUNT, "1"),
                    verify("column c identity", T06_COLUMN_ROW,
                           "c:int:1:YES"),
                    verify("primary key constraint count",
                           T06_PK_CONSTRAINT, "0"),
                    verify("primary index part count", T06_PK_PARTS, "0"),
                    verify("no extra indexes", T06_A10_NO_SECONDARY, "0"),
                ]
                if family == "engine":
                    rows.append(verify(
                        "engine identity", T06_A14_ENGINE_IDENTITY,
                        t06_a14_catalog_expect(anchor_key, family, role)))
                elif family == "row-format":
                    rows.append(verify(
                        "engine and row format identity",
                        T06_A14_FORMAT_IDENTITY,
                        t06_a14_catalog_expect(anchor_key, family, role)))
                else:
                    rows.append(verify(
                        "table charset identity", T06_A14_CHARSET_IDENTITY,
                        t06_a14_catalog_expect(anchor_key, family, role)))
                    rows.append(verify(
                        "charset association single row",
                        T06_A14_CHARSET_ROWS, "1"))
                metadata_cases.append({
                    "id": f"t06-a14-{anchor_key}-{family}-{role}",
                    "anchor": anchor_key,
                    "dialect": dialect,
                    "sql": sql,
                    "policy": t06_a14_profile(family),
                    "connect": dict(connects[anchor_key]),
                    "args": ["--fail-on", "blocker"],
                    "setup": [
                        {
                            "name": "ensure t absent",
                            "sql": "DROP TABLE IF EXISTS t",
                            "expect_rc": 0,
                            "verify": [verify("t absent before audit",
                                              T06_TABLE_COUNT, "0")],
                        },
                    ],
                    "expect": expect,
                    "post_verify": [
                        verify("audit did not create t", T06_TABLE_COUNT, "0"),
                    ],
                    "execute": [
                        {
                            "name": "driver applies the audited create",
                            "sql": sql,
                            "expect_rc": 0,
                        },
                    ],
                    "structure": rows,
                    "teardown": [
                        {
                            "name": "drop fixture",
                            "sql": "DROP TABLE IF EXISTS t",
                            "expect_rc": 0,
                            "verify": [verify("no residual t",
                                              T06_TABLE_COUNT, "0")],
                        },
                    ],
                })

    required_case_ids = (
        [f"T06.db.{anchor}.{kind}" for anchor in T06_ANCHORS for kind in ("ddl", "syntax_negative")]
        + [f"T06.cli.{spec['id']}" for spec in cli_cases]
        + [f"T06.meta.{spec['id']}" for spec in metadata_cases]
    )

    return {
        "policy_profile": "all-rules-disabled",
        "policy_profiles": {
            T06_ISOLATED_PROFILE: {
                "enable": {
                    T06_PK_RULE: {"enabled": True, "level": "blocker", "params": {"required": True}}
                }
            },
            T06_REQUIRED_FALSE_PROFILE: {
                "enable": {
                    T06_PK_RULE: {"enabled": True, "level": "blocker", "params": {"required": False}}
                }
            },
            T06_A2_PK_NULL_PROFILE: {
                "enable": {
                    T06_PK_NN_RULE: {"enabled": True, "level": "blocker", "params": {"required": True}}
                }
            },
            T06_A2_DEFAULT_PROFILE: {
                "enable": {
                    T06_DEFAULT_RULE: {"enabled": True, "level": "blocker", "params": {"required": True}}
                }
            },
            T06_A3_DROP_PROFILE: {
                "enable": {
                    "ddl.table.exists.create.forbid": {"enabled": True, "level": "blocker", "params": {}},
                    "ddl.table.exists.alter.require": {"enabled": True, "level": "blocker", "params": {}},
                    "ddl.alter.drop_column.exists.require": {"enabled": True, "level": "blocker", "params": {}},
                    "ddl.create_index.columns.exists.require": {
                        "enabled": True, "level": "blocker", "params": {"required": True}
                    },
                }
            },
            # T06-A4: exactly the three blockers the implementation card
            # freezes — no create.forbid, since the audited input no longer
            # contains a CREATE at all.
            T06_A4_PROFILE: {
                "enable": {
                    "ddl.table.exists.alter.require": {"enabled": True, "level": "blocker", "params": {}},
                    "ddl.alter.drop_column.exists.require": {"enabled": True, "level": "blocker", "params": {}},
                    "ddl.create_index.columns.exists.require": {
                        "enabled": True, "level": "blocker", "params": {"required": True}
                    },
                }
            },
            # T06-A5: exactly one declared-length rule at limit=8 so a
            # blocker can only come from the rule under test. The shipped
            # defaults (char warning/limit 64, varchar blocker/limit 16383)
            # stay untouched — these profiles only isolate.
            T06_A5_CHAR_PROFILE: {
                "enable": {
                    T06_A5_CHAR_RULE: {"enabled": True, "level": "blocker", "params": {"limit": 8}},
                }
            },
            T06_A5_VARCHAR_PROFILE: {
                "enable": {
                    T06_A5_VARCHAR_RULE: {"enabled": True, "level": "blocker", "params": {"limit": 8}},
                }
            },
            # T06-A7: three single-rule column isolations plus the new
            # table collation allowlist under both require_explicit
            # values. The column rules keep their real parameter names —
            # charset/collation allowlists take `values`, the match rule
            # takes `required` — and the table rule ships disabled in the
            # default policy, so these profiles enable it explicitly.
            T06_A7_CS_PROFILE: {
                "enable": {
                    T06_A7_CS_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"values": ["utf8mb4"]},
                    },
                }
            },
            T06_A7_CC_PROFILE: {
                "enable": {
                    T06_A7_CC_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"values": ["utf8mb4_bin"]},
                    },
                }
            },
            T06_A7_CM_PROFILE: {
                "enable": {
                    T06_A7_CM_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A7_TC_PROFILE: {
                "enable": {
                    T06_A7_TC_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"values": ["utf8mb4_bin"],
                                   "require_explicit": False},
                    },
                }
            },
            T06_A7_TCR_PROFILE: {
                "enable": {
                    T06_A7_TC_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"values": ["utf8mb4_bin"],
                                   "require_explicit": True},
                    },
                }
            },
            # T06-A8: three single-rule comment isolations. The require
            # rules keep their real `required` param and the length rule
            # keeps `limit` — shipped defaults stay untouched.
            T06_A8_TABLE_PROFILE: {
                "enable": {
                    T06_A8_TABLE_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A8_COLUMN_PROFILE: {
                "enable": {
                    T06_A8_COLUMN_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A8_LENGTH_PROFILE: {
                "enable": {
                    T06_A8_LENGTH_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"limit": 8},
                    },
                }
            },
            # T06-A9: exactly the audit-columns rule at blocker — the frozen
            # two-role contract cannot be masked by any other rule.
            T06_A9_PROFILE: {
                "enable": {
                    T06_A9_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            # T06-A10: two single-rule isolations. The PK rule keeps its real
            # `required` param; the init rule takes `value` (it has no
            # `required` param) — equality against the declared table option,
            # never a maximum.
            T06_A10_PK_PROFILE: {
                "enable": {
                    T06_A10_PK_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A10_INIT_PROFILE: {
                "enable": {
                    T06_A10_INIT_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"value": 8},
                    },
                }
            },
            # T06-A11: two single-rule isolations. Each keeps its real
            # `required` param at blocker — BIGINT never implies UNSIGNED,
            # UNSIGNED never implies BIGINT or AUTO_INCREMENT.
            T06_A11_BIGINT_PROFILE: {
                "enable": {
                    T06_A11_BIGINT_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A11_UNSIGNED_PROFILE: {
                "enable": {
                    T06_A11_UNSIGNED_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            # T06-A12: three single-rule isolations of the same NOT NULL
            # rule. strict and time-allow differ only in allow_time_null —
            # the parameter is the exemption switch, never a different rule.
            # not-required keeps the rule loaded but inapplicable, which must
            # never be conflated with the all-off control. Shipped defaults
            # (warning, required=true, allow_time_null=true) stay untouched.
            T06_A12_STRICT_PROFILE: {
                "enable": {
                    T06_A12_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True, "allow_time_null": False},
                    },
                }
            },
            T06_A12_TIME_ALLOW_PROFILE: {
                "enable": {
                    T06_A12_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True, "allow_time_null": True},
                    },
                }
            },
            T06_A12_NOT_REQUIRED_PROFILE: {
                "enable": {
                    T06_A12_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": False, "allow_time_null": False},
                    },
                }
            },
            # T06-A13: five type-family forbid policies, each with an
            # on/forbid-false isolated pair — the switch is the forbid
            # parameter, never a different rule. Shipped defaults
            # (enabled=true, warning, forbid=true) stay untouched.
            **{
                t06_a13_profile(family): {
                    "enable": {
                        T06_A13_RULES[family][0]: {
                            "enabled": True, "level": "blocker",
                            "params": {"forbid": True},
                        },
                    }
                }
                for family in T06_A13_RULES
            },
            **{
                t06_a13_profile(family, on=False): {
                    "enable": {
                        T06_A13_RULES[family][0]: {
                            "enabled": True, "level": "blocker",
                            "params": {"forbid": False},
                        },
                    }
                }
                for family in T06_A13_RULES
            },
            # T06-A14: three table-option allowlists, each with a
            # strict/optional isolated pair — require_explicit is the
            # switch, never a different rule. The narrowed values are test
            # configuration: shipped defaults (charset utf8+utf8mb4,
            # warning levels, require_explicit=true) stay untouched.
            **{
                t06_a14_profile(family): {
                    "enable": {
                        T06_A14_RULES[family][0]: {
                            "enabled": True, "level": "blocker",
                            "params": {"values": [T06_A14_RULES[family][3]],
                                       "require_explicit": True},
                        },
                    }
                }
                for family in T06_A14_RULES
            },
            **{
                t06_a14_profile(family, strict=False): {
                    "enable": {
                        T06_A14_RULES[family][0]: {
                            "enabled": True, "level": "blocker",
                            "params": {"values": [T06_A14_RULES[family][3]],
                                       "require_explicit": False},
                        },
                    }
                }
                for family in T06_A14_RULES
            },
            # T06-A15: the row-size rule isolated — required=true (on) and
            # required=false (not-required) are the only switches; the rule
            # never runs under the all-off control.
            T06_A15_ON_PROFILE: {
                "enable": {
                    T06_A15_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": True},
                    },
                }
            },
            T06_A15_NR_PROFILE: {
                "enable": {
                    T06_A15_RULE: {
                        "enabled": True, "level": "blocker",
                        "params": {"required": False},
                    },
                }
            },
        },
        "anchors": T06_ANCHORS,
        "ddl_steps": T06_DDL_STEPS,
        "syntax_negative": T06_SYNTAX_NEGATIVE,
        "cli_cases": cli_cases,
        "metadata_cases": metadata_cases,
        "required_case_ids": required_case_ids,
    }


def t06_a1_identity_map():
    """Frozen full-case-id → proof-role identity for T06-A1 (issue #85 R1):
    a required ID only counts when the record's self-declared kind, local
    case id, dialect, anchor, and policy profile equal the role that ID
    names — the presence of `T06.meta.t06-tidb85-no-pk` alone never proves
    the TiDB anchor executed that proof."""
    contract = t06_a1_contract()
    bound = {}
    for anchor_key in contract["anchors"]:
        bound[f"T06.db.{anchor_key}.ddl"] = {"kind": "db_ddl", "anchor": anchor_key}
        bound[f"T06.db.{anchor_key}.syntax_negative"] = {
            "kind": "db_syntax_negative", "anchor": anchor_key}
    for spec in contract["cli_cases"]:
        bound[f"T06.cli.{spec['id']}"] = {
            "kind": "cli_audit", "cli_case": spec["id"],
            "dialect": spec["dialect"], "sql": spec["sql"],
            "policy_profile": spec.get("policy") or contract["policy_profile"],
        }
    for spec in contract["metadata_cases"]:
        bound[f"T06.meta.{spec['id']}"] = {
            "kind": "cli_metadata", "cli_case": spec["id"],
            "dialect": spec["dialect"], "anchor": spec["anchor"], "sql": spec["sql"],
            "policy_profile": spec.get("policy") or contract["policy_profile"],
        }
    return bound


def t06_a1_identity_failures(artifact, manifest):
    """Bind every executed T06 record to the frozen proof role its full
    case_id names (issue #85 T06-A1-R1). Runs before kind-based dispatch so
    a record's self-declared kind/cli_case can never re-pick which manifest
    spec it satisfies: cross-anchor reuse, metadata slots refilled by
    offline records, isolated/required-false profile swaps, and duplicate
    or foreign executed records are all rejected here."""
    if manifest.get("task_id") != "T06":
        return []
    failures = []
    bound = t06_a1_identity_map()
    counts = {}
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        counts[case_id] = counts.get(case_id, 0) + 1
        role = bound.get(case_id)
        if role is None:
            continue  # the generic validator already reports unknown ids
        for field in ("kind", "cli_case", "dialect", "anchor", "policy_profile"):
            if field in role and case.get(field) != role[field]:
                failures.append(
                    f"T06-A1 {case_id}: identity {field} {case.get(field)!r} != frozen role {role[field]!r}")
        if "sql" in role and case.get("input_sql") != role["sql"]:
            failures.append(f"T06-A1 {case_id}: identity input_sql differs from the frozen statement")
    for case_id, count in sorted(counts.items()):
        if count > 1:
            failures.append(f"T06-A1 {case_id}: {count} duplicate executed records")
    return failures


def t06_a1_manifest_failures(manifest):
    if manifest.get("task_id") != "T06":
        return []
    contract = t06_a1_contract()
    failures = []
    if manifest.get("policy_profile") != contract["policy_profile"]:
        failures.append("T06-A1 default policy profile changed")
    if (manifest.get("policy") or {}).get("profiles") != contract["policy_profiles"]:
        failures.append("T06-A1 frozen policy profiles missing or changed")
    if manifest.get("anchors") != contract["anchors"]:
        failures.append("T06-A1 anchors differ from the frozen four-version fixture")
    if manifest.get("ddl_steps") != contract["ddl_steps"]:
        failures.append("T06-A1 baseline ddl_steps changed")
    if manifest.get("syntax_negative") != contract["syntax_negative"]:
        failures.append("T06-A1 baseline syntax_negative changed")
    required = manifest.get("required_case_ids") or []
    if required != contract["required_case_ids"]:
        failures.append(
            f"T06-A1 required_case_ids differ from the frozen "
            f"{len(contract['required_case_ids'])}-case denominator")
    for field, kind in (("cli_cases", "cli"), ("metadata_cases", "meta")):
        declared_list = [spec.get("id") for spec in manifest.get(field) or []]
        declared = {spec.get("id"): spec for spec in manifest.get(field) or []}
        if len(declared_list) != len(declared):
            failures.append(f"T06-A1 manifest {field} declares duplicate ids")
        frozen_ids = {spec["id"] for spec in contract[field]}
        extra_ids = sorted(set(declared) - frozen_ids)
        if extra_ids:
            failures.append(f"T06-A1 manifest {field} declares unfrozen ids {extra_ids}")
        for wanted in contract[field]:
            if declared.get(wanted["id"]) != wanted:
                failures.append(f"T06-A1 frozen oracle changed or missing: {wanted['id']}")
            if f"T06.{kind}.{wanted['id']}" not in required:
                failures.append(f"T06-A1 required case missing: {wanted['id']}")
    return failures


def t06_a1_artifact_failures(artifact, manifest):
    """T06-specific evidence assertions on top of the generic validator:
    statement identity (raw/normalized SQL, index, kind, no fabricated
    impact), exact finding identity (rule, level, message, location,
    metadata), summary counters, connectivity markers on stderr, and the
    product-reject/driver-accept coexistence for anchored no-PK cases."""
    if manifest.get("task_id") != "T06":
        return []
    contract = t06_a1_contract()
    frozen = {}
    for spec in contract["cli_cases"]:
        if spec["id"].startswith("t06-"):
            frozen[f"T06.cli.{spec['id']}"] = spec
    for spec in contract["metadata_cases"]:
        frozen[f"T06.meta.{spec['id']}"] = spec
    forbidden_stderr = (
        "Can't connect", "Access denied", "Unknown database",
        "Connection refused", "ERROR 1045", "ERROR 1044", "ERROR 1049",
        "ERROR 2002", "ERROR 2003", "ERROR 2005", "No such file",
    )
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        spec = frozen.get(case_id)
        if spec is None:
            continue
        actual = case.get("actual") or {}
        stderr = actual.get("stderr") or ""
        for marker in forbidden_stderr:
            if marker.lower() in stderr.lower():
                failures.append(f"T06-A1 {case_id}: stderr carries connectivity/permission marker {marker!r}")
        try:
            parsed = json.loads(actual.get("stdout") or "")
        except (json.JSONDecodeError, TypeError):
            continue  # the generic validator already reports unparseable stdout
        statements = parsed.get("statements") or []
        # Statement count and per-statement SQL identity derive from the
        # frozen spec — single-statement A1/A2 cases stay single, while the
        # A3 three-statement drop path must record all three verbatim.
        want_sql = spec["expect"].get("statement_sql") or [spec["sql"]]
        if len(statements) != len(want_sql):
            failures.append(f"T06-A1 {case_id}: statements {len(statements)} != frozen {len(want_sql)}")
            continue
        for idx, statement in enumerate(statements):
            want_raw = want_sql[idx]
            want_norm = want_raw[:-1] if want_raw.endswith(";") else want_raw
            if (statement.get("index") != idx or statement.get("kind") != "ddl"
                    or statement.get("raw_sql") != want_raw
                    or statement.get("normalized_sql") != want_norm):
                failures.append(f"T06-A1 {case_id}: statement {idx} identity mismatch: {statement!r}")
            if statement.get("impact") is not None:
                failures.append(f"T06-A1 {case_id}: statement {idx} impact must not be fabricated")
        findings = [f for s in statements for f in (s.get("findings") or [])]
        summary = parsed.get("summary") or {}
        rejects = spec["expect"]["exit"] == 1
        if rejects:
            entries_full = spec["expect"].get("finding_entries_full")
            if entries_full is not None:
                # Multi-finding contract (T06-A9): compare complete finding
                # entries as a multiset — statement index, statement kind,
                # rule, level, message, exact metadata map, and location per
                # entry. Ordering is normalized but multiplicities are
                # preserved, so duplicated or collapsed entries still fail.
                # Expected entries keep the frozen manifest shorthand
                # (index/line/column at top level); actual findings are
                # validated strictly — statement_kind must be present and
                # exactly "ddl", location must be a real object carrying
                # integer line/column, metadata must be a real map, and a
                # present statement_index must agree with its enclosing
                # statement (the omitempty-absent field stays legal as the
                # enclosing statement's index). No missing actual field is
                # ever back-filled from a default.
                indexed_findings = [
                    (s.get("index"), f)
                    for s in statements
                    for f in (s.get("findings") or [])
                ]
                for stmt_index, finding in indexed_findings:
                    if not isinstance(finding, dict):
                        failures.append(
                            f"T06-A1 {case_id}: finding is not an object: {finding!r}")
                        continue
                    if finding.get("statement_kind") != "ddl":
                        failures.append(
                            f"T06-A1 {case_id}: finding statement_kind must be present "
                            f"and 'ddl': {finding!r}")
                    if ("statement_index" in finding
                            and finding["statement_index"] != stmt_index):
                        failures.append(
                            f"T06-A1 {case_id}: finding statement_index "
                            f"{finding['statement_index']!r} disagrees with enclosing "
                            f"statement {stmt_index!r}")
                    location = finding.get("location")
                    if (not isinstance(location, dict)
                            or not isinstance(location.get("line"), int)
                            or not isinstance(location.get("column"), int)):
                        failures.append(
                            f"T06-A1 {case_id}: finding location missing or "
                            f"malformed: {location!r}")
                    if not isinstance(finding.get("metadata"), dict):
                        failures.append(
                            f"T06-A1 {case_id}: finding metadata missing or "
                            f"non-object: {finding.get('metadata')!r}")

                def canon_expect(entry):
                    return (
                        entry.get("index", 0), "ddl",
                        entry.get("rule_id"), entry.get("level"),
                        entry.get("message"),
                        entry.get("line"), entry.get("column"),
                        tuple(sorted((entry.get("metadata") or {}).items())),
                    )

                def canon_actual(pair):
                    stmt_index, finding = pair
                    if not isinstance(finding, dict):
                        return ("__malformed__", repr(finding))
                    location = finding.get("location")
                    metadata = finding.get("metadata")
                    return (
                        finding.get("statement_index", stmt_index),
                        finding.get("statement_kind"),
                        finding.get("rule_id"), finding.get("level"),
                        finding.get("message"),
                        location.get("line") if isinstance(location, dict) else None,
                        location.get("column") if isinstance(location, dict) else None,
                        tuple(sorted(metadata.items()))
                        if isinstance(metadata, dict) else None,
                    )
                got = sorted(repr(canon_actual(p)) for p in indexed_findings)
                want = sorted(repr(canon_expect(e)) for e in entries_full)
                if got != want:
                    failures.append(
                        f"T06-A1 {case_id}: finding multiset mismatch: got {got!r} want {want!r}")
                if len(findings) != len(entries_full):
                    failures.append(
                        f"T06-A1 {case_id}: findings {len(findings)} != {len(entries_full)}")
                if summary.get("blockers") != len(entries_full) or \
                        summary.get("warnings") != 0 or summary.get("notices") != 0:
                    failures.append(f"T06-A1 {case_id}: summary counters mismatch: {summary!r}")
            else:
                if len(findings) != 1:
                    failures.append(f"T06-A1 {case_id}: findings {len(findings)} != 1")
                else:
                    finding = findings[0]
                    location = finding.get("location") or {}
                    metadata = finding.get("metadata") or {}
                    want_rule = (spec["expect"].get("finding_entries") or [{}])[0].get("rule_id")
                    want_message = spec["expect"].get("finding_message")
                    want_meta = (spec["expect"].get("finding_metadata") or [{}])[0].get("metadata") or {}
                    if (finding.get("rule_id") != want_rule
                            or finding.get("level") != "blocker"
                            or finding.get("message") != want_message
                            or finding.get("statement_index", 0) != 0
                            or finding.get("statement_kind") != "ddl"
                            or location.get("line") != 1 or location.get("column") != 1
                            or any(metadata.get(k) != v for k, v in want_meta.items())):
                        failures.append(f"T06-A1 {case_id}: finding identity mismatch: {finding!r}")
                if summary.get("blockers") != 1 or summary.get("warnings") != 0 or summary.get("notices") != 0:
                    failures.append(f"T06-A1 {case_id}: summary counters mismatch: {summary!r}")
        else:
            if findings:
                failures.append(f"T06-A1 {case_id}: pass case carries findings {findings!r}")
            if summary.get("blockers") != 0 or summary.get("warnings") != 0 or summary.get("notices") != 0:
                failures.append(f"T06-A1 {case_id}: summary counters mismatch: {summary!r}")
        if parsed.get("global_findings"):
            failures.append(f"T06-A1 {case_id}: global findings must stay empty")
        if case.get("kind") == "cli_metadata":
            # Policy rejection never means the server refused the DDL: the
            # product exit and each driver return code must coexist exactly as
            # the frozen spec declares — including native negatives where the
            # product rejects AND the driver fails with the declared markers.
            execute = actual.get("execute") or []
            manifest_execs = spec.get("execute") or []
            if actual.get("exit") != spec["expect"]["exit"] or len(execute) != len(manifest_execs):
                failures.append(
                    f"T06-A1 {case_id}: product exit {actual.get('exit')!r} with {len(execute)} "
                    f"driver steps != frozen {spec['expect']['exit']}/{len(manifest_execs)}")
            for got, want in zip(execute, manifest_execs):
                if got.get("rc") != want.get("expect_rc", 0):
                    failures.append(
                        f"T06-A1 {case_id}: driver {want['name']} rc {got.get('rc')!r} != "
                        f"{want.get('expect_rc', 0)}")
    return failures


def _t06_obs_record(slice_name, stdout, header, case_id, name):
    """Return the single data record that must follow the step's fixed
    client header, or a failure string. The field is a client-captured
    string by contract — any non-string value is a contract failure, never
    coerced and never an exception. Header equality is exact — an
    arbitrary first line cannot masquerade as the table header; lines after
    the header are all records (interior blanks inflate the count rather
    than being filtered away); any count other than one is a failure, never
    an exception."""
    if not isinstance(stdout, str):
        return None, (f"{slice_name} {case_id}: {name!r} stdout is not a "
                      f"string record (got {type(stdout).__name__})")
    lines = [ln.rstrip("\r") for ln in stdout.splitlines()]
    if not lines:
        return None, (f"{slice_name} {case_id}: {name!r} produced no output")
    if lines[0] != header:
        return None, (f"{slice_name} {case_id}: {name!r} header {lines[0]!r} "
                      f"!= expected {header!r}")
    records = lines[1:]
    if len(records) != 1:
        return None, (f"{slice_name} {case_id}: {name!r} must return exactly one "
                      f"data record after the header, got {len(records)}: "
                      f"{records!r}")
    return records[0], None


def _t06_a10_obs_record(stdout, header, case_id, name):
    return _t06_obs_record("T06-A10", stdout, header, case_id, name)


def t06_a10_artifact_failures(artifact, manifest):
    """T06-A10 (issue #85): the three recorded read-only observations on the
    twenty anchored roles must be real, shaped, and bound to golden.t — not
    merely present. Each observation is the fixed client header plus
    exactly one data record: extra rows, missing rows, a wrong target, or a
    forged header all fail regardless of which line carries the payload.
    The allocator record captures the catalog counter verbatim ('null' or
    'value:<digits>') and is never compared against the declared init
    value; SHOW CREATE must name object 't' and open `CREATE TABLE `t``
    while its DDL body stays opaque — never declaration provenance; the
    raw EXTRA record must name the case's declared columns in ordinal
    order so a missing row or a wrong target cannot launder as an empty
    string."""
    if manifest.get("task_id") != "T06":
        return []
    expected_cols = {}
    for spec in t06_a1_contract()["metadata_cases"]:
        local = spec["id"]
        if not local.startswith("t06-a10-"):
            continue
        expected_cols[f"T06.meta.{local}"] = (
            ("id", "tenant_id") if local.endswith("-composite") else ("id",))
    failures = []
    allocator_re = re.compile(r"^allocator\|golden\|t\|(null|value:[0-9]+)$")
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        cols = expected_cols.get(case_id)
        if cols is None:
            continue
        execs = (case.get("actual") or {}).get("execute") or []
        by_name = {step.get("name"): step for step in execs}
        raw = by_name.get(T06_A10_EXTRA_RAW_NAME)
        if raw is None or raw.get("rc") != 0:
            failures.append(
                f"T06-A10 {case_id}: {T06_A10_EXTRA_RAW_NAME!r} missing or rc!=0")
        else:
            record, err = _t06_a10_obs_record(
                raw.get("stdout"), T06_A10_EXTRA_RAW_HEADER,
                case_id, T06_A10_EXTRA_RAW_NAME)
            if err:
                failures.append(err)
            else:
                members = record.split("|")
                names = [m.split(":", 1)[0] for m in members]
                # The verbatim HEX must stay consistent with the byte-exact
                # oracle: roles declaring AUTO_INCREMENT record hex-encoded
                # 'auto_increment'; every other column records an empty hex —
                # a NULL (<null>) or a foreign marker can never launder as
                # the declared value.
                want_auto = case_id.endswith(("-pk-auto", "-init-match",
                                              "-init-mismatch"))
                want_hex = "auto_increment".encode().hex() if want_auto else ""
                if names != list(cols):
                    failures.append(
                        f"T06-A10 {case_id}: raw EXTRA members {names!r} != "
                        f"declared {list(cols)!r}")
                elif any(len(m.split(":")) != 4 for m in members):
                    failures.append(
                        f"T06-A10 {case_id}: raw EXTRA member shape broken: "
                        f"{members!r}")
                elif any(m.split(":")[1].lower() != want_hex for m in members):
                    failures.append(
                        f"T06-A10 {case_id}: raw EXTRA hex contradicts the "
                        f"frozen byte-exact role: {members!r}")
        alloc = by_name.get(T06_A10_ALLOCATOR_OBS_NAME)
        if alloc is None or alloc.get("rc") != 0:
            failures.append(
                f"T06-A10 {case_id}: {T06_A10_ALLOCATOR_OBS_NAME!r} missing or rc!=0")
        else:
            record, err = _t06_a10_obs_record(
                alloc.get("stdout"), T06_A10_ALLOCATOR_OBS_HEADER,
                case_id, T06_A10_ALLOCATOR_OBS_NAME)
            if err:
                failures.append(err)
            elif not allocator_re.match(record):
                failures.append(
                    f"T06-A10 {case_id}: allocator observation {record!r} "
                    "is not 'allocator|golden|t|(null|value:<digits>)'")
        show = by_name.get(T06_A10_SHOW_CREATE_OBS_NAME)
        if show is None or show.get("rc") != 0:
            failures.append(
                f"T06-A10 {case_id}: {T06_A10_SHOW_CREATE_OBS_NAME!r} missing "
                "or rc!=0")
        else:
            record, err = _t06_a10_obs_record(
                show.get("stdout"), T06_A10_SHOW_CREATE_HEADER,
                case_id, T06_A10_SHOW_CREATE_OBS_NAME)
            if err:
                failures.append(err)
            else:
                obj, _, ddl = record.partition("\t")
                # The object column and the complete fixed `t` token both
                # bind the record to golden.t; the head must continue
                # straight into the column-definition paren — qualified or
                # suffixed names and a bare truncated head cannot stand in
                # for the full object. Everything after `(` stays opaque.
                if obj != "t" or not re.match(
                        r"CREATE TABLE `t`[ \t]+\(", ddl):
                    failures.append(
                        f"T06-A10 {case_id}: show create record "
                        f"{record[:120]!r} is not bound to a CREATE TABLE "
                        "for object `t`")
    return failures


def t06_a11_artifact_failures(artifact, manifest):
    """T06-A11 (issue #85): the recorded read-only column observation on the
    sixteen anchored roles must be real, shaped, and bound to golden.t — not
    merely present. The record is the fixed client header plus exactly one
    data record of nine pipe-separated fields:
    type|golden|t|id|DATA_TYPE|ordinal|IS_NULLABLE|HEX(COLUMN_TYPE)|HEX(EXTRA).
    Object binding, DATA_TYPE, ordinal=1 and NO are checked field-for-field;
    COLUMN_TYPE is hex-decoded and must equal one of the role's finite
    complete-form whitelist after lower() (case normalization only — no
    trimming, no substring, no dropping of unsigned/zerofill/parens); the
    EXTRA hex field must exist and be exactly empty — a missing field, a
    NULL, or a missing row can never launder as the byte-empty EXTRA."""
    if manifest.get("task_id") != "T06":
        return []
    expected = {}
    for spec in t06_a1_contract()["metadata_cases"]:
        local = spec["id"]
        if not local.startswith("t06-a11-"):
            continue
        # local = t06-a11-<anchor>-<role>; the anchor segment is one of the
        # fixed known keys, so the role is the remainder after it.
        anchor_key = local.split("-")[2]
        role = local[len(f"t06-a11-{anchor_key}-"):]
        expected[f"T06.meta.{local}"] = role
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        role = expected.get(case_id)
        if role is None:
            continue
        execs = (case.get("actual") or {}).get("execute") or []
        by_name = {step.get("name"): step for step in execs}
        obs = by_name.get(T06_A11_TYPE_OBS_NAME)
        if obs is None or obs.get("rc") != 0:
            failures.append(
                f"T06-A11 {case_id}: {T06_A11_TYPE_OBS_NAME!r} missing or rc!=0")
            continue
        record, err = _t06_obs_record(
            "T06-A11", obs.get("stdout"), T06_A11_TYPE_OBS_HEADER,
            case_id, T06_A11_TYPE_OBS_NAME)
        if err:
            failures.append(err)
            continue
        # Nine fields are mandatory — a split that loses the trailing empty
        # EXTRA hex must still count as missing, so the count is checked on
        # the raw record, never on a filtered field list.
        fields = record.split("|")
        if len(fields) != 9:
            failures.append(
                f"T06-A11 {case_id}: observation record {record[:160]!r} "
                f"must have 9 fields, got {len(fields)}")
            continue
        (marker, schema, table, column, data_type,
         ordinal, nullable, column_type_hex, extra_hex) = fields
        want_data = "int" if role == "bigint-reject" else "bigint"
        if (marker, schema, table, column, data_type, ordinal, nullable) != (
                "type", "golden", "t", "id", want_data, "1", "NO"):
            failures.append(
                f"T06-A11 {case_id}: observation identity "
                f"{record[:160]!r} is not bound to "
                f"type|golden|t|id|{want_data}|1|NO")
            continue
        # HEX(COLUMN_TYPE) must be complete, consecutive two-digit pairs —
        # bytes.fromhex silently skips ASCII whitespace, so a corrupted field
        # carrying spaces/tabs would still decode into the whitelist. Reject
        # the raw field shape first; the inner whitespace of a legal type like
        # "bigint(20) unsigned" is encoded as byte 0x20, never literal space.
        if not re.fullmatch(r"(?:[0-9A-Fa-f]{2})+", column_type_hex):
            failures.append(
                f"T06-A11 {case_id}: COLUMN_TYPE hex {column_type_hex!r} is "
                "not a complete legal encoding")
            continue
        try:
            column_type_text = bytes.fromhex(column_type_hex).decode("ascii")
        except ValueError:
            failures.append(
                f"T06-A11 {case_id}: COLUMN_TYPE hex {column_type_hex!r} is "
                "not a complete legal encoding")
            continue
        whitelist = T06_A11_COLUMN_TYPE_WHITELISTS[role]
        if column_type_text.lower() not in whitelist:
            failures.append(
                f"T06-A11 {case_id}: COLUMN_TYPE {column_type_text!r} is "
                f"outside the {role} whitelist {whitelist!r}")
            continue
        if extra_hex != "":
            failures.append(
                f"T06-A11 {case_id}: EXTRA hex {extra_hex!r} is not the "
                "byte-empty value the role declares")
    return failures


def t06_a12_artifact_failures(artifact, manifest):
    """T06-A12 (issue #85): pin the per-role rule_summary contract, re-parsed
    from the recorded raw stdout — never from a stored `parsed` blob. The six
    isolated-profile roles carry loaded=1/applicable=1; the required=false
    control carries loaded=1/applicable=0 (loaded but inapplicable); the
    all-off control carries no rule_summary at all. None of these three
    states may stand in for another."""
    if manifest.get("task_id") != "T06":
        return []
    frozen = {}
    for spec in t06_a1_contract()["cli_cases"]:
        local = spec["id"]
        if not local.startswith("t06-a12-"):
            continue
        role = local.split("-", 3)[3]
        frozen[f"T06.cli.{local}"] = role
    for spec in t06_a1_contract()["metadata_cases"]:
        local = spec["id"]
        if not local.startswith("t06-a12-"):
            continue
        role = local.split("-", 3)[3]
        frozen[f"T06.meta.{local}"] = role
    want = {
        "ordinary-nullable": (1, 1),
        "ordinary-not-null": (1, 1),
        "time-exempt": (1, 1),
        "time-required": (1, 1),
        "text-exempt": (1, 1),
        "mixed-attribution": (1, 1),
        "required-false": (1, 0),
        "disabled": None,
    }
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        role = frozen.get(case_id)
        if role is None:
            continue
        try:
            parsed = json.loads((case.get("actual") or {}).get("stdout") or "")
        except (json.JSONDecodeError, TypeError):
            continue  # the generic validator already reports unparseable stdout
        expected_summary = want[role]
        # "Absent" means the key is not present at all — a present key with a
        # null/empty/false value is a fabricated summary, not an absent one.
        summary_present = isinstance(parsed, dict) and "rule_summary" in parsed
        summary = parsed.get("rule_summary") if summary_present else None
        if expected_summary is None:
            if summary_present:
                failures.append(
                    f"T06-A12 {case_id}: rule_summary key must be absent "
                    f"under the all-off control, found {summary!r}")
            continue
        if not summary_present:
            failures.append(
                f"T06-A12 {case_id}: rule_summary must be present as a JSON "
                f"object for role {role!r}")
            continue
        if not isinstance(summary, dict):
            failures.append(
                f"T06-A12 {case_id}: rule_summary must be a JSON object for "
                f"role {role!r}, found {summary!r}")
            continue
        want_loaded, want_applicable = expected_summary
        for key, want_value in (("loaded", want_loaded),
                                ("applicable", want_applicable)):
            if key not in summary:
                failures.append(
                    f"T06-A12 {case_id}: rule_summary.{key} missing for "
                    f"role {role!r}")
                continue
            got = summary[key]
            if type(got) is not int:
                failures.append(
                    f"T06-A12 {case_id}: rule_summary.{key}={got!r} must be a "
                    "JSON integer (not bool/float/string/null)")
            elif got != want_value:
                failures.append(
                    f"T06-A12 {case_id}: rule_summary.{key}={got} != frozen "
                    f"{want_value} for role {role!r}")
    return failures


def t06_a13_role_shape(local_id):
    """Decode an A13 local case id into (family, role). Returns
    (None, "mixed-off") for the all-off control; (family, role) where role is
    mixed-hit/safe/forbid-false otherwise."""
    tail = local_id[len("t06-a13-"):]
    for token in ("mysql57", "mysql80", "mysql84", "tidb85", "mysql", "tidb"):
        if tail.startswith(token + "-"):
            tail = tail[len(token) + 1:]
            break
    if tail == "mixed-off":
        return None, "mixed-off"
    for suffix, role in (("-forbid-false", "forbid-false"),
                         ("-mixed-hit", "mixed-hit"), ("-safe", "safe")):
        if tail.endswith(suffix):
            return tail[:-len(suffix)], role
    return None, None


def t06_a13_artifact_failures(artifact, manifest):
    """T06-A13 (issue #85): pin the per-role rule_summary contract and the
    family binding, re-parsed from recorded raw stdout — never a stored
    `parsed` blob. mixed-hit/safe roles carry loaded=1/applicable=1,
    forbid-false carries loaded=1/applicable=0, and mixed-off carries no
    rule_summary key at all — the A12-R1 strict shape applies unchanged. The
    recorded policy profile must be the family's own isolated profile (or
    all-rules-disabled for off), and every finding on a hit role must belong
    to the family's rule — the same SQL under five profiles can never borrow
    a sibling role's record."""
    if manifest.get("task_id") != "T06":
        return []
    frozen = {}
    contract = t06_a1_contract()
    for field, prefix in (("cli_cases", "T06.cli."), ("metadata_cases", "T06.meta.")):
        for spec in contract[field]:
            local = spec["id"]
            if local.startswith("t06-a13-"):
                frozen[prefix + local] = t06_a13_role_shape(local)
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        role = frozen.get(case_id)
        if role is None:
            continue
        family, role_kind = role
        try:
            parsed = json.loads((case.get("actual") or {}).get("stdout") or "")
        except (json.JSONDecodeError, TypeError):
            continue  # the generic validator already reports unparseable stdout
        if role_kind == "mixed-off":
            if isinstance(parsed, dict) and "rule_summary" in parsed:
                failures.append(
                    f"T06-A13 {case_id}: rule_summary key must be absent "
                    f"under the all-off control, found {parsed['rule_summary']!r}")
            continue
        if family not in T06_A13_RULES:
            failures.append(f"T06-A13 {case_id}: unfrozen family {family!r}")
            continue
        want_loaded, want_applicable = (1, 1) if role_kind in ("mixed-hit", "safe") else (1, 0)
        if not isinstance(parsed, dict) or "rule_summary" not in parsed:
            failures.append(
                f"T06-A13 {case_id}: rule_summary must be present as a JSON "
                f"object for role {role_kind!r}")
            continue
        summary = parsed["rule_summary"]
        if not isinstance(summary, dict):
            failures.append(
                f"T06-A13 {case_id}: rule_summary must be a JSON object for "
                f"role {role_kind!r}, found {summary!r}")
            continue
        for key, want_value in (("loaded", want_loaded), ("applicable", want_applicable)):
            if key not in summary:
                failures.append(
                    f"T06-A13 {case_id}: rule_summary.{key} missing for "
                    f"role {role_kind!r}")
                continue
            got = summary[key]
            if type(got) is not int:
                failures.append(
                    f"T06-A13 {case_id}: rule_summary.{key}={got!r} must be a "
                    "JSON integer (not bool/float/string/null)")
            elif got != want_value:
                failures.append(
                    f"T06-A13 {case_id}: rule_summary.{key}={got} != frozen "
                    f"{want_value} for role {role_kind!r}")
        # Same SQL under five sibling profiles: the recorded profile must be
        # the family's own, and every finding must carry the family's rule —
        # a borrowed record can never satisfy this pair together.
        want_profile = t06_a13_profile(family, on=(role_kind != "forbid-false"))
        if case.get("policy_profile") != want_profile:
            failures.append(
                f"T06-A13 {case_id}: policy_profile {case.get('policy_profile')!r} "
                f"!= frozen {want_profile!r}")
        if role_kind == "mixed-hit":
            want_rule = T06_A13_RULES[family][0]
            statements = parsed.get("statements") or []
            for st in statements:
                if not isinstance(st, dict):
                    continue
                for finding in st.get("findings") or []:
                    if isinstance(finding, dict) and finding.get("rule_id") != want_rule:
                        failures.append(
                            f"T06-A13 {case_id}: finding rule_id "
                            f"{finding.get('rule_id')!r} borrowed — want {want_rule}")
    return failures


def t06_a14_role_shape(local_id):
    """Decode an A14 local case id into (family, role). Returns
    (None, "denied-off") for the all-off control; (family, role) where role
    is one of allowed-strict/denied-strict/omitted-strict/omitted-optional/
    denied-optional otherwise."""
    tail = local_id[len("t06-a14-"):]
    for token in ("mysql57", "mysql80", "mysql84", "tidb85", "mysql", "tidb"):
        if tail.startswith(token + "-"):
            tail = tail[len(token) + 1:]
            break
    for suffix in ("-allowed-strict", "-denied-strict", "-omitted-strict",
                   "-omitted-optional", "-denied-optional", "-denied-off"):
        if tail.endswith(suffix):
            return tail[:-len(suffix)], suffix[1:]
    return None, None


def t06_a14_artifact_failures(artifact, manifest):
    """T06-A14 (issue #85): pin the per-role rule_summary contract, the
    family/profile binding, and the per-product catalog oracle, re-parsed
    from recorded raw stdout — never a stored `parsed` blob. All five
    enabled roles carry loaded=1/applicable=1 as strict JSON integers —
    omitted-optional included, never the forbid=false 1/0 state — and
    denied-off carries no rule_summary key at all (A12-R1 strict shape).
    The recorded profile must be the family's own strict or optional
    profile; every reject finding must carry the family's complete frozen
    identity (rule/message/full metadata map including the verbatim actual
    and the narrowed allowed list), and every pass role must carry none.
    Anchored roles additionally re-derive the catalog oracle from frozen
    constants per (anchor, family, role) — a both-sides rewrite cannot
    launder MyISAM into InnoDB, Compact into Dynamic, or a fabricated
    charset association."""
    if manifest.get("task_id") != "T06":
        return []
    frozen = {}
    contract = t06_a1_contract()
    for field, prefix in (("cli_cases", "T06.cli."), ("metadata_cases", "T06.meta.")):
        for spec in contract[field]:
            local = spec["id"]
            if local.startswith("t06-a14-"):
                frozen[prefix + local] = t06_a14_role_shape(local)
    labels = {"engine": "engine identity",
              "row-format": "engine and row format identity",
              "charset": "table charset identity"}
    optional_roles = ("omitted-optional", "denied-optional")
    reject_roles = ("denied-strict", "omitted-strict", "denied-optional")
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        role = frozen.get(case_id)
        if role is None:
            continue
        family, role_kind = role
        try:
            parsed = json.loads((case.get("actual") or {}).get("stdout") or "")
        except (json.JSONDecodeError, TypeError):
            continue  # the generic validator already reports unparseable stdout
        if role_kind == "denied-off":
            if isinstance(parsed, dict) and "rule_summary" in parsed:
                failures.append(
                    f"T06-A14 {case_id}: rule_summary key must be absent "
                    f"under the all-off control, found {parsed['rule_summary']!r}")
            continue
        if family not in T06_A14_RULES:
            failures.append(f"T06-A14 {case_id}: unfrozen family {family!r}")
            continue
        want_profile = t06_a14_profile(
            family, strict=(role_kind not in optional_roles))
        if case.get("policy_profile") != want_profile:
            failures.append(
                f"T06-A14 {case_id}: policy_profile "
                f"{case.get('policy_profile')!r} != frozen {want_profile!r}")
        if not isinstance(parsed, dict) or "rule_summary" not in parsed:
            failures.append(
                f"T06-A14 {case_id}: rule_summary must be present as a "
                f"JSON object for role {role_kind!r}")
            continue
        summary = parsed["rule_summary"]
        if not isinstance(summary, dict):
            failures.append(
                f"T06-A14 {case_id}: rule_summary must be a JSON object "
                f"for role {role_kind!r}, found {summary!r}")
            continue
        for key in ("loaded", "applicable"):
            if key not in summary:
                failures.append(
                    f"T06-A14 {case_id}: rule_summary.{key} missing for "
                    f"role {role_kind!r}")
                continue
            got = summary[key]
            if type(got) is not int:
                failures.append(
                    f"T06-A14 {case_id}: rule_summary.{key}={got!r} must "
                    "be a JSON integer (not bool/float/string/null)")
            elif got != 1:
                failures.append(
                    f"T06-A14 {case_id}: rule_summary.{key}={got} != "
                    f"frozen 1 for role {role_kind!r}")
        rule_id, option, _label, allowed, denied_value = T06_A14_RULES[family]
        statements = parsed.get("statements") or []
        findings = [f for st in statements if isinstance(st, dict)
                    for f in (st.get("findings") or [])]
        if role_kind in reject_roles:
            want_actual = "" if role_kind == "omitted-strict" else denied_value
            want_finding = t06_a14_finding(family, want_actual)
            for finding in findings:
                if not isinstance(finding, dict):
                    continue
                if (finding.get("rule_id") != want_finding["rule_id"]
                        or finding.get("message") != want_finding["message"]
                        or finding.get("metadata") != want_finding["metadata"]):
                    failures.append(
                        f"T06-A14 {case_id}: finding identity mismatch — "
                        f"want {want_finding!r}, got {finding!r}")
        elif findings:
            failures.append(
                f"T06-A14 {case_id}: pass role {role_kind!r} carries "
                f"{len(findings)} findings")
        if case.get("kind") == "cli_metadata":
            # The catalog oracle is re-derived from frozen constants —
            # never from the manifest spec — so rewriting manifest and
            # artifact together still fails here.
            want_catalog = t06_a14_catalog_expect(
                case.get("anchor"), family, role_kind)
            structure = (case.get("actual") or {}).get("structure") or []
            matched = [r for r in structure
                       if r.get("assert") == labels[family]]
            if len(matched) != 1:
                failures.append(
                    f"T06-A14 {case_id}: catalog oracle {labels[family]!r} "
                    f"must appear exactly once, found {len(matched)}")
            elif matched[0].get("output") != want_catalog:
                failures.append(
                    f"T06-A14 {case_id}: catalog oracle output "
                    f"{matched[0].get('output')!r} != frozen {want_catalog!r}")
            if family == "charset":
                rows = [r for r in structure
                        if r.get("assert") == "charset association single row"]
                if len(rows) != 1 or rows[0].get("output") != "1":
                    failures.append(
                        f"T06-A14 {case_id}: charset association row count "
                        "must be exactly one output '1'")
    return failures


def t06_a15_artifact_failures(artifact, manifest):
    """T06-A15 (issue #85): pin the row-size field-level fact contract from
    frozen constants, re-parsed from recorded raw stdout — never a stored
    `parsed` blob or the mutable manifest spec. Every enabled role binds the
    on/off profile declared by its role name, carries strict-integer
    rule_summary counters (loaded=1; applicable=1 except not-required's 0),
    and carries the per-role finding identity or the field-ordered
    required_facts gap — a determined finding is never laundered into a
    silent pass and a gap-only role never reports complete."""
    if manifest.get("task_id") != "T06":
        return []
    frozen = {}
    contract = t06_a1_contract()
    for field, prefix in (("cli_cases", "T06.cli."), ("metadata_cases", "T06.meta.")):
        for spec in contract[field]:
            local = spec["id"]
            if local.startswith("t06-a15-"):
                frozen[prefix + local] = t06_a15_role_shape(local)
    failures = []
    for case in artifact.get("cases") or []:
        case_id = case.get("case_id")
        role = frozen.get(case_id)
        if role is None:
            continue
        try:
            parsed = json.loads((case.get("actual") or {}).get("stdout") or "")
        except (json.JSONDecodeError, TypeError):
            continue  # the generic validator already reports unparseable stdout
        want_profile = {
            "disabled": None,
            "not-required": T06_A15_NR_PROFILE,
        }.get(role, T06_A15_ON_PROFILE)
        got_profile = case.get("policy_profile")
        if want_profile is None:
            if got_profile not in (None, "all-rules-disabled"):
                failures.append(
                    f"T06-A15 {case_id}: all-off control recorded profile "
                    f"{got_profile!r}")
            if isinstance(parsed, dict) and "rule_summary" in parsed:
                failures.append(
                    f"T06-A15 {case_id}: rule_summary key must be absent "
                    f"under the all-off control, found "
                    f"{parsed['rule_summary']!r}")
            continue
        if got_profile != want_profile:
            failures.append(
                f"T06-A15 {case_id}: policy_profile {got_profile!r} != "
                f"frozen {want_profile!r} for role {role!r}")
        if not isinstance(parsed, dict) or "rule_summary" not in parsed:
            failures.append(
                f"T06-A15 {case_id}: rule_summary must be present as a "
                f"JSON object for role {role!r}")
            continue
        summary = parsed["rule_summary"]
        if not isinstance(summary, dict):
            failures.append(
                f"T06-A15 {case_id}: rule_summary must be a JSON object "
                f"for role {role!r}, found {summary!r}")
            continue
        want_summary = {"loaded": 1,
                        "applicable": 0 if role == "not-required" else 1}
        for key, want_value in want_summary.items():
            if key not in summary:
                failures.append(
                    f"T06-A15 {case_id}: rule_summary.{key} missing for "
                    f"role {role!r}")
                continue
            got = summary[key]
            if type(got) is not int:
                failures.append(
                    f"T06-A15 {case_id}: rule_summary.{key}={got!r} must "
                    "be a JSON integer (not bool/float/string/null)")
            elif got != want_value:
                failures.append(
                    f"T06-A15 {case_id}: rule_summary.{key}={got} != "
                    f"frozen {want_value} for role {role!r}")
        statements = parsed.get("statements") or []
        findings = [f for st in statements if isinstance(st, dict)
                    for f in (st.get("findings") or [])]
        gaps = [g for st in statements if isinstance(st, dict)
                for g in (st.get("evidence_gaps") or [])]
        want_finding = T06_A15_FINDINGS.get(role)
        if want_finding is not None:
            want = t06_a15_finding(role)
            matched = [f for f in findings
                       if isinstance(f, dict)
                       and f.get("rule_id") == want["rule_id"]
                       and f.get("message") == want["message"]
                       and f.get("metadata") == want["metadata"]]
            if len(matched) != 1 or len(findings) != 1:
                failures.append(
                    f"T06-A15 {case_id}: expected exactly the frozen "
                    f"{want!r} finding, got {findings!r}")
        elif findings:
            failures.append(
                f"T06-A15 {case_id}: role {role!r} must carry no "
                f"findings, got {findings!r}")
        want_facts = T06_A15_GAPS.get(role)
        if want_facts is None:
            if gaps:
                failures.append(
                    f"T06-A15 {case_id}: role {role!r} must carry no "
                    f"evidence gaps, got {gaps!r}")
        elif len(gaps) != 1:
            failures.append(
                f"T06-A15 {case_id}: role {role!r} must carry exactly one "
                f"evidence gap, got {gaps!r}")
        else:
            gap = gaps[0]
            if (not isinstance(gap, dict)
                    or gap.get("rule_id") != T06_A15_RULE
                    or gap.get("reason_code") != T06_A15_GAP_REASON
                    or (gap.get("required_facts") or []) != want_facts):
                failures.append(
                    f"T06-A15 {case_id}: evidence gap identity mismatch — "
                    f"want rule={T06_A15_RULE} reason={T06_A15_GAP_REASON} "
                    f"facts={want_facts}, got {gap!r}")
        if want_facts is not None:
            got_cov = (parsed.get("coverage") or {}).get("status")
            if got_cov != "unverified":
                failures.append(
                    f"T06-A15 {case_id}: coverage.status must be "
                    f"'unverified' for role {role!r}, found {got_cov!r}")
    return failures


def image_identity_failures(case_id, anchor_key, db, baseline):
    """Fail-closed checks that a recorded database anchor carries the immutable
    image identity proven before fixture execution (issue #81 R2):
    locked-digest match for baseline anchors, non-empty inspected image
    identity, and a running-container image equal to the inspected image ID."""
    failures = []
    spec = ((baseline or {}).get("required_anchors") or {}).get(anchor_key)
    if spec is None:
        spec = ((baseline or {}).get("auxiliary_anchors") or {}).get(anchor_key)
    if spec is not None:
        locked = spec.get("expected_image_digest")
        if not locked:
            failures.append(f"case {case_id}: baseline anchor {anchor_key} has no locked expected_image_digest")
        elif db.get("image_digest") != locked:
            failures.append(f"case {case_id}: image digest {db.get('image_digest')!r} != locked {locked!r}")
        locked_platform = spec.get("platform")
        if locked_platform and db.get("platform") != locked_platform:
            failures.append(f"case {case_id}: platform {db.get('platform')!r} != locked {locked_platform!r}")
    if not db.get("image_id"):
        failures.append(f"case {case_id}: empty image_id")
    if not db.get("platform"):
        failures.append(f"case {case_id}: empty platform")
    if not db.get("container_image"):
        failures.append(f"case {case_id}: empty container_image")
    elif db["container_image"] != db.get("image_id"):
        failures.append(f"case {case_id}: container image {db['container_image']!r} != image_id {db.get('image_id')!r}")
    return failures


def validate_artifact(artifact, manifest, baseline=None, verify_binary=True):
    """Re-check an emitted artifact. Returns a list of failure strings."""
    failures = []
    required_top = ["task_id", "head_sha", "generated_at", "cli", "cases", "required_case_ids", "executed_count", "cleanup"]
    for field in required_top:
        if field not in artifact:
            failures.append(f"missing artifact field: {field}")
    if failures:
        return failures

    # Issue #81 R3: evidence must never serialize credentials. The runner
    # records a credential_scan section; the validator requires it present and
    # clean AND independently re-scans the artifact payload.
    credential_scan = artifact.get("credential_scan")
    if not isinstance(credential_scan, dict) or not isinstance(credential_scan.get("findings"), list):
        failures.append("missing artifact credential_scan findings")
    elif credential_scan["findings"]:
        failures.append(f"credential leak findings recorded: {credential_scan['findings']}")
    scan_target = {k: v for k, v in artifact.items() if k != "credential_scan"}
    for finding in credential_leak_findings(scan_target, manifest):
        failures.append(f"credential leak in artifact: {finding}")
    failures.extend(manifest_credential_failures(manifest))

    t07_failures = t07_artifact_failures(artifact, manifest)
    if t07_failures:
        return t07_failures
    t08_failures = t08_artifact_failures(artifact, manifest)
    if t08_failures:
        return t08_failures
    t09_failures = t09_artifact_failures(artifact, manifest)
    if t09_failures:
        return t09_failures
    t10_failures = t10_artifact_failures(artifact, manifest)
    if t10_failures:
        return t10_failures
    if baseline:
        failures.extend(baseline_manifest_failures(manifest, baseline))
    failures.extend(t05_a3_manifest_failures(manifest))
    failures.extend(t05_a4_manifest_failures(manifest))
    failures.extend(t05_a5_manifest_failures(manifest))
    failures.extend(t05_a6_manifest_failures(manifest))
    failures.extend(position_migration_manifest_failures(manifest))
    failures.extend(t06_a1_manifest_failures(manifest))
    failures.extend(t06_a1_identity_failures(artifact, manifest))
    failures.extend(t06_a1_artifact_failures(artifact, manifest))
    failures.extend(t06_a10_artifact_failures(artifact, manifest))
    failures.extend(t06_a11_artifact_failures(artifact, manifest))
    failures.extend(t06_a12_artifact_failures(artifact, manifest))
    failures.extend(t06_a13_artifact_failures(artifact, manifest))
    failures.extend(t06_a14_artifact_failures(artifact, manifest))
    failures.extend(t06_a15_artifact_failures(artifact, manifest))
    failures.extend(t24_manifest_failures(manifest))

    if artifact.get("external_blocker"):
        failures.append(f"external blocker recorded: {artifact['external_blocker']}")
    if artifact["task_id"] != manifest["task_id"]:
        failures.append(f"task_id mismatch: {artifact['task_id']!r} != {manifest['task_id']!r}")
    if artifact["required_case_ids"] != manifest["required_case_ids"]:
        failures.append("required_case_ids differ from manifest denominator")
    cases = artifact["cases"]
    if not cases:
        failures.append("zero executed cases")
    if artifact["executed_count"] != len(cases):
        failures.append(f"executed_count {artifact['executed_count']} != case records {len(cases)}")
    executed = {c.get("case_id") for c in cases}
    missing = [c for c in manifest["required_case_ids"] if c not in executed]
    if missing:
        failures.append(f"required cases not executed: {missing}")
    extra = [c for c in executed if c not in manifest["required_case_ids"]]
    if extra:
        failures.append(f"executed cases outside required set: {extra}")
    if baseline:
        failures.extend(baseline_executed_failures(artifact, executed, cases, baseline, manifest=manifest))

    cli = artifact["cli"]
    for field in ("path", "sha256", "build"):
        if field not in cli:
            failures.append(f"missing cli field: {field}")
    if "build" in cli:
        for field in ("go_version", "built_at", "cgo_enabled"):
            if field not in cli["build"]:
                failures.append(f"missing cli.build field: {field}")
        if cli["build"].get("head_sha") != artifact["head_sha"]:
            failures.append("cli.build.head_sha does not match artifact head_sha")
    if verify_binary and "path" in cli and "sha256" in cli:
        binary = pathlib.Path(cli["path"])
        if not binary.is_file():
            failures.append(f"cli binary missing on disk: {cli['path']} (stale or fabricated evidence)")
        else:
            actual_sha = hashlib.sha256(binary.read_bytes()).hexdigest()
            if actual_sha != cli["sha256"]:
                failures.append("cli binary sha256 mismatch (stale or fabricated evidence)")

    # Policy evidence: when the artifact carries a generated `policies` list,
    # every record must be complete — profile name, on-disk file, sha256,
    # catalog size, and an enabled map that agrees with both the manifest's
    # declared profile and the actual YAML on disk. The live `rules list`
    # catalog (from the recorded binary) pins the rule universe so a tampered
    # `catalog_rules` count cannot hide dropped or injected rules. Legacy
    # artifacts record only the artifact-level `policy_profile` dict (no
    # sha256): profile membership is still checked against it, but file
    # integrity is not — that shape predates the multi-profile contract and
    # its file may not survive.
    policies = artifact.get("policies") or []
    policy_by_name = {p.get("profile"): p for p in policies}
    legacy_policy = artifact.get("policy_profile")
    if isinstance(legacy_policy, dict) and legacy_policy.get("profile"):
        policy_by_name.setdefault(legacy_policy["profile"], legacy_policy)
    declared_enables = manifest_declared_policy_enables(manifest)
    # A named profile that collides with the reserved/default profile name
    # would silently redefine it in the declared map — fail closed at the
    # manifest level just like the runner does.
    reserved_profile_names = {manifest.get("policy_profile", "all-rules-disabled"), "all-rules-disabled"}
    for name in (manifest.get("policy") or {}).get("profiles") or {}:
        if name in reserved_profile_names:
            failures.append(f"manifest policy.profiles {name!r} collides with the default/reserved profile name")
    catalog_ids = None
    if policies and verify_binary and (cli.get("path") or "") and pathlib.Path(cli["path"]).is_file():
        crc, cout, cerr = run_cmd([cli["path"], "rules", "list", "--format", "json"], timeout=60)
        if crc != 0:
            failures.append(f"rules list for policy binding failed: {cerr.strip()}")
        else:
            try:
                catalog_ids = sorted({r["rule_id"] for r in json.loads(cout).get("rules", [])})
            except (json.JSONDecodeError, KeyError, TypeError):
                failures.append("rules list for policy binding returned unparseable catalog")
            if catalog_ids is not None and not catalog_ids:
                failures.append("rules list for policy binding returned empty catalog")
    for case in artifact.get("cases") or []:
        profile = case.get("policy_profile")
        if profile and profile not in policy_by_name:
            failures.append(f"case {case.get('case_id')}: policy_profile {profile!r} has no generated policy record")
    for profile, record in policy_by_name.items():
        if policies:
            for field in ("path", "sha256", "catalog_rules", "enabled_rules", "disabled_rules"):
                if field not in record:
                    failures.append(f"policy {profile}: missing generated-policy field {field}")
            if "path" not in record:
                continue
        elif "sha256" not in record:
            continue
        path = pathlib.Path(record.get("path") or "")
        if not path.is_file():
            failures.append(f"policy {profile}: file missing on disk: {path} (stale or fabricated evidence)")
            continue
        if sha256_file(path) != record.get("sha256"):
            failures.append(f"policy {profile}: sha256 mismatch (stale or fabricated evidence)")
        expected_enable = declared_enables.get(profile) or {}
        failures.extend(policy_semantics_failures(profile, record, path, expected_enable, catalog_ids))
    for name, enable_map in declared_enables.items():
        record = policy_by_name.get(name)
        if record is None:
            failures.append(f"manifest declares isolated profile {name!r} but artifact has no generated policy record")
        elif record.get("enabled_rules") != enable_map:
            failures.append(f"isolated policy {name!r} enabled_rules differ from manifest: {record.get('enabled_rules')!r} != {enable_map!r}")

    anchors = manifest["anchors"]
    covered_anchors = set()
    for case in cases:
        for field in ("case_id", "kind", "expected", "actual", "assertions", "status"):
            if field not in case:
                failures.append(f"case {case.get('case_id')}: missing field {field}")
                continue
        if case.get("status") != "pass":
            failures.append(f"case {case.get('case_id')}: status={case.get('status')!r}")
        assertions = case.get("assertions") or []
        if not assertions:
            failures.append(f"case {case.get('case_id')}: zero assertions")
        for assertion in assertions:
            if not assertion.get("ok"):
                failures.append(f"case {case.get('case_id')}: failed assertion {assertion.get('name')!r}: {assertion.get('detail')!r}")

        kind = case.get("kind")
        actual = case.get("actual") or {}
        case_id = case.get("case_id")
        expected = manifest_expected(manifest, case)
        if expected is None:
            failures.append(f"case {case_id}: cannot derive expected result from manifest for kind {kind!r}")
        elif case.get("expected") != expected:
            failures.append(f"case {case_id}: recorded expected differs from manifest-derived expectation")

        if kind == "db_ddl":
            db = actual.get("database") or {}
            anchor_key = case.get("anchor")
            covered_anchors.add(anchor_key)
            anchor = anchors.get(anchor_key)
            if anchor is None:
                failures.append(f"case {case_id}: unknown anchor {anchor_key!r}")
                continue
            want_sql = [s["sql"] for s in manifest["ddl_steps"]]
            if case.get("input_sql") != want_sql:
                failures.append(f"case {case_id}: recorded input_sql differs from manifest ddl_steps")
            if db.get("product") != anchor["product"]:
                failures.append(f"case {case_id}: product {db.get('product')!r} != {anchor['product']!r}")
            if not db.get("reachable"):
                failures.append(f"case {case_id}: database not reachable")
            if anchor["version_contains"] not in (db.get("version") or ""):
                failures.append(f"case {case_id}: version mismatch {db.get('version')!r} expected contains {anchor['version_contains']!r}")
            if not (db.get("image_digest") or "").startswith(anchor["image"].split(":")[0] + "@"):
                failures.append(f"case {case_id}: missing/mismatched image digest {db.get('image_digest')!r}")
            failures.extend(image_identity_failures(case_id, anchor_key, db, baseline))
            steps = actual.get("steps") or []
            if len(steps) != len(manifest["ddl_steps"]):
                failures.append(f"case {case_id}: step count {len(steps)} != manifest steps {len(manifest['ddl_steps'])}")
            for i, mstep in enumerate(manifest["ddl_steps"]):
                if i >= len(steps):
                    break
                step = steps[i]
                if step.get("name") != mstep["name"] or step.get("sql") != mstep["sql"]:
                    failures.append(f"case {case_id}: step {i} identity mismatch (name/sql differ from manifest)")
                if step.get("rc") != mstep["expect_rc"]:
                    failures.append(f"case {case_id}: step {mstep['name']} rc {step.get('rc')} != {mstep['expect_rc']}")
                if "error_class" in mstep:
                    observed = database_error_class(anchor, step.get("stderr"))
                    if step.get("rc") == 0 or observed != mstep["error_class"]:
                        failures.append(f"case {case_id}: step {mstep['name']} error class {observed!r} != expected {mstep['error_class']!r} on refusal")
                verifies = step.get("verify") or []
                if len(verifies) != len(mstep["verify"]):
                    failures.append(f"case {case_id}: step {mstep['name']} verify count {len(verifies)} != manifest {len(mstep['verify'])}")
                for j, mverify in enumerate(mstep["verify"]):
                    if j >= len(verifies):
                        break
                    verify = verifies[j]
                    if verify.get("assert") != mverify["assert"] or verify.get("sql") != mverify["sql"]:
                        failures.append(f"case {case_id}: verify {j} identity mismatch (assert/sql differ from manifest)")
                    if verify.get("rc") != 0:
                        failures.append(f"case {case_id}: verify {mverify['assert']} rc {verify.get('rc')} != 0")
                    if not verify_output_matches(mverify, verify.get("output") or ""):
                        failures.append(f"case {case_id}: verify {mverify['assert']} output mismatch {verify.get('output')!r} != {_expect_repr(mverify)}")
                    _verify_marker_failures(failures, case_id, "verify", mverify, verify)
        elif kind == "db_syntax_negative":
            negative = manifest["syntax_negative"]
            if case.get("input_sql") != negative["sql"]:
                failures.append(f"case {case_id}: recorded input_sql differs from manifest syntax_negative")
            stderr = actual.get("stderr") or ""
            stdout = actual.get("stdout") or ""
            combined = stdout + stderr
            if actual.get("rc") == 0:
                failures.append(f"case {case_id}: negative returned success")
            anchor_key = case.get("anchor")
            anchor = (manifest.get("anchors") or {}).get(anchor_key) or {}
            observed_class = database_error_class(anchor, combined)
            if observed_class != negative["expect"]["error_class"]:
                failures.append(f"case {case_id}: error class {observed_class!r} != expected {negative['expect']['error_class']!r}")
            if "error_class" in actual and actual["error_class"] != observed_class:
                failures.append(f"case {case_id}: recorded error_class {actual['error_class']!r} disagrees with server output {observed_class!r}")
            for marker in negative["expect"].get("forbidden_markers") or []:
                if marker in combined:
                    failures.append(f"case {case_id}: forbidden marker present: {marker!r}")
            post_state = negative.get("post_state_check") or {}
            if post_state:
                for label in ("pre_query", "post_query"):
                    rec = actual.get(label) or {}
                    if rec.get("sql") != post_state["sql"]:
                        failures.append(f"case {case_id}: {label} sql differs from manifest post_state_check")
                    if rec.get("rc") != 0:
                        failures.append(f"case {case_id}: {label} rc {rec.get('rc')} != 0")
                    if str(rec.get("stdout") or "").strip() != str(post_state["expect"]):
                        failures.append(f"case {case_id}: {label} output {rec.get('stdout')!r} != expected {post_state['expect']!r}")
        elif kind == "cli_audit":
            spec = cli_case_spec_for(manifest, case)
            if spec is None:
                failures.append(f"case {case_id}: no manifest cli case matches {case.get('cli_case') or case.get('dialect')!r}")
            else:
                if case.get("dialect") != spec.get("dialect"):
                    failures.append(f"case {case_id}: dialect {case.get('dialect')!r} != manifest spec {spec.get('dialect')!r}")
                if case.get("input_sql") != spec["sql"]:
                    failures.append(f"case {case_id}: recorded input_sql differs from manifest cli case")
            want_profile = expected_policy_profile(manifest, case, spec)
            if case.get("policy_profile") != want_profile:
                failures.append(f"case {case_id}: policy_profile {case.get('policy_profile')!r} differs from manifest-derived {want_profile!r}")
            command = case.get("command") or []
            if spec is not None:
                failures.extend(command_binding_failures(case, command, spec, policy_by_name, cli.get("path") or ""))
                cli_stdout_expect_failures(case, spec, failures)
            elif not command:
                failures.append(f"case {case_id}: no recorded command")
        elif kind == "cli_metadata":
            spec = metadata_case_spec_for(manifest, case)
            if spec is None:
                failures.append(f"case {case_id}: no manifest metadata case matches {case.get('cli_case')!r}")
                continue
            anchor_key = case.get("anchor")
            covered_anchors.add(anchor_key)
            anchor = anchors.get(anchor_key)
            if anchor is None or anchor_key != spec.get("anchor"):
                failures.append(f"case {case_id}: unknown/mismatched anchor {anchor_key!r}")
                continue
            if case.get("dialect") != spec.get("dialect"):
                failures.append(f"case {case_id}: dialect {case.get('dialect')!r} != manifest spec {spec.get('dialect')!r}")
            if case.get("input_sql") != spec["sql"]:
                failures.append(f"case {case_id}: recorded input_sql differs from manifest metadata case")
            want_profile = expected_policy_profile(manifest, case, spec)
            if case.get("policy_profile") != want_profile:
                failures.append(f"case {case_id}: policy_profile {case.get('policy_profile')!r} differs from manifest-derived {want_profile!r}")
            db = actual.get("database") or {}
            if db.get("product") != anchor["product"]:
                failures.append(f"case {case_id}: product {db.get('product')!r} != {anchor['product']!r}")
            if not db.get("reachable"):
                failures.append(f"case {case_id}: database not reachable")
            if anchor["version_contains"] not in (db.get("version") or ""):
                failures.append(f"case {case_id}: version mismatch {db.get('version')!r} expected contains {anchor['version_contains']!r}")
            if not (db.get("image_digest") or "").startswith(anchor["image"].split(":")[0] + "@"):
                failures.append(f"case {case_id}: missing/mismatched image digest {db.get('image_digest')!r}")
            failures.extend(image_identity_failures(case_id, anchor_key, db, baseline))
            command = case.get("command") or []
            conn = spec.get("connect") or {}
            failures.extend(command_binding_failures(case, command, spec, policy_by_name, cli.get("path") or "", connect=conn))
            secret = connect_password(conn)
            if secret:
                # The password must travel via --password-env/--password-file
                # only. A token equal to the secret is legal solely as the
                # value of a declared non-secret slot (fixtures may set
                # user==password); a bare positional token or the value of a
                # password-source flag equal to the secret is a leak.
                value_flags = {"--host", "-H", "--port", "-P", "--user", "-u",
                               "--schema", "-D", "--dialect", "--sql",
                               "--config", "--format", "--fail-on"}
                password_flags = {"--password-env", "--password-file"}
                for pos, token in enumerate(command):
                    if token != secret:
                        continue
                    prev = command[pos - 1] if pos else ""
                    if prev in password_flags or prev not in value_flags:
                        failures.append(f"case {case_id}: command leaks the fixture password value")
                        break
            recorded_conn = case.get("connect") or {}
            if "password" in recorded_conn:
                failures.append(f"case {case_id}: recorded connect block leaks the password field")
            if recorded_conn.get("port") != conn.get("port") or recorded_conn.get("host") != conn.get("host"):
                failures.append(f"case {case_id}: recorded connect target differs from manifest")
            setups = actual.get("setup") or []
            manifest_setups = spec.get("setup") or []
            if len(setups) != len(manifest_setups):
                failures.append(f"case {case_id}: setup step count {len(setups)} != manifest {len(manifest_setups)}")
            for i, mstep in enumerate(manifest_setups):
                if i >= len(setups):
                    break
                step = setups[i]
                if mstep.get("deployment_evidence"):
                    recorded_path = step.get("deployment_evidence")
                    facts = step.get("facts") or {}
                    if (recorded_path != mstep["deployment_evidence"].get("path")
                            or not facts.get("target") or not facts.get("version")
                            or not isinstance(facts.get("host_vcpus"), int)
                            or "priority_capable" not in facts):
                        failures.append(f"case {case_id}: deployment-evidence step {mstep['name']} path/facts mismatch")
                    continue
                if step.get("sql") != mstep["sql"] or step.get("rc") != mstep.get("expect_rc", 0):
                    failures.append(f"case {case_id}: setup step {mstep['name']} identity/rc mismatch")
                verifies = step.get("verify") or []
                if len(verifies) != len(mstep.get("verify") or []):
                    failures.append(f"case {case_id}: setup {mstep['name']} verify count mismatch")
                for j, mverify in enumerate(mstep.get("verify") or []):
                    if j >= len(verifies):
                        break
                    verify = verifies[j]
                    if verify.get("assert") != mverify["assert"] or verify.get("sql") != mverify["sql"]:
                        failures.append(f"case {case_id}: setup verify {j} identity mismatch")
                    if verify.get("rc") != 0 or not verify_output_matches(mverify, verify.get("output") or ""):
                        failures.append(f"case {case_id}: setup verify {mverify['assert']} output mismatch {verify.get('output')!r} != {_expect_repr(mverify)}")
                    _verify_marker_failures(failures, case_id, "setup verify", mverify, verify)
            cli_stdout_expect_failures(case, spec, failures, anchor=anchor)
            # Declared instance facts must have been read live and recorded —
            # a missing or diverging record means the evidence was fabricated
            # or the read path silently broke (issue #83 T04-B).
            declared_facts = (spec.get("expect") or {}).get("instance_facts")
            if declared_facts is not None:
                recorded_facts = actual.get("instance_facts")
                if recorded_facts is None:
                    failures.append(f"case {case_id}: manifest declares instance_facts but none were recorded")
                else:
                    for fact_name, want in declared_facts.items():
                        if fact_name not in recorded_facts:
                            failures.append(f"case {case_id}: instance_facts missing declared key {fact_name!r}")
                        elif recorded_facts[fact_name] != want:
                            failures.append(f"case {case_id}: instance_facts[{fact_name!r}] {recorded_facts[fact_name]!r} != manifest {want!r}")
            posts = actual.get("post_verify") or []
            manifest_posts = spec.get("post_verify") or []
            if len(posts) != len(manifest_posts):
                failures.append(f"case {case_id}: post_verify count {len(posts)} != manifest {len(manifest_posts)}")
            for i, mcheck in enumerate(manifest_posts):
                if i >= len(posts):
                    break
                check = posts[i]
                if check.get("assert") != mcheck["assert"] or check.get("sql") != mcheck["sql"]:
                    failures.append(f"case {case_id}: post_verify {i} identity mismatch")
                if check.get("rc") != 0 or not verify_output_matches(mcheck, check.get("output") or ""):
                    failures.append(f"case {case_id}: post_verify {mcheck['assert']} output {check.get('output')!r} != {_expect_repr(mcheck)}")
                _verify_marker_failures(failures, case_id, "post_verify", mcheck, check)
            # Driver-applied statements and the structure oracle are recorded
            # evidence, not decoration: every manifest-declared execute step
            # must appear in order with the expected return code, and every
            # structure query must appear in order with its exact expected
            # output. A dropped or rewritten step is a fabricated oracle.
            execs = actual.get("execute") or []
            manifest_execs = spec.get("execute") or []
            if len(execs) != len(manifest_execs):
                failures.append(f"case {case_id}: execute step count {len(execs)} != manifest {len(manifest_execs)}")
            for i, mstep in enumerate(manifest_execs):
                if i >= len(execs):
                    break
                step = execs[i]
                if step.get("name") != mstep["name"] or step.get("sql") != mstep["sql"]:
                    failures.append(f"case {case_id}: execute step {mstep['name']} identity mismatch")
                if step.get("rc") != mstep.get("expect_rc", 0):
                    failures.append(f"case {case_id}: execute step {mstep['name']} rc {step.get('rc')} != expected {mstep.get('expect_rc', 0)}")
                for field in ("stderr", "stdout"):
                    for marker in mstep.get(field + "_contains") or []:
                        if marker not in (step.get(field) or ""):
                            failures.append(f"case {case_id}: execute {mstep['name']} missing {field} marker {marker!r}")
                if "expect_stdout" in mstep and (step.get("stdout") or "").strip() != mstep["expect_stdout"]:
                    failures.append(
                        f"case {case_id}: execute {mstep['name']} stdout "
                        f"{(step.get('stdout') or '').strip()!r} != expected {mstep['expect_stdout']!r}")
                verifies = step.get("verify") or []
                if len(verifies) != len(mstep.get("verify") or []):
                    failures.append(f"case {case_id}: execute {mstep['name']} verify count mismatch")
                for j, mverify in enumerate(mstep.get("verify") or []):
                    if j >= len(verifies):
                        break
                    verify = verifies[j]
                    if verify.get("assert") != mverify["assert"] or verify.get("sql") != mverify["sql"]:
                        failures.append(f"case {case_id}: execute verify {j} identity mismatch")
                    if verify.get("rc") != 0 or not verify_output_matches(mverify, verify.get("output") or ""):
                        failures.append(f"case {case_id}: execute verify {mverify['assert']} output mismatch {verify.get('output')!r} != {_expect_repr(mverify)}")
                    _verify_marker_failures(failures, case_id, "execute verify", mverify, verify)
            structures = actual.get("structure") or []
            manifest_structure = spec.get("structure") or []
            if len(structures) != len(manifest_structure):
                failures.append(f"case {case_id}: structure query count {len(structures)} != manifest {len(manifest_structure)}")
            for i, mcheck in enumerate(manifest_structure):
                if i >= len(structures):
                    break
                check = structures[i]
                if check.get("assert") != mcheck["assert"] or check.get("sql") != mcheck["sql"]:
                    failures.append(f"case {case_id}: structure {i} identity mismatch")
                if check.get("rc") != 0 or not verify_output_matches(mcheck, check.get("output") or ""):
                    failures.append(f"case {case_id}: structure {mcheck['assert']} output {check.get('output')!r} != {_expect_repr(mcheck)}")
                _verify_marker_failures(failures, case_id, "structure", mcheck, check)
            teardowns = actual.get("teardown") or []
            manifest_teardowns = spec.get("teardown") or []
            if len(teardowns) != len(manifest_teardowns):
                failures.append(f"case {case_id}: teardown count {len(teardowns)} != manifest {len(manifest_teardowns)}")
            for i, mstep in enumerate(manifest_teardowns):
                if i >= len(teardowns):
                    break
                step = teardowns[i]
                if step.get("sql") != mstep["sql"] or step.get("rc") != mstep.get("expect_rc", 0):
                    failures.append(f"case {case_id}: teardown {mstep['name']} identity/rc mismatch")
                verifies = step.get("verify") or []
                if len(verifies) != len(mstep.get("verify") or []):
                    failures.append(f"case {case_id}: teardown {mstep['name']} verify count mismatch")
                for j, mverify in enumerate(mstep.get("verify") or []):
                    if j >= len(verifies):
                        break
                    verify = verifies[j]
                    if verify.get("assert") != mverify["assert"] or verify.get("sql") != mverify["sql"]:
                        failures.append(f"case {case_id}: teardown verify {j} identity mismatch")
                    if verify.get("rc") != 0 or not verify_output_matches(mverify, verify.get("output") or ""):
                        failures.append(f"case {case_id}: teardown verify {mverify['assert']} output mismatch {verify.get('output')!r} != {_expect_repr(mverify)}")
                    _verify_marker_failures(failures, case_id, "teardown verify", mverify, verify)
        elif kind == "cli_error":
            spec = error_case_spec_for(manifest, case)
            if spec is None:
                failures.append(f"case {case_id}: no manifest error case matches {case.get('cli_case')!r}")
                continue
            if case.get("dialect") != spec.get("dialect"):
                failures.append(f"case {case_id}: dialect {case.get('dialect')!r} != manifest spec {spec.get('dialect')!r}")
            if case.get("input_sql") != spec["sql"]:
                failures.append(f"case {case_id}: recorded input_sql differs from manifest error case")
            want_profile = expected_policy_profile(manifest, case, spec)
            if case.get("policy_profile") != want_profile:
                failures.append(f"case {case_id}: policy_profile {case.get('policy_profile')!r} differs from manifest-derived {want_profile!r}")
            command = case.get("command") or []
            failures.extend(command_binding_failures(case, command, spec, policy_by_name, cli.get("path") or ""))
            if actual.get("exit") != spec["expect"]["exit"]:
                failures.append(f"case {case_id}: exit {actual.get('exit')} != expected {spec['expect']['exit']}")
            for marker in spec["expect"].get("stderr_contains") or []:
                if marker not in (actual.get("stderr") or ""):
                    failures.append(f"case {case_id}: stderr missing marker {marker!r}")
            # An input/provider error path never emits an audit result — a
            # verdict payload in stdout means an error was laundered into a
            # normal (or gap-shaped) audit record.
            stdout_blob = None
            try:
                stdout_blob = json.loads(actual.get("stdout") or "")
            except (json.JSONDecodeError, TypeError):
                stdout_blob = None
            if isinstance(stdout_blob, dict) and "verdict" in stdout_blob:
                failures.append(f"case {case_id}: error case stdout carries an audit result")
            error_anchor_key = spec.get("anchor")
            error_anchor = anchors.get(error_anchor_key) if error_anchor_key else None
            if error_anchor_key and error_anchor is None:
                failures.append(f"case {case_id}: manifest error case references unknown anchor {error_anchor_key!r}")
            if error_anchor is not None:
                if case.get("anchor") != error_anchor_key:
                    failures.append(f"case {case_id}: recorded anchor {case.get('anchor')!r} != manifest {error_anchor_key!r}")
                # A mismatch/conflict without observed evidence is
                # indistinguishable from a fabricated error — the raw banner
                # and its canonical form must both be present.
                if not (actual.get("observed_banner") or "").strip():
                    failures.append(f"case {case_id}: anchored error case missing observed_banner evidence")
            failures.extend(version_evidence_failures(case, spec, None, anchor=error_anchor))
        else:
            failures.append(f"case {case_id}: unknown kind {kind!r}")

    for anchor_key, anchor in anchors.items():
        if anchor.get("infra_only"):
            continue
        if anchor_key not in covered_anchors:
            failures.append(f"required anchor {anchor_key} skipped (no executed db_ddl case)")

    cleanup = artifact["cleanup"]
    if cleanup.get("compose_down_rc") != 0:
        failures.append(f"cleanup compose down failed rc={cleanup.get('compose_down_rc')}")
    if cleanup.get("residual_containers"):
        failures.append(f"cleanup residual containers: {cleanup['residual_containers']}")
    return failures


def bind_run_secret_env(manifest):
    """Bind each anchor's declared exec_password_env name to RUN_SECRET so
    db_exec argv records the variable name, never the value."""
    for anchor in (manifest.get("anchors") or {}).values():
        env_name = anchor.get("exec_password_env")
        if env_name:
            os.environ[env_name] = RUN_SECRET


def new_task_artifact(manifest, cli, policies, head_sha):
    return {
        "task_id": manifest["task_id"],
        "issue": manifest.get("issue"),
        "head_sha": head_sha,
        "generated_at": utc_now(),
        "cli": cli,
        "policy_profile": policies[manifest.get("policy_profile", "all-rules-disabled")],
        "policies": [policies[name] for name in sorted(policies)],
        "required_case_ids": list(manifest["required_case_ids"]),
        "cases": [],
        "executed_count": 0,
        "cleanup": {},
    }


def manifest_services_containers(manifest):
    services, containers = [], []
    for anchor in manifest["anchors"].values():
        services.append(anchor["service"])
        containers.append(anchor["container"])
        if anchor.get("client_service"):
            services.append(anchor["client_service"])
            containers.append(anchor["client_container"])
    return services, containers


def execute_manifest_cases(manifest, cli_path, policies):
    cases = []
    for anchor_key, anchor_def in manifest["anchors"].items():
        if anchor_def.get("infra_only"):
            continue
        cases.append(execute_ddl_case(manifest, anchor_key))
        cases.append(execute_negative_case(manifest, anchor_key))
    for spec in cli_case_specs(manifest):
        cases.append(execute_cli_case(manifest, cli_path, policies, spec))
    for spec in metadata_case_specs(manifest):
        cases.append(execute_metadata_case(manifest, spec["anchor"], cli_path, policies, spec))
    for spec in error_case_specs(manifest):
        cases.append(execute_error_case(manifest, cli_path, policies, spec))
    return cases


def enrich_case_anchor_facts(artifact, anchor_facts):
    for case in artifact["cases"]:
        db = (case.get("actual") or {}).get("database")
        if db and case.get("anchor") in anchor_facts:
            facts = anchor_facts[case["anchor"]]
            db.update(facts)
            if case.get("kind") == "db_ddl":
                locked = facts.get("expected_image_digest")
                case["assertions"].append({
                    "name": "image digest matches locked baseline",
                    "ok": bool(locked) and locked in (facts.get("resolved_image_digests") or []),
                    "detail": f"locked={locked!r} resolved={facts.get('resolved_image_digests')!r}",
                })
                case["assertions"].append({
                    "name": "running container image identity",
                    "ok": facts.get("container_image") == facts.get("image_id"),
                    "detail": f"container={facts.get('container_image')!r} image_id={facts.get('image_id')!r}",
                })
                locked_platform = facts.get("platform")
                case["assertions"].append({
                    "name": "platform recorded and matches baseline",
                    "ok": bool(facts.get("platform")) and (not locked_platform or facts["platform"] == locked_platform),
                    "detail": f"platform={facts.get('platform')!r} locked={locked_platform!r}",
                })


def persist_artifact(artifact, artifact_root):
    cases_dir = artifact_root / "cases"
    cases_dir.mkdir(exist_ok=True)
    artifact_path = artifact_root / "artifact.json"
    with artifact_path.open("w", encoding="utf-8") as handle:
        json.dump(artifact, handle, indent=2, ensure_ascii=False)
        handle.write("\n")
    for case in artifact["cases"]:
        raw_path = cases_dir / f"{case['case_id']}.json"
        with raw_path.open("w", encoding="utf-8") as handle:
            json.dump(case, handle, indent=2, ensure_ascii=False)
            handle.write("\n")
    return artifact_path


def run_manifest_suite(manifest, cli, artifact_root, head_sha, baseline, *, setup, health):
    """Execute one manifest's full case suite against already-healthy
    services. Compose lifecycle stays with the caller: TASK=<id> owns it
    directly, TASK=all replays it per manifest so each task keeps its own
    setup/health/identity proof, option-file wiring, credential scan and
    validation."""
    artifact_root.mkdir(parents=True, exist_ok=True)
    policies = make_policies(cli["path"], artifact_root, manifest)
    artifact = new_task_artifact(manifest, cli, policies, head_sha)
    artifact["setup"] = setup
    _, containers = manifest_services_containers(manifest)
    artifact["container_health"] = {c: health.get(c, "missing") for c in containers}
    unhealthy = {c: s for c, s in artifact["container_health"].items() if s not in ("healthy", "running")}
    anchor_facts = {}
    if setup.get("rc") != 0:
        artifact["external_blocker"] = f"compose up failed: {setup.get('stderr', '').strip()}"
    elif unhealthy:
        artifact["external_blocker"] = f"required database containers not healthy: {unhealthy}"
    else:
        anchor_facts, identity_failures = prove_anchor_identity(manifest, baseline)
        artifact["anchor_facts"] = anchor_facts
        if identity_failures:
            artifact["external_blocker"] = "anchor image identity proof failed: " + "; ".join(identity_failures)
        else:
            option_facts, option_failures = provision_client_option_files(manifest, artifact_root)
            artifact["client_option_files"] = option_facts
            if option_failures:
                artifact["external_blocker"] = "client option-file provisioning failed: " + "; ".join(option_failures)
            else:
                artifact["cases"] = execute_manifest_cases(manifest, cli["path"], policies)
        enrich_case_anchor_facts(artifact, anchor_facts)
    artifact["executed_count"] = len(artifact["cases"])
    artifact["generated_at"] = utc_now()
    artifact["credential_scan"] = {
        "surfaces": ["argv", "stdout", "stderr", "setup_log", "cleanup_log", "artifact_json"],
        "run_secret_checked": RUN_SECRET is not None,
        "findings": credential_leak_findings(artifact, manifest),
    }
    return artifact


def finalize_task_artifact(artifact, manifest, artifact_root, baseline):
    """Persist the fully-evidenced task artifact (cleanup attached by the
    caller) and run the manifest validator against it."""
    artifact["generated_at"] = utc_now()
    artifact_path = persist_artifact(artifact, artifact_root)
    return artifact_path, validate_artifact(artifact, manifest, baseline=baseline)


def cmd_run(args):
    global RUN_SECRET
    if args.task == "all":
        return cmd_run_all(args)
    RUN_SECRET = secrets.token_hex(16)
    manifest = load_manifest(args.task)
    # Anchors may name an exec_password_env for the MYSQL_PWD channel used by
    # db_exec. The ephemeral per-run secret is the only permitted value, so
    # bind each declared variable to RUN_SECRET for this process; the variable
    # name (never the value) is what lands in recorded argv/artifact.
    bind_run_secret_env(manifest)
    baseline = load_baseline()
    baseline_errors = baseline_manifest_failures(manifest, baseline)
    if baseline_errors:
        fail_run(f"manifest violates locked baseline: {baseline_errors}")
    credential_errors = manifest_credential_failures(manifest)
    if credential_errors:
        fail_run(f"manifest violates credential-safe wiring: {credential_errors}")
    artifact_root = pathlib.Path(args.artifact_dir).resolve() / args.task
    artifact_root.mkdir(parents=True, exist_ok=True)

    head_rc, head_sha, _ = run_cmd(["git", "rev-parse", "HEAD"], cwd=ROOT_DIR)
    if head_rc != 0:
        fail_run("cannot resolve git HEAD")
    head_sha = head_sha.strip()

    rc, _, _ = run_cmd(["docker", "version"], timeout=30)
    if rc != 0:
        fail_run("Docker unavailable (external blocker)")

    cli = build_cli(artifact_root / "bin")
    cli["build"]["head_sha"] = head_sha

    services, containers = manifest_services_containers(manifest)
    artifact = None
    artifact_path = artifact_root / "artifact.json"
    failures = ["runner aborted before case execution"]
    try:
        rc, out, err = compose("up", "-d", *services, timeout=300)
        setup = {"command": ["docker", "compose", "up", "-d", *services],
                 "rc": rc, "stdout": out, "stderr": err}
        health = wait_for_healthy(containers) if rc == 0 else {}
        artifact = run_manifest_suite(
            manifest, cli, artifact_root, head_sha, baseline, setup=setup, health=health)
    finally:
        option_file_cleanup = cleanup_client_option_files(manifest)
        cleanup = compose_cleanup()
        cleanup["client_option_files"] = option_file_cleanup
        if artifact is not None:
            artifact["cleanup"] = cleanup
            artifact_path, failures = finalize_task_artifact(
                artifact, manifest, artifact_root, baseline)

    executed = artifact["executed_count"]
    assertions = sum(len(c.get("assertions") or []) for c in artifact["cases"])
    passed = sum(1 for c in artifact["cases"] if c.get("status") == "pass")
    print(f"[ddl-golden] task={args.task} head={head_sha[:12]} cases={executed} passed={passed} assertions={assertions}")
    print(f"[ddl-golden] artifact={artifact_path}")
    if failures:
        for item in failures:
            print(f"[ddl-golden][FAIL] {item}", file=sys.stderr)
        return 1
    print("[ddl-golden] PASS")
    return 0


ALL_TASK_PATTERN = re.compile(r"^T\d+[A-Z]*$")


def discover_all_manifests():
    """Canonical task manifests under testdata/ddl-golden/: every T<digits>
    (optionally letter-suffixed like T23S) manifest whose task_id matches
    its filename. Platform-variant lanes such as T21-arm64 encode a host
    platform in their id and are not canonical — they are separate lanes,
    never silently folded into the milestone suite (T31/#110)."""
    tasks = []
    for path in sorted(MANIFEST_DIR.glob("T*.json")):
        task = path.stem
        if not ALL_TASK_PATTERN.match(task):
            continue
        with path.open("r", encoding="utf-8") as handle:
            if json.load(handle).get("task_id") == task:
                tasks.append(task)
    return tasks


def validate_all_artifact(aggregate, per_task):
    """TASK=all oracle (issue #110): every canonical manifest executed a
    non-empty suite, every task artifact validated clean, no case was
    skipped or missing, and the aggregate counters are honest sums."""
    failures = []
    if not aggregate["tasks"]:
        failures.append("TASK=all executed zero task manifests")
        return failures
    executed_tasks = {entry["task_id"] for entry in aggregate["tasks"]}
    missing = [t for t in aggregate["task_ids"] if t not in executed_tasks]
    if missing:
        failures.append(f"canonical task(s) discovered but never executed: {missing}")
    total_cases = 0
    for entry in aggregate["tasks"]:
        task = entry["task_id"]
        if entry["executed_count"] <= 0:
            failures.append(f"{task}: zero executed cases")
        total_cases += entry["executed_count"]
        if entry["failures"]:
            failures.extend(f"{task}: {item}" for item in entry["failures"])
        skipped = [c["case_id"] for c in (per_task.get(task, {}).get("cases") or [])
                   if c.get("status") in ("missing", "skipped", "skip")]
        if skipped:
            failures.append(f"{task}: skipped/missing cases must not exist: {skipped}")
    if aggregate["executed_count"] != total_cases:
        failures.append(
            f"aggregate executed_count {aggregate['executed_count']} != sum of task cases {total_cases}")
    return failures


def cmd_run_all(args):
    global RUN_SECRET
    RUN_SECRET = secrets.token_hex(16)
    tasks = discover_all_manifests()
    if not tasks:
        fail_run("TASK=all found no canonical task manifests")
    baseline = load_baseline()
    # The canonical task list is locked in the baseline file — discovery reads
    # the same directory a drift would edit, so a deleted or renamed manifest
    # must be a hard error here, not a silently smaller milestone denominator.
    required = baseline.get("required_all_tasks")
    if not required:
        fail_run("baseline required_all_tasks missing: cannot prove the canonical task denominator")
    discovered = set(tasks)
    locked = set(required)
    if discovered != locked:
        fail_run(
            "canonical task set drifted from locked baseline: "
            f"missing={sorted(locked - discovered)} extra={sorted(discovered - locked)}")
    artifact_base = pathlib.Path(args.artifact_dir).resolve()

    head_rc, head_sha, _ = run_cmd(["git", "rev-parse", "HEAD"], cwd=ROOT_DIR)
    if head_rc != 0:
        fail_run("cannot resolve git HEAD")
    head_sha = head_sha.strip()

    rc, _, _ = run_cmd(["docker", "version"], timeout=30)
    if rc != 0:
        fail_run("Docker unavailable (external blocker)")

    all_root = artifact_base / "all"
    all_root.mkdir(parents=True, exist_ok=True)
    cli = build_cli(all_root / "bin")
    cli["build"]["head_sha"] = head_sha

    aggregate = {
        "task_id": "all",
        "issue": 110,
        "head_sha": head_sha,
        "generated_at": utc_now(),
        "cli": cli,
        "task_ids": tasks,
        "tasks": [],
        "executed_count": 0,
        "cleanup": {},
    }
    per_task = {}
    # Each manifest replays its own full lifecycle — compose up for only its
    # services, health, identity proof, option files, cases, then down — so a
    # TASK=all run is exactly the per-task golden record repeated, and peak
    # resource use stays bounded by a single manifest's anchor set (T31/#110).
    for task in tasks:
        manifest = load_manifest(task)
        bind_run_secret_env(manifest)
        artifact_root = artifact_base / task
        pre_failures = (baseline_manifest_failures(manifest, baseline)
                        + manifest_credential_failures(manifest))
        if pre_failures:
            aggregate["tasks"].append({
                "task_id": task, "executed_count": 0, "passed": 0,
                "assertions": 0, "failures": pre_failures,
                "artifact": None, "external_blocker": "manifest precondition failed",
            })
            continue
        artifact = None
        suite_exc = None
        try:
            try:
                services, containers = manifest_services_containers(manifest)
                rc, out, err = compose("up", "-d", *services, timeout=300)
                setup = {"command": ["docker", "compose", "up", "-d", *services],
                         "rc": rc, "stdout": out, "stderr": err}
                health = wait_for_healthy(containers) if rc == 0 else {}
                artifact = run_manifest_suite(
                    manifest, cli, artifact_root, head_sha, baseline,
                    setup=setup, health=health)
            except Exception as exc:  # noqa: BLE001 — a raised suite/stack must not abort remaining tasks
                suite_exc = exc
        finally:
            option_file_cleanup = cleanup_client_option_files(manifest)
            cleanup = compose_cleanup()
            cleanup["client_option_files"] = option_file_cleanup
            if artifact is not None:
                artifact["cleanup"] = cleanup
                artifact_path, failures = finalize_task_artifact(
                    artifact, manifest, artifact_root, baseline)
                per_task[task] = artifact
                aggregate["tasks"].append({
                    "task_id": task,
                    "executed_count": artifact["executed_count"],
                    "passed": sum(1 for c in artifact["cases"] if c.get("status") == "pass"),
                    "assertions": sum(len(c.get("assertions") or []) for c in artifact["cases"]),
                    "failures": failures,
                    "artifact": str(artifact_path),
                    "external_blocker": artifact.get("external_blocker"),
                })
                aggregate["executed_count"] += artifact["executed_count"]
                print(f"[ddl-golden] {task}: cases={artifact['executed_count']} "
                      f"failed_assertion_cases={sum(1 for c in artifact['cases'] if c.get('status') != 'pass')} "
                      f"failures={len(failures)}")
            else:
                detail = f"runner aborted before case execution: {suite_exc}" if suite_exc \
                    else "runner aborted before case execution"
                aggregate["tasks"].append({
                    "task_id": task, "executed_count": 0, "passed": 0,
                    "assertions": 0,
                    "failures": [detail],
                    "artifact": None, "external_blocker": "suite raised",
                })
                print(f"[ddl-golden] {task}: {detail} — continuing")
    aggregate["cleanup"] = {"strategy": "per-task compose down -v",
                            "loop_completed": True,
                            "note": "per-task compose-down failures surface through that task's entry failures"}
    aggregate["generated_at"] = utc_now()

    aggregate_path = all_root / "artifact.json"
    with aggregate_path.open("w", encoding="utf-8") as handle:
        json.dump(aggregate, handle, indent=2, ensure_ascii=False)
        handle.write("\n")

    failures = validate_all_artifact(aggregate, per_task)
    passed = sum(e["passed"] for e in aggregate["tasks"])
    assertions = sum(e["assertions"] for e in aggregate["tasks"])
    print(f"[ddl-golden] task=all head={head_sha[:12]} tasks={len(aggregate['tasks'])} "
          f"cases={aggregate['executed_count']} passed={passed} assertions={assertions}")
    print(f"[ddl-golden] artifact={aggregate_path}")
    if failures:
        for item in failures:
            print(f"[ddl-golden][FAIL] {item}", file=sys.stderr)
        return 1
    print("[ddl-golden] PASS")
    return 0

def cmd_reaggregate(args):
    """Rebuild the `all/` aggregate from already-persisted per-task artifacts
    (T31/#110): when a manifest's stale expectations are re-pinned and the
    single task re-run green, the milestone record should not need a full
    re-run — but aggregation is still fail-closed. Every canonical task must
    have a persisted artifact, every artifact must come from the same git
    HEAD and the same CLI build sha, and the rebuilt aggregate goes through
    the same `validate_all_artifact` oracle."""
    baseline = load_baseline()
    required = baseline.get("required_all_tasks") or []
    if not required:
        fail_run("baseline required_all_tasks missing: cannot prove the canonical task denominator")
    artifact_base = pathlib.Path(args.artifact_dir).resolve()
    tasks = sorted(required)
    aggregate = {
        "task_id": "all",
        "issue": 110,
        "generated_at": utc_now(),
        "task_ids": tasks,
        "tasks": [],
        "executed_count": 0,
        "reaggregated": True,
        "cleanup": {"strategy": "reaggregated from persisted per-task artifacts", "completed": True},
    }
    per_task = {}
    head_sha = None
    binary_sha = None
    for task in tasks:
        artifact_path = artifact_base / task / "artifact.json"
        if not artifact_path.is_file():
            fail_run(f"canonical task {task} has no persisted artifact at {artifact_path} — run TASK={task} first")
        artifact = json.loads(artifact_path.read_text(encoding="utf-8"))
        manifest = load_manifest(task)
        if head_sha is None:
            head_sha = artifact.get("head_sha")
            binary_sha = ((artifact.get("cli") or {}).get("build") or {}).get("sha256")
        elif artifact.get("head_sha") != head_sha:
            fail_run(f"{task} artifact head_sha {artifact.get('head_sha')} != {head_sha} — refusing to mix evidence across commits")
        elif (((artifact.get("cli") or {}).get("build") or {}).get("sha256")) != binary_sha:
            fail_run(f"{task} artifact was produced by a different CLI build — refusing to mix evidence")
        artifact["cleanup"] = artifact.get("cleanup") or {}
        _, failures = finalize_task_artifact(artifact, manifest, artifact_base / task, baseline)
        per_task[task] = artifact
        aggregate["tasks"].append({
            "task_id": task,
            "executed_count": artifact["executed_count"],
            "passed": sum(1 for c in artifact["cases"] if c.get("status") == "pass"),
            "assertions": sum(len(c.get("assertions") or []) for c in artifact["cases"]),
            "failures": failures,
            "artifact": str(artifact_path),
            "external_blocker": artifact.get("external_blocker"),
        })
        aggregate["executed_count"] += artifact["executed_count"]
    aggregate["head_sha"] = head_sha
    all_root = artifact_base / "all"
    all_root.mkdir(parents=True, exist_ok=True)
    aggregate_path = all_root / "artifact.json"
    with aggregate_path.open("w", encoding="utf-8") as handle:
        json.dump(aggregate, handle, indent=2, ensure_ascii=False)
        handle.write("\n")
    failures = validate_all_artifact(aggregate, per_task)
    passed = sum(e["passed"] for e in aggregate["tasks"])
    assertions = sum(e["assertions"] for e in aggregate["tasks"])
    print(f"[ddl-golden] reaggregate head={str(head_sha)[:12]} tasks={len(aggregate['tasks'])} "
          f"cases={aggregate['executed_count']} passed={passed} assertions={assertions}")
    print(f"[ddl-golden] artifact={aggregate_path}")
    if failures:
        for item in failures:
            print(f"[ddl-golden][FAIL] {item}", file=sys.stderr)
        return 1
    print("[ddl-golden] PASS")
    return 0


def cmd_validate(args):
    artifact_path = pathlib.Path(args.artifact)
    if not artifact_path.is_file():
        fail_run(f"artifact not found: {artifact_path}")
    with artifact_path.open("r", encoding="utf-8") as handle:
        artifact = json.load(handle)
    task = artifact.get("task_id") or args.task
    baseline = load_baseline()
    if task == "all":
        # Re-validate the aggregate against its sibling per-task artifacts so a
        # later `validate` call cannot pass a stale or edited aggregate file:
        # the canonical denominator is re-locked from the baseline, a clean
        # entry with an unresolvable artifact path fails, and each resolvable
        # per-task artifact is re-checked against its own manifest oracle.
        failures = []
        required = baseline.get("required_all_tasks") or []
        if sorted(artifact.get("task_ids") or []) != sorted(required):
            failures.append("aggregate task_ids drifted from locked required_all_tasks")
        per_task = {}
        for entry in artifact.get("tasks") or []:
            tid = entry["task_id"]
            p = pathlib.Path(entry.get("artifact") or "")
            if not p.is_file():
                failures.append(f"{tid}: recorded artifact file missing: {p}")
                continue
            per_task[tid] = json.loads(p.read_text(encoding="utf-8"))
            per_task_failures = validate_artifact(
                per_task[tid], load_manifest(tid), baseline=baseline,
                verify_binary=not args.no_binary_check)
            failures.extend(f"{tid}: {f}" for f in per_task_failures)
        failures.extend(validate_all_artifact(artifact, per_task))
    else:
        manifest = load_manifest(task)
        failures = validate_artifact(artifact, manifest, baseline=baseline, verify_binary=not args.no_binary_check)
    if failures:
        for item in failures:
            print(f"[ddl-golden][FAIL] {item}", file=sys.stderr)
        return 1
    print("[ddl-golden] artifact valid")
    return 0


def main():
    parser = argparse.ArgumentParser(description="DeltaScope DDL golden-path runner")
    sub = parser.add_subparsers(dest="command", required=True)
    run = sub.add_parser("run")
    run.add_argument("--task", required=True)
    run.add_argument("--artifact-dir", required=True)
    val = sub.add_parser("validate")
    val.add_argument("--artifact", required=True)
    val.add_argument("--task", default="")
    val.add_argument("--no-binary-check", action="store_true")
    agg = sub.add_parser("reaggregate")
    agg.add_argument("--artifact-dir", required=True)
    args = parser.parse_args()
    if args.command == "run":
        return cmd_run(args)
    if args.command == "reaggregate":
        return cmd_reaggregate(args)
    return cmd_validate(args)


if __name__ == "__main__":
    sys.exit(main())

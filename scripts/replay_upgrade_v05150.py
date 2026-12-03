#!/usr/bin/env python3
"""Replay the v0.515.0 upgrade controls with published, checksum-pinned CLIs."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import subprocess
import sys
import tarfile
import time

ROOT = Path(__file__).resolve().parents[1]
INPUTS = ROOT / "testdata/upgrade-v0.515.0"
REPO = "Fanduzi/DeltaScope"
LABEL = "deltascope.upgrade-replay"
PASSWORD_ENV = "DELTASCOPE_UPGRADE_REPLAY_PASSWORD"
FINDING_FACTS = {"schema", "table", "parameter", "reason_code", "rows", "limit", "dependents"}


def run(args, *, sql=None, env=None, timeout=45):
    return subprocess.run(args, input=sql, env=env, timeout=timeout, text=True, capture_output=True)


def checked(result, label):
    if result.returncode:
        raise RuntimeError(f"{label} failed with exit {result.returncode}")
    return result.stdout.strip()


def sha256(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def prepare_cli(version, release, assets, output, target):
    name = f"deltascope_{version[1:]}_{target}.tar.gz"
    archive = assets / name
    if not archive.is_file():
        assets.mkdir(parents=True, exist_ok=True)
        checked(run(["gh", "release", "download", version, "--repo", REPO,
                     "--pattern", name, "--dir", str(assets)], timeout=300), f"download {name}")
    expected = release["archives"][target]
    if sha256(archive) != expected:
        raise RuntimeError(f"archive SHA-256 mismatch: {name}")
    cli = output / f"deltascope-{version}"
    with tarfile.open(archive, "r:gz") as tar:
        member, = [m for m in tar.getmembers() if m.isfile() and Path(m.name).name == "deltascope"]
        with tar.extractfile(member) as source:
            cli.write_bytes(source.read())
    cli.chmod(0o700)
    banner = checked(run([str(cli), "--version"]), f"{version} binary version")
    if not banner.startswith(f"deltascope {version} ") or "postgresql" not in banner:
        raise RuntimeError(f"unexpected {version} binary version or build flavor")
    return cli, {"commit": release["commit"], "asset": name, "sha256": expected,
                 "binary_sha256": sha256(cli), "banner": banner}


class Sandbox:
    """A per-run Docker network and three disposable, loopback-only DBs."""

    def __init__(self, engines):
        context = checked(run(["docker", "context", "show"]), "select Docker context")
        self.docker = ["docker", "--context", context]
        host = self.command("context", "inspect", context, "--format", "{{.Endpoints.docker.Host}}")
        if not host.startswith("unix://"):
            raise RuntimeError("replay requires a local Docker socket")
        self.engines = engines
        self.network = f"deltascope-upgrade-{secrets.token_hex(6)}"
        self.label = f"{LABEL}={self.network}"
        self.password = secrets.token_hex(20)
        self.names = {anchor: f"{self.network}-{anchor}" for anchor in engines}
        self.ports = {}

    def command(self, *args, **kwargs):
        return checked(run(self.docker + list(args), **kwargs), f"Docker {' '.join(args[:2])}")

    def start(self):
        self.command("network", "create", "--label", self.label, self.network)
        for anchor, spec in self.engines.items():
            flags = ["run", "-d", "--name", self.names[anchor], "--label", self.label,
                     "--network", self.network, "--publish", f"127.0.0.1::{spec['port']}"]
            env = os.environ.copy()
            args = []
            if anchor == "postgres17":
                flags.extend(["-e", "POSTGRES_HOST_AUTH_METHOD=trust"])
            elif anchor == "mysql84":
                flags.extend(["-e", "MYSQL_ROOT_PASSWORD", "-e", "MYSQL_ROOT_HOST=%"])
                env["MYSQL_ROOT_PASSWORD"] = self.password
            else:
                args = ["--store=unistore", "--path="]
            self.command(*flags, spec["image"], *args, env=env, timeout=300)
            endpoint = self.command("port", self.names[anchor], f"{spec['port']}/tcp")
            match = re.fullmatch(r"127\.0\.0\.1:(\d+)", endpoint)
            if not match:
                raise RuntimeError(f"{anchor} has no unique IPv4 loopback port")
            self.ports[anchor] = match[1]
        versions = {}
        for anchor, spec in self.engines.items():
            deadline = time.monotonic() + 180
            while time.monotonic() < deadline:
                try:
                    result = self.sql(anchor, "SELECT VERSION();", timeout=8)
                except subprocess.TimeoutExpired:
                    time.sleep(2)
                    continue
                if result.returncode == 0:
                    banner = result.stdout.strip()
                    engine_version = banner
                    if anchor == "postgres17":
                        engine_version = banner.removeprefix("PostgreSQL ").split(" ", 1)[0]
                    elif anchor == "tidb85":
                        # The leading number is the MySQL protocol compatibility version.
                        engine_version = banner.partition("-TiDB-v")[2]
                    if engine_version != spec["version"]:
                        raise RuntimeError(f"{anchor} did not report {spec['version']}")
                    versions[anchor] = {"image": spec["image"], "version": banner}
                    break
                time.sleep(2)
            else:
                raise RuntimeError(f"{anchor} did not become ready")
        return versions

    def sql(self, anchor, sql, *, timeout=25):
        if anchor == "postgres17":
            args = ["exec", "-i", self.names[anchor], "psql", "-X", "-qAt", "-F", "\t",
                    "-h", "127.0.0.1", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"]
            return run(self.docker + args, sql=sql, timeout=timeout)
        args = ["exec", "-i"]
        env = os.environ.copy()
        if anchor == "mysql84":
            args.extend(["-e", "MYSQL_PWD"])
            env["MYSQL_PWD"] = self.password
        args.extend([self.names["mysql84"], "mysql", "--protocol=tcp", "--batch", "--raw",
                     "--skip-column-names", "--connect-timeout=3", "-h", self.names[anchor],
                     "-P", str(self.engines[anchor]["port"]), "-u", "root"])
        return run(self.docker + args, sql=sql, env=env, timeout=timeout)

    def close(self):
        owned = self.command("ps", "-aq", "--filter", f"label={self.label}").splitlines()
        volumes = set()
        for container in owned:
            mounts = json.loads(self.command("inspect", "--format", "{{json .Mounts}}", container))
            volumes.update(m["Name"] for m in mounts if m["Type"] == "volume")
        if owned:
            self.command("rm", "-fv", *owned)
        networks = self.command("network", "ls", "-q", "--filter", f"label={self.label}").splitlines()
        if networks:
            self.command("network", "rm", *networks)
        residual = {
            "containers": self.command("ps", "-aq", "--filter", f"label={self.label}").splitlines(),
            "networks": self.command("network", "ls", "-q", "--filter", f"label={self.label}").splitlines(),
            "volumes": sorted(volumes.intersection(self.command("volume", "ls", "-q").splitlines())),
        }
        if any(residual.values()):
            raise RuntimeError(f"replay resources remain for {self.label}")
        return residual


def select_cases(plan):
    for group in plan["scenarios"]:
        source = ROOT / "testdata/ddl-golden" / (group["task"] + ".json")
        manifest = json.loads(source.read_bytes())
        cases = {c["id"]: c for c in manifest["metadata_cases"]}
        for item in group["cases"]:
            yield group["id"], group["task"], item, cases[item["case"]]


def witness(box, anchor, checks):
    records = []
    for check in checks:
        actual = checked(box.sql(anchor, check["sql"]), check["assert"])
        if actual != check["expect"]:
            raise RuntimeError(f"{check['assert']}: expected {check['expect']!r}, got {actual!r}")
        records.append({"check": check["assert"], "observed": actual})
    return records


def sql_steps(box, anchor, steps):
    results = []
    for step in steps:
        action = box.sql(anchor, step["sql"])
        if (action.returncode != step["expect_rc"]
                or any(m not in action.stderr for m in step.get("stderr_contains", []))
                or any(m not in action.stdout for m in step.get("stdout_contains", []))):
            raise RuntimeError(f"{step['name']}: unexpected native result (exit {action.returncode})")
        checks = witness(box, anchor, step.get("verify", []))
        results.append({"sql": step["sql"], "exit": action.returncode,
                        "error_markers": step.get("stderr_contains", []), "readback": checks})
    return results


def catalog(box, anchor, schema):
    if not re.fullmatch(r"[a-z][a-z0-9_]*", schema):
        raise RuntimeError("unexpected fixture schema identifier")
    if anchor == "postgres17":
        queries = {
            "relations": f"SELECT relname, relkind, reltuples::text, relispartition, coalesce(array_to_string(reloptions, ','), '')"
                         f" FROM pg_catalog.pg_class WHERE relnamespace = '{schema}'::regnamespace"
                         " AND relkind IN ('r','p') ORDER BY relname;",
            "foreign_keys": f"SELECT conname, conrelid::regclass, confrelid::regclass, convalidated"
                            f" FROM pg_catalog.pg_constraint WHERE connamespace = '{schema}'::regnamespace"
                            " AND contype = 'f' ORDER BY conrelid::regclass::text, conname;",
        }
    else:
        queries = {
            "indexes": f"SELECT TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX, COLUMN_NAME, NON_UNIQUE"
                       f" FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = '{schema}'"
                       " ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX;",
            "foreign_keys": f"SELECT TABLE_NAME, CONSTRAINT_NAME, COLUMN_NAME, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME"
                            f" FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = '{schema}'"
                            " AND REFERENCED_TABLE_NAME IS NOT NULL ORDER BY TABLE_NAME, CONSTRAINT_NAME, ORDINAL_POSITION;",
        }
    return {key: checked(box.sql(anchor, sql), f"read fixture {key}").splitlines() for key, sql in queries.items()}


def findings(entries):
    return sorted([{"rule_id": f["rule_id"], "level": f["level"],
                    "metadata": {k: v for k, v in (f.get("metadata") or {}).items() if k in FINDING_FACTS}}
                   for f in (entries or [])], key=lambda f: json.dumps(f, sort_keys=True))


def audit(box, cli, case, profile, fail_on, mode):
    args = [str(cli)]
    if profile:
        args.extend(["--config", str(profile)])
    args.extend(["audit", "--dialect", case["dialect"], "--sql", case["sql"],
                 "--format", "json", "--fail-on", fail_on])
    env = os.environ.copy()
    if mode == "connected":
        anchor, connect = case["anchor"], case["connect"]
        args.extend(["--host", "127.0.0.1", "--port", box.ports[anchor], "--user", connect["user"],
                     "--schema", connect["schema"]])
        if anchor == "postgres17":
            args.extend(["--database", connect["database"]])
        elif anchor == "mysql84":
            args.extend(["--password-env", PASSWORD_ENV])
            env[PASSWORD_ENV] = box.password
    else:
        target_version = box.engines[case["anchor"]]["version"]
        args.extend(["--target-version", target_version])
    result = run(args, env=env)
    if result.returncode not in (0, 1, 2):
        raise RuntimeError(f"audit failed with exit {result.returncode}")
    data = json.loads(result.stdout)
    summary = {"exit": result.returncode, "verdict": data["verdict"], "coverage": data["coverage"]["status"],
               "diagnostic_count": len(data.get("diagnostics") or []),
               "unsupported_count": len(data.get("unsupported") or []),
               "global_findings": findings(data.get("global_findings")),
               "statements": [{"coverage": s["coverage"]["status"], "findings": findings(s.get("findings")),
                               "evidence_gaps": s.get("evidence_gaps") or []} for s in data["statements"]]}
    if mode == "offline":
        version = data.get("version") or {}
        reported = {field: version.get(field) for field in ("product", "version", "source")}
        expected = {"product": case["dialect"], "version": target_version, "source": "target"}
        if data["context"]["mode"] != "offline" or reported != expected:
            raise RuntimeError(f"{case['id']}: offline CLI version evidence differs from {expected}")
        summary["target_version"] = reported
    return summary


def replay(box, plan, binaries, profiles):
    rows = []
    for group, task, item, case in select_cases(plan):
        mode = item.get("mode", "connected")
        if mode not in ("connected", "offline"):
            raise RuntimeError(f"unknown audit mode {mode!r}")
        anchor, schema = case["anchor"], case["connect"]["schema"]
        print(f"{group}/{case['id']} ({mode})", flush=True)
        sql_steps(box, anchor, case["setup"])
        initial = catalog(box, anchor, schema)
        before = witness(box, anchor, case["post_verify"])
        results = {}
        for profile, path in profiles.items():
            results[profile] = {}
            for version, cli in binaries.items():
                results[profile][version] = audit(box, cli, case, path, plan["fail_on"], mode)
                witness(box, anchor, case["post_verify"])
                if catalog(box, anchor, schema) != initial:
                    raise RuntimeError(f"audit changed the {anchor} fixture catalog")
        native = sql_steps(box, anchor, case["execute"])
        readback = witness(box, anchor, case["structure"])
        sql_steps(box, anchor, case["teardown"])
        rows.append({"scenario": group, "case": case["id"], "canonical_task": task,
                     "fixture_sha256": digest(case), "engine": anchor, "mode": mode,
                     "control": item["control"], "sql": case["sql"], "initial_catalog": initial,
                     "initial_readback": before, "audits": results, "native": native,
                     "native_readback": readback})
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True, help="new directory for the replay report")
    parser.add_argument("--assets", type=Path, help="directory of release archives, downloaded with gh as needed")
    args = parser.parse_args()
    machine = platform.machine()
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(machine, machine)
    target = f"{platform.system().lower()}_{arch}"
    plan = json.loads((INPUTS / "replay.json").read_bytes())
    if any(target not in spec["archives"] for spec in plan["releases"].values()):
        parser.error(f"no official release pair for {target}")
    output = args.out.resolve()
    output.mkdir(parents=True)
    assets = args.assets.resolve() if args.assets else output / "assets"
    profiles = {name: INPUTS / path if path else None for name, path in plan["profiles"].items()}
    binaries, releases = {}, {}
    for version, spec in plan["releases"].items():
        binaries[version], releases[version] = prepare_cli(version, spec, assets, output, target)
        checked(run([str(binaries[version]), "config", "lint", "--strict", "--file", str(profiles["shared"])]),
                f"{version} shared policy validation")
    box = Sandbox(plan["engines"])
    try:
        versions = box.start()
        rows = replay(box, plan, binaries, profiles)
    finally:
        cleanup = box.close()
    report = {"platform": target, "matrix_sha256": sha256(INPUTS / "replay.json"),
              "releases": releases, "engines": versions, "fail_on": plan["fail_on"],
              "profiles": {name: sha256(path) if path else "release defaults" for name, path in profiles.items()},
              "cases": rows, "cleanup": cleanup}
    payload = json.dumps(report, indent=2, sort_keys=True, ensure_ascii=False) + "\n"
    if box.password in payload:
        raise RuntimeError("report contains the fixture connection secret")
    (output / "report.json").write_text(payload)
    print(f"{len(rows)} cases, {len(rows) * len(releases) * len(profiles)} audits, no residual resources")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.TimeoutExpired) as error:
        print(f"upgrade replay: {error}", file=sys.stderr)
        sys.exit(1)

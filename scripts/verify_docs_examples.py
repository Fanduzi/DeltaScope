#!/usr/bin/env python3
"""Static docs/examples drift checker for DeltaScope public docs.

This checker is intentionally STATIC and CURATED. It never executes Markdown
or YAML snippets and never touches the network, GitHub APIs, npm, Homebrew,
Docker, databases, or secrets. It only looks for known, high-risk drift
patterns in the current public docs and CI examples:

  1. stale rule-inspection commands (``deltascope rules show`` /
     ``deltascope rules search``) and frozen CLI ``"loaded": 371`` examples
     that treated Loaded as the Rule Catalog count,
  2. audit output-format inventory (every current format must appear in the
     files that list formats),
  3. the GitHub Actions example shape (structurally ``permissions.contents:
     read`` at top-level or per-job, ``config lint --strict``, ``github-actions``
     annotations, ``github-summary`` job summary, no PR-comment bot behavior, no
     token handling, no ``workflow_dispatch``, a ``DELTASCOPE_VERSION`` pin
     that matches ``$VERSION`` when supplied, and the ``action.yml``
     ``uses: Fanduzi/deltascope@vX.Y.Z`` example pin — a published stable tag,
     never a floating ``@v0``),
  4. the GitLab example shape (must use ``--format gitlab-codequality``, must
     expose ``artifacts.reports.codequality`` with a ``gl-code-quality-report.json``
     report, and must not use the GitHub-specific formats),
  5. affirmative ``severity field`` wording for DeltaScope's public priority
     (DeltaScope uses ``level``; external schemas and negative clarifications
     are allowed),
  6. the CLI audit metadata/connection flag inventory (every shipped audit
     flag, including PostgreSQL ``--database``, must appear in both CLI
     reference docs),
  7. PostgreSQL metadata-aware audit examples (each must select both a database
     and schema),
  8. the SDK ``Result`` shape (the exported ``Unsupported`` and ``Diagnostics``
     fields and the ``ErrUnsupportedStatement`` sentinel must appear wherever
     the SDK result shape is documented), and
  9. the MCP README source-build version (it must not pin a literal
     ``vX.Y.Z`` default; it should reference ``pkg/deltascope.DefaultVersion``),
 10. active canonical MCP launcher surfaces (they must use the online-refreshed
     ``npx -y --prefer-online @fanduzi/deltascope-mcp@latest`` spec), and
 11. Official MCP Registry ``server.json`` metadata (its ``name`` must match
     case-exact ``io.github.Fanduzi/deltascope`` and its ``description`` must
     be a non-empty string with length ``<= 100`` characters).

Usage (from the repository root):

    python3 scripts/verify_docs_examples.py [root]

When ``VERSION=vX.Y.Z`` is set in the environment, the GitHub Actions example
must pin ``DELTASCOPE_VERSION`` to that exact version and ``action.yml`` must
pin ``uses: Fanduzi/deltascope@`` to the same tag. Exit 0 on success
(``docs-examples: PASS``), exit 1 on failure (``docs-examples: FAIL`` followed
by one ``path:line: message`` line per finding).

Every finding carries a 1-based line number. File-level findings and findings
without a meaningful anchor use line ``1``; the checker never reports line
``0``. For a missing required command fragment, the reported line is the
nearest containing section anchor (``run:``, ``steps:``, ``script:``,
``artifacts:`` ...) so the finding points where the fragment belongs.

Historical areas are explicitly ignored and may contain old commands as
context: ``docs/decisions/**``, ``docs/releases/**``, and ``CHANGELOG.md``.
"""

from __future__ import annotations

import json
import os
import re
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import List, Optional, Tuple

# --------------------------------------------------------------------------- #
# Public scope
# --------------------------------------------------------------------------- #

# Markdown / YAML docs scanned for stale commands, format inventory, and
# severity language. Historical areas (decisions, releases, changelog) are
# deliberately excluded.
INVENTORY_FILES = [
    "README.md",
    "README_ZH.md",
    "docs/reference/cli.md",
    "docs/reference/cli.zh-CN.md",
]

SCAN_FILES = [
    "README.md",
    "README_ZH.md",
    "docs/concept/metadata-aware-mode.md",
    "docs/concept/metadata-aware-mode.zh-CN.md",
    "docs/reference/cli.md",
    "docs/reference/cli.zh-CN.md",
    "docs/reference/config.md",
    "docs/reference/config.zh-CN.md",
]

GITHUB_EXAMPLE = "docs/examples/github-actions.yml"
GITLAB_EXAMPLE = "docs/examples/gitlab-ci.yml"
RUNTIME_CONFIG = "docs/examples/runtime-config.yaml"
ACTION_YML = "action.yml"

CURRENT_FORMATS = [
    "markdown",
    "json",
    "github-actions",
    "github-summary",
    "sarif",
    "gitlab-codequality",
]

IGNORED_PREFIXES = ("docs/decisions/", "docs/releases/")
IGNORED_EXACT = {"CHANGELOG.md"}

# Stale rule-inspection commands and their current replacements.
STALE_COMMANDS = [
    (re.compile(r"\brules\s+show\b"), "use `deltascope rules explain <rule-id>`"),
    (re.compile(r"\brules\s+search\b"), "use `deltascope rules list --search <query>`"),
]

# Frozen Loaded numbers that were presented as if they were Catalog size.
STALE_LOADED_EXAMPLE_RE = re.compile(r'"loaded"\s*:\s*371\b')

# GitHub Actions example: required command fragments that must appear inside a
# `run:` block. Each entry pairs the fragment with the nearest section anchors
# used to produce a useful line number when the fragment is missing.
GITHUB_RUN_FRAGMENTS = [
    (
        "deltascope config lint --file deltascope.yaml --strict",
        ("run:", "steps:"),
    ),
    ("--format github-actions", ("run:", "steps:")),
    ("--format github-summary", ("run:", "steps:")),
    ('--fail-on none >> "$GITHUB_STEP_SUMMARY"', ("run:", "steps:")),
]

# Substrings forbidden anywhere in the GitHub Actions example. A present token
# reports its actual line (forbidden tokens are never "missing").
GITHUB_FORBIDDEN = [
    "pull-requests: write",
    "GITHUB_TOKEN",
    "github-token",
    "workflow_dispatch",
    "gh pr comment",
    "actions/github-script",
    "issues/comments",
    "pulls/comments",
]

# GitLab CI example: required fragments and their nearest anchors.
GITLAB_RUN_FRAGMENTS = [
    ("--format gitlab-codequality", ("script:", "before_script:")),
    (
        "gl-code-quality-report.json",
        ("artifacts:", "reports:", "script:"),
    ),
]

# GitHub-only output formats that must not appear in the GitLab example.
GITLAB_FORBIDDEN = ["github-summary", "github-actions"]

# Severity language. The trigger is the literal "severity field" phrase; the
# negative/external allow-lists are matched against the same line.
SEVERITY_TRIGGER = re.compile(r"severity\s+field", re.IGNORECASE)
SEVERITY_ALLOW = [
    re.compile(r"no\s+severity\s+field", re.IGNORECASE),
    re.compile(r"not\s+add\s+(?:a\s+)?severity\s+field", re.IGNORECASE),
    re.compile(r"GitLab\s+Code\s+Quality", re.IGNORECASE),
    re.compile(r"external\s+severity", re.IGNORECASE),
    re.compile(r"fail-on\s+severity", re.IGNORECASE),
]

VERSION_PIN_RE = re.compile(r"DELTASCOPE_VERSION:\s*[\"']?(v\d+\.\d+\.\d+)", re.IGNORECASE)
ACTION_USES_RE = re.compile(
    r"uses:\s*Fanduzi/deltascope@([^\s`\"']+)",
    re.IGNORECASE,
)
STABLE_TAG_RE = re.compile(r"^v\d+\.\d+\.\d+$")


# --------------------------------------------------------------------------- #
# Surface-contract docs drift (CLI flag inventory, SDK Result shape, MCP
# source-build version). Static token presence only — never executes snippets
# and never calls the network. These files are read directly in run_checks
# (not via collect_files) so the generic stale-command/severity scans keep
# their existing, narrower scope.
# --------------------------------------------------------------------------- #

# CLI audit metadata/connection flag table: every shipped audit flag must
# appear in both CLI reference docs. Matches the flags surfaced by
# `deltascope audit --help`.
CLI_AUDIT_FLAG_FILES = [
    "docs/reference/cli.md",
    "docs/reference/cli.zh-CN.md",
]
CLI_AUDIT_METADATA_FLAGS = [
    "--metadata-connect-timeout",
    "--database",
    "--host",
    "--port",
    "--user",
    "--password-env",
    "--password-file",
    "--ask-password",
    "--schema",
    "--socket",
    "--tls-mode",
    "--tls-ca-file",
]
POSTGRESQL_METADATA_CONNECTION_FLAGS = [
    "--host",
    "--port",
    "--user",
    "--password-env",
    "--password-file",
    "--ask-password",
    "--schema",
    "--socket",
]
BASH_FENCE_RE = re.compile(r"```(?:bash|sh|shell)\s*\n(.*?)```", re.DOTALL)

# SDK Result shape docs: the exported Result struct fields and the
# unsupported-statement sentinel must appear wherever the SDK result shape is
# documented. Token presence only, not Go AST parsing.
SDK_RESULT_FILES = [
    "docs/reference/library.md",
    "docs/reference/library.zh-CN.md",
    "pkg/deltascope/README.md",
]
SDK_RESULT_FIELDS = ["Unsupported", "Diagnostics"]
SDK_SENTINEL_FILES = [
    "docs/reference/library.md",
    "docs/reference/library.zh-CN.md",
]
SDK_SENTINELS = ["ErrUnsupportedStatement"]

# MCP README must not pin the source-build default version to a literal
# vX.Y.Z; it should reference `pkg/deltascope.DefaultVersion` so it does not
# drift every release.
MCP_README = "cmd/deltascope-mcp/README.md"
MCP_STALE_DEFAULT_VERSION_RE = re.compile(
    r"defaults\s+to\s*[`'\"]?\s*v\d+\.\d+\.\d+", re.IGNORECASE
)

MCP_LAUNCHER_COMMAND = "npx -y --prefer-online @fanduzi/deltascope-mcp@latest"
MCP_LAUNCHER_INVOCATION_RE = re.compile(
    r"\bnpx\b[^\n`<]*@fanduzi/deltascope-mcp(?:@[^\s`\"<),;]+)?"
)
MCP_LAUNCHER_SURFACE_FILES = (
    "README.md",
    "README_ZH.md",
    "docs/recipe/use-deltascope-mcp.md",
    "docs/recipe/use-deltascope-mcp.zh-CN.md",
    "packages/deltascope-mcp/README.md",
    "docs/landing/en/sql-migration-risk-checker.html",
    "docs/landing/en/sql-audit-mcp-server.html",
    "docs/landing/zh/sql-audit-mcp-server.html",
)
MCP_LAUNCHER_CONFIG = ".mcp.json"
MCP_LAUNCHER_CONFIG_COMMAND = "npx"
MCP_LAUNCHER_CONFIG_ARGS = [
    "-y",
    "--prefer-online",
    "@fanduzi/deltascope-mcp@latest",
]
MCP_REGISTRY_SERVER_JSON = "server.json"
MCP_REGISTRY_SERVER_NAME = "io.github.Fanduzi/deltascope"
MCP_REGISTRY_DESCRIPTION_MAX_LENGTH = 100

# Union of files the surface-contract checks read. Missing files are skipped
# (consistent with check_format_inventory), so the guard catches missing
# tokens in existing files rather than missing files.
SURFACE_CONTRACT_SCAN_FILES = sorted(
    set(CLI_AUDIT_FLAG_FILES)
    | set(SDK_RESULT_FILES)
    | set(SDK_SENTINEL_FILES)
    | {MCP_README}
)


# --------------------------------------------------------------------------- #
# Data types
# --------------------------------------------------------------------------- #

@dataclass(frozen=True)
class File:
    """A collected in-scope file: repo-relative posix path and full text."""

    rel_path: str
    text: str


@dataclass(frozen=True)
class Failure:
    """A single drift finding with a repo-relative path and 1-based line.

    ``line`` is always >= 1. File-level findings and findings without a
    meaningful anchor use line 1; the checker never reports line 0.
    """

    path: str
    line: int
    message: str


# --------------------------------------------------------------------------- #
# Conservative YAML structure extraction (stdlib only, no PyYAML)
# --------------------------------------------------------------------------- #
#
# These helpers answer narrowly-scoped structural questions about the two
# curated example files (GitHub Actions and GitLab CI). They are NOT a general
# YAML parser. They understand indentation-based block scope and block scalars
# introduced by a trailing `|` or `>` (whether a mapping value or a list item),
# which is enough to verify that `permissions.contents: read` and
# `artifacts.reports.codequality` appear in the right structural position
# rather than only in prose or comments.
#
# Limitations (documented, acceptable for the curated examples): space-only
# indentation (YAML forbids tab indentation); block scalars only via a trailing
# `|`/`>` token; flow style (`{...}`/`[...]`) is not unfolded. The curated
# examples do not exercise any of these.

@dataclass(frozen=True)
class _YamlLine:
    """A non-blank, non-comment line with its 1-based number and indent."""

    number: int   # 1-based original line number
    indent: int   # count of leading spaces
    text: str     # line content with indentation stripped


# A line whose final scalar token is a block-scalar indicator (`|` or `>`,
# optionally followed by a chomping/indent hint). Matches both mapping values
# (`run: |`) and list items (`- |`).
_BLOCK_SCALAR_RE = re.compile(r"(?:^|\s)[|>](?:[-+]?[0-9]*)\s*$")


def _logical_lines(text: str) -> List[_YamlLine]:
    """Return non-blank, non-comment lines with indent and 1-based number.

    Lines inside a block scalar body (more-indented than the ``key: |`` /
    ``- |`` line that opened it) are skipped, because their content is a scalar
    string (shell script) and not YAML structure.
    """
    lines: List[_YamlLine] = []
    skip_below: Optional[int] = None
    for number, raw in enumerate(text.splitlines(), start=1):
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if skip_below is not None:
            if indent > skip_below:
                continue
            skip_below = None
        if _BLOCK_SCALAR_RE.search(stripped):
            skip_below = indent
        lines.append(_YamlLine(number=number, indent=indent, text=stripped))
    return lines


def _parse_mapping(text: str) -> Tuple[Optional[str], str]:
    """Parse a logical line into ``(key, value)`` for a ``key: value`` mapping.

    Returns ``(None, "")`` for list items (``- ...``) and scalars that are not
    mappings. The value is ``""`` for a block mapping (``key:`` with no inline
    value). Flow-style values are returned verbatim.
    """
    body = text[2:] if text.startswith("- ") else text
    match = re.match(r"^([^\s:#][^:]*?):(?:[ \t]+(.*))?$", body)
    if match is None:
        return None, ""
    return match.group(1), (match.group(2) or "").strip()


def _block_children(
    lines: List[_YamlLine], start_index: int, parent_indent: int
) -> List[Tuple[int, _YamlLine]]:
    """Return ``(index, line)`` pairs nested under the block at ``start_index``.

    Scans forward collecting lines indented strictly deeper than
    ``parent_indent`` and stops at the first line at or below that indent.
    """
    children: List[Tuple[int, _YamlLine]] = []
    idx = start_index + 1
    total = len(lines)
    while idx < total and lines[idx].indent > parent_indent:
        children.append((idx, lines[idx]))
        idx += 1
    return children


def _first_anchor(text: str, *anchors: str) -> int:
    """Line number of the first anchor substring present in ``text``, else 1."""
    for anchor in anchors:
        idx = text.find(anchor)
        if idx != -1:
            return line_number(text, idx)
    return 1


def _permissions_contents_read_lines(text: str) -> List[int]:
    """Line numbers of ``contents: read`` entries inside a ``permissions:`` block.

    Covers top-level and per-job ``permissions:`` blocks. Returns an empty list
    when no structural ``permissions.contents: read`` is present (e.g. the
    phrase appears only in a comment).
    """
    found: List[int] = []
    lines = _logical_lines(text)
    for index, line in enumerate(lines):
        if _parse_mapping(line.text)[0] == "permissions":
            for _child_index, child in _block_children(lines, index, line.indent):
                key, value = _parse_mapping(child.text)
                if key == "contents" and value == "read":
                    found.append(child.number)
    return found


def _has_codequality_report(text: str) -> bool:
    """True if an ``artifacts:`` block declares ``reports.codequality: <value>``."""
    lines = _logical_lines(text)
    for index, line in enumerate(lines):
        if _parse_mapping(line.text)[0] == "artifacts":
            for child_index, child in _block_children(lines, index, line.indent):
                if _parse_mapping(child.text)[0] == "reports":
                    for _grand_index, grand in _block_children(
                        lines, child_index, child.indent
                    ):
                        key, value = _parse_mapping(grand.text)
                        if key == "codequality" and value:
                            return True
    return False


# --------------------------------------------------------------------------- #
# Pure helpers
# --------------------------------------------------------------------------- #

def is_ignored_path(path: str) -> bool:
    """True for historical areas that may carry old commands as context."""
    norm = path.replace("\\", "/").lstrip("./")
    if norm in IGNORED_EXACT:
        return True
    return any(norm.startswith(prefix) for prefix in IGNORED_PREFIXES)


def line_number(text: str, index: int) -> int:
    """Return the 1-based line number of ``index`` within ``text``."""
    if index <= 0:
        return 1
    return text.count("\n", 0, index) + 1


def _read(root: Path, rel: str) -> Optional[str]:
    path = root / rel
    if not path.is_file():
        return None
    return path.read_text(encoding="utf-8")


def _audit_commands(block: str) -> List[Tuple[int, str]]:
    """Return offsets and shell commands beginning with ``deltascope audit``."""
    commands: List[Tuple[int, str]] = []
    current: List[str] = []
    command_offset = 0
    offset = 0
    for line in block.splitlines(keepends=True):
        if not current and re.match(r"\s*deltascope audit(?:\s|$)", line):
            command_offset = offset
            current.append(line)
        elif current:
            current.append(line)
        if current and not line.rstrip().endswith("\\"):
            commands.append((command_offset, "".join(current)))
            current = []
        offset += len(line)
    if current:
        commands.append((command_offset, "".join(current)))
    return commands


def collect_files(root: str) -> List[File]:
    """Return every existing in-scope public file under ``root``.

    Historical areas are excluded so stale commands there do not count. Recipe
    docs are globbed so both English and zh-CN variants are covered.
    """
    rootp = Path(root)
    candidates: List[str] = list(SCAN_FILES)
    candidates.append(GITHUB_EXAMPLE)
    candidates.append(GITLAB_EXAMPLE)
    candidates.append(RUNTIME_CONFIG)
    recipe_dir = rootp / "docs" / "recipe"
    if recipe_dir.is_dir():
        for item in sorted(recipe_dir.iterdir()):
            if item.is_file() and item.name.endswith(".md"):
                candidates.append("docs/recipe/" + item.name)

    files: List[File] = []
    for rel in candidates:
        if is_ignored_path(rel):
            continue
        text = _read(rootp, rel)
        if text is None:
            continue
        files.append(File(rel_path=rel.replace("\\", "/"), text=text))
    return files


# --------------------------------------------------------------------------- #
# Checks
# --------------------------------------------------------------------------- #

def check_stale_commands(files: List[File]) -> List[Failure]:
    failures: List[Failure] = []
    for f in files:
        for pattern, hint in STALE_COMMANDS:
            for match in pattern.finditer(f.text):
                failures.append(
                    Failure(
                        path=f.rel_path,
                        line=line_number(f.text, match.start()),
                        message="stale command `%s`; %s" % (
                            match.group(0).strip(), hint),
                    )
                )
    return failures


def check_stale_loaded_examples(files: List[File]) -> List[Failure]:
    """Reject frozen Loaded numbers that were mistaken for Catalog size."""
    failures: List[Failure] = []
    for f in files:
        if f.rel_path not in CLI_AUDIT_FLAG_FILES:
            continue
        for match in STALE_LOADED_EXAMPLE_RE.finditer(f.text):
            failures.append(
                Failure(
                    path=f.rel_path,
                    line=line_number(f.text, match.start()),
                    message='CLI rule_summary example must not freeze `"loaded": 371`; '
                            "Loaded is not the Rule Catalog count",
                )
            )
    return failures


def check_format_inventory(files: List[File]) -> List[Failure]:
    by_path = {f.rel_path: f for f in files}
    failures: List[Failure] = []
    for rel in INVENTORY_FILES:
        f = by_path.get(rel)
        if f is None:
            continue
        for fmt in CURRENT_FORMATS:
            if fmt not in f.text:
                failures.append(
                    Failure(
                        path=rel,
                        line=1,
                        message="audit output-format inventory missing `%s`; "
                                "expected all of %s" % (fmt, ", ".join(CURRENT_FORMATS)),
                    )
                )
    return failures


def check_severity_language(files: List[File]) -> List[Failure]:
    failures: List[Failure] = []
    for f in files:
        for match in SEVERITY_TRIGGER.finditer(f.text):
            start = match.start()
            line_start = f.text.rfind("\n", 0, start) + 1
            line_end = f.text.find("\n", start)
            if line_end == -1:
                line_end = len(f.text)
            line_text = f.text[line_start:line_end]
            if any(allow.search(line_text) for allow in SEVERITY_ALLOW):
                continue
            failures.append(
                Failure(
                    path=f.rel_path,
                    line=line_number(f.text, start),
                    message="avoid affirmative `severity field` language for "
                            "DeltaScope public docs (DeltaScope uses `level`, not "
                            "`severity`); external-schema and negative "
                            "clarifications are allowed",
                )
            )
    return failures


def check_cli_metadata_flags(files: List[File]) -> List[Failure]:
    """Every shipped audit metadata/connection flag must appear in both CLI docs.

    Token presence only (the flag must occur somewhere in the doc). Matches
    the flags surfaced by ``deltascope audit --help``.
    """
    by_path = {f.rel_path: f for f in files}
    failures: List[Failure] = []
    for rel in CLI_AUDIT_FLAG_FILES:
        f = by_path.get(rel)
        if f is None:
            continue
        for flag in CLI_AUDIT_METADATA_FLAGS:
            if flag not in f.text:
                failures.append(
                    Failure(
                        path=rel,
                        line=1,
                        message="audit metadata/connection flag table missing "
                                "`%s`; expected all of %s"
                                % (flag, ", ".join(CLI_AUDIT_METADATA_FLAGS)),
                    )
                )
    return failures


def check_postgresql_metadata_examples(files: List[File]) -> List[Failure]:
    """PostgreSQL metadata-aware audit snippets must select a database."""
    failures: List[Failure] = []
    for f in files:
        for match in BASH_FENCE_RE.finditer(f.text):
            block = match.group(1)
            for offset, command in _audit_commands(block):
                if "--dialect postgresql" not in command:
                    continue
                if not any(
                    flag in command
                    for flag in POSTGRESQL_METADATA_CONNECTION_FLAGS
                ):
                    continue
                missing = [
                    flag for flag in ("--database", "--schema")
                    if flag not in command
                ]
                if not missing:
                    continue
                dialect_index = (
                    match.start(1) + offset + command.find("--dialect postgresql")
                )
                failures.append(Failure(
                    path=f.rel_path,
                    line=line_number(f.text, dialect_index),
                    message="PostgreSQL metadata-aware audit example missing %s; "
                            "use `--database <dbname>` for database selection and "
                            "`--schema` for schema resolution"
                            % " and ".join("`%s`" % flag for flag in missing),
                ))
    return failures


def check_sdk_result_fields(files: List[File]) -> List[Failure]:
    """SDK Result docs must mention the exported Result fields and sentinel.

    ``SDK_RESULT_FILES`` must mention every field in ``SDK_RESULT_FIELDS``;
    ``SDK_SENTINEL_FILES`` must mention every sentinel in ``SDK_SENTINELS``.
    Token presence only, not Go AST parsing.
    """
    by_path = {f.rel_path: f for f in files}
    failures: List[Failure] = []
    for rel in SDK_RESULT_FILES:
        f = by_path.get(rel)
        if f is None:
            continue
        for field in SDK_RESULT_FIELDS:
            if field not in f.text:
                failures.append(
                    Failure(
                        path=rel,
                        line=1,
                        message="SDK Result shape docs missing required token "
                                "`%s`; the exported Result struct documents "
                                "both `Unsupported` and `Diagnostics`" % field,
                    )
                )
    for rel in SDK_SENTINEL_FILES:
        f = by_path.get(rel)
        if f is None:
            continue
        for sentinel in SDK_SENTINELS:
            if sentinel not in f.text:
                failures.append(
                    Failure(
                        path=rel,
                        line=1,
                        message="SDK docs missing exported sentinel `%s`"
                                % sentinel,
                    )
                )
    return failures


def check_mcp_readme_version(text: Optional[str]) -> List[Failure]:
    """MCP README must not pin the source-build default version to a literal.

    A ``defaults to vX.Y.Z`` wording drifts every release; the README should
    reference ``pkg/deltascope.DefaultVersion`` instead. Returns no findings
    when the README is absent.
    """
    failures: List[Failure] = []
    if text is None:
        return failures
    for match in MCP_STALE_DEFAULT_VERSION_RE.finditer(text):
        failures.append(
            Failure(
                path=MCP_README,
                line=line_number(text, match.start()),
                message="MCP README pins the source-build default version to a "
                        "literal `%s`; reference `pkg/deltascope.DefaultVersion` "
                        "instead so this line does not drift every release"
                        % match.group(0),
            )
        )
    return failures


def check_mcp_launcher_surfaces(root: Path) -> List[Failure]:
    """Require the online-refreshed latest launcher on active public surfaces."""
    failures: List[Failure] = []
    for rel in MCP_LAUNCHER_SURFACE_FILES:
        text = _read(root, rel)
        if text is None:
            continue
        invocations = list(MCP_LAUNCHER_INVOCATION_RE.finditer(text))
        for match in invocations:
            invocation = match.group(0).strip().rstrip(".,;")
            if invocation == MCP_LAUNCHER_COMMAND:
                continue
            failures.append(Failure(
                path=rel,
                line=line_number(text, match.start()),
                message="active MCP launcher must use `%s`, found `%s`"
                        % (MCP_LAUNCHER_COMMAND, invocation),
            ))
        if not invocations:
            failures.append(Failure(
                path=rel,
                line=1,
                message="active MCP launcher surface must include `%s`"
                        % MCP_LAUNCHER_COMMAND,
            ))

    config_text = _read(root, MCP_LAUNCHER_CONFIG)
    if config_text is not None:
        try:
            config = json.loads(config_text)
            server = config["mcpServers"]["deltascope"]
            command = server["command"]
            args = server["args"]
        except (KeyError, TypeError, json.JSONDecodeError):
            command = None
            args = None
        if command != MCP_LAUNCHER_CONFIG_COMMAND or args != MCP_LAUNCHER_CONFIG_ARGS:
            failures.append(Failure(
                path=MCP_LAUNCHER_CONFIG,
                line=1,
                message="active MCP config must use command `npx` with args %r "
                        "(`%s`)" % (MCP_LAUNCHER_CONFIG_ARGS, MCP_LAUNCHER_COMMAND),
            ))
    return failures


def check_mcp_registry_server_json(text: Optional[str]) -> List[Failure]:
    """Require Official MCP Registry server.json description length <= 100."""
    failures: List[Failure] = []
    if text is None:
        return failures
    try:
        data = json.loads(text)
    except json.JSONDecodeError as exc:
        return [
            Failure(
                path=MCP_REGISTRY_SERVER_JSON,
                line=max(1, getattr(exc, "lineno", 1)),
                message="server.json is not valid JSON: %s" % exc.msg,
            )
        ]
    if not isinstance(data, dict):
        return [
            Failure(
                path=MCP_REGISTRY_SERVER_JSON,
                line=1,
                message="server.json root must be a JSON object",
            )
        ]
    name = data.get("name")
    name_line = _first_anchor(text, '"name"')
    if name != MCP_REGISTRY_SERVER_NAME:
        failures.append(
            Failure(
                path=MCP_REGISTRY_SERVER_JSON,
                line=name_line,
                message="server.json name %r must match exact Official MCP "
                        "Registry namespace `%s`"
                        % (name, MCP_REGISTRY_SERVER_NAME),
            )
        )
    description = data.get("description")
    desc_line = _first_anchor(text, '"description"')
    if not isinstance(description, str) or not description.strip():
        failures.append(
            Failure(
                path=MCP_REGISTRY_SERVER_JSON,
                line=desc_line,
                message="server.json description must be a non-empty string",
            )
        )
    elif len(description) > MCP_REGISTRY_DESCRIPTION_MAX_LENGTH:
        failures.append(
            Failure(
                path=MCP_REGISTRY_SERVER_JSON,
                line=desc_line,
                message="server.json description length %d exceeds Official MCP "
                        "Registry limit of %d characters"
                        % (len(description), MCP_REGISTRY_DESCRIPTION_MAX_LENGTH),
            )
        )
    return failures


def extract_version_pin(text: str) -> Optional[str]:
    """Return the ``DELTASCOPE_VERSION`` value (e.g. ``v0.330.0``) or None."""
    match = VERSION_PIN_RE.search(text)
    if match is None:
        return None
    return match.group(1)


def check_action_yml_pin(
    text: Optional[str], expected_version: Optional[str]
) -> List[Failure]:
    """Require the composite-action usage example to pin a stable ``vX.Y.Z`` tag.

    ``action.yml`` documents how callers consume the Action via
    ``uses: Fanduzi/deltascope@<tag>``. That tag must be a published stable
    release (``vX.Y.Z``), not a floating ``@v0`` or ``@latest``. When
    ``expected_version`` is supplied (release ``VERSION``), every pin must
    match it. Returns no findings when the file is absent.
    """
    failures: List[Failure] = []
    if text is None:
        return failures
    matches = list(ACTION_USES_RE.finditer(text))
    if not matches:
        failures.append(
            Failure(
                path=ACTION_YML,
                line=1,
                message="action.yml must include a `uses: Fanduzi/deltascope@vX.Y.Z` "
                        "example pin; do not invent a floating `@v0` tag",
            )
        )
        return failures
    for match in matches:
        ref = match.group(1)
        line = line_number(text, match.start())
        if STABLE_TAG_RE.match(ref) is None:
            failures.append(
                Failure(
                    path=ACTION_YML,
                    line=line,
                    message="action.yml uses pin `%s` is not a published stable "
                            "`vX.Y.Z` tag; do not invent a floating `@v0`"
                            % ref,
                )
            )
            continue
        if expected_version is not None and ref != expected_version:
            failures.append(
                Failure(
                    path=ACTION_YML,
                    line=line,
                    message="action.yml uses pin %s does not match VERSION %s"
                            % (ref, expected_version),
                )
            )
    return failures


def check_github_actions_example(
    text: str, expected_version: Optional[str]
) -> List[Failure]:
    failures: List[Failure] = []

    # Structural read-only permission: contents: read must live inside a
    # permissions: block (top-level or per-job), not only in prose/comments.
    if not _permissions_contents_read_lines(text):
        failures.append(
            Failure(
                path=GITHUB_EXAMPLE,
                line=_first_anchor(text, "permissions:", "jobs:", "on:"),
                message="GitHub Actions example must grant "
                        "`permissions.contents: read` "
                        "(top-level or per-job block style)",
            )
        )

    # Required command fragments inside run: blocks.
    for token, anchors in GITHUB_RUN_FRAGMENTS:
        if token not in text:
            failures.append(
                Failure(
                    path=GITHUB_EXAMPLE,
                    line=_first_anchor(text, *anchors),
                    message="GitHub Actions example missing required `%s`" % token,
                )
            )

    # Forbidden anywhere (present token reports its real line).
    for token in GITHUB_FORBIDDEN:
        idx = text.find(token)
        if idx != -1:
            failures.append(
                Failure(
                    path=GITHUB_EXAMPLE,
                    line=line_number(text, idx),
                    message="GitHub Actions example must not include `%s`" % token,
                )
            )

    # Version pin (only enforced when VERSION is supplied).
    if expected_version is not None:
        match = VERSION_PIN_RE.search(text)
        if match is None:
            failures.append(
                Failure(
                    path=GITHUB_EXAMPLE,
                    line=_first_anchor(text, "env:", "steps:", "jobs:"),
                    message="VERSION is set to %s but no DELTASCOPE_VERSION pin "
                            "found" % expected_version,
                )
            )
        else:
            pin = match.group(1)
            if pin != expected_version:
                failures.append(
                    Failure(
                        path=GITHUB_EXAMPLE,
                        line=line_number(text, match.start()),
                        message="DELTASCOPE_VERSION pin %s does not match VERSION %s"
                                % (pin, expected_version),
                    )
                )
    return failures


def check_gitlab_example(text: str) -> List[Failure]:
    failures: List[Failure] = []

    # Required command fragment + report filename.
    for token, anchors in GITLAB_RUN_FRAGMENTS:
        if token not in text:
            failures.append(
                Failure(
                    path=GITLAB_EXAMPLE,
                    line=_first_anchor(text, *anchors),
                    message="GitLab CI example missing required `%s`" % token,
                )
            )

    # Structural Code Quality artifact report.
    if not _has_codequality_report(text):
        failures.append(
            Failure(
                path=GITLAB_EXAMPLE,
                line=_first_anchor(text, "artifacts:", "reports:", "script:", "stages:"),
                message="GitLab CI example must declare "
                        "`artifacts.reports.codequality` so findings render as "
                        "Code Quality annotations",
            )
        )

    # GitHub-only formats forbidden in the GitLab example (present token -> real line).
    for token in GITLAB_FORBIDDEN:
        idx = text.find(token)
        if idx != -1:
            failures.append(
                Failure(
                    path=GITLAB_EXAMPLE,
                    line=line_number(text, idx),
                    message="GitLab CI example must not include GitHub-specific "
                            "`%s`" % token,
                )
            )
    return failures


def run_checks(root: str, expected_version: Optional[str]) -> List[Failure]:
    """Run every curated check and return all failures (no early exit)."""
    files = collect_files(root)
    failures: List[Failure] = []
    failures.extend(check_stale_commands(files))
    failures.extend(check_stale_loaded_examples(files))
    failures.extend(check_format_inventory(files))
    failures.extend(check_severity_language(files))
    failures.extend(check_postgresql_metadata_examples(files))

    github_text = _read(Path(root), GITHUB_EXAMPLE)
    if github_text is not None:
        failures.extend(check_github_actions_example(github_text, expected_version))

    gitlab_text = _read(Path(root), GITLAB_EXAMPLE)
    if gitlab_text is not None:
        failures.extend(check_gitlab_example(gitlab_text))

    # Surface-contract token checks read their own target files directly so
    # the generic stale-command/severity scans keep their narrower scope.
    surface_files: List[File] = []
    for rel in SURFACE_CONTRACT_SCAN_FILES:
        text = _read(Path(root), rel)
        if text is not None:
            surface_files.append(
                File(rel_path=rel.replace("\\", "/"), text=text)
            )
    failures.extend(check_cli_metadata_flags(surface_files))
    failures.extend(check_sdk_result_fields(surface_files))

    failures.extend(check_mcp_readme_version(_read(Path(root), MCP_README)))
    failures.extend(check_mcp_launcher_surfaces(Path(root)))
    failures.extend(
        check_mcp_registry_server_json(_read(Path(root), MCP_REGISTRY_SERVER_JSON))
    )
    failures.extend(check_action_yml_pin(_read(Path(root), ACTION_YML), expected_version))

    return failures


# --------------------------------------------------------------------------- #
# Entry point
# --------------------------------------------------------------------------- #

def _default_root() -> Path:
    """Repository root derived from this script's location (scripts/../)."""
    return Path(__file__).resolve().parent.parent


def main(argv: Optional[List[str]] = None) -> int:
    argv = sys.argv[1:] if argv is None else argv
    root = argv[0] if argv else str(_default_root())
    expected_version = os.environ.get("VERSION") or None

    failures = run_checks(root, expected_version)
    if not failures:
        print("docs-examples: PASS")
        return 0

    print("docs-examples: FAIL")
    for failure in failures:
        print("%s:%d: %s" % (failure.path, failure.line, failure.message))
    return 1


if __name__ == "__main__":
    sys.exit(main())

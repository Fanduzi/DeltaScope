# Decision: Multi-Call Distribution Slimming, Single-Pass GitHub Action, and MCP Cloud TLS & Catalog Filtering (v1.3.0)

- **Date:** 2027-01-01
- **Status:** Accepted
- **Milestone:** v1.3.0
- **Related Decisions:**
  - [2026-08-18-mcp-list-rules-compact-output.md](2026-08-18-mcp-list-rules-compact-output.md)
  - [2026-09-04-named-public-signals.md](2026-09-04-named-public-signals.md)
  - [2026-09-06-transport-connection-resolution.md](2026-09-06-transport-connection-resolution.md)
  - [2026-12-05-dx-t3-action-output-and-pr-comment-contract.md](2026-12-05-dx-t3-action-output-and-pr-comment-contract.md)
  - [2026-12-05-m2-t2-cli-multifile-and-migration-chain.md](2026-12-05-m2-t2-cli-multifile-and-migration-chain.md)
  - [2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md](2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md)

## Context

After `v1.2.1` completed four-dialect auditing and migration-workflow parity, three operational friction points remained across DeltaScope's distribution, CI Action, and MCP surfaces:

1. **85+ MiB Official Distribution archives with 3× binary duplication and unstripped DWARF symbols:**
   Every release archive (`deltascope_<ver>_<os>_<arch>.tar.gz`) bundled three separately linked Go+CGO executables (`deltascope`, `deltascope-server`, `deltascope-mcp`) built without `-s -w`. Each binary independently embedded the Go runtime, `tidb/pkg/parser`, `pg_query_go/v6` (`libpg_query`), `clickhouse-sql-parser`, and all database drivers, inflating the `darwin/arm64` archive to `85.41 MiB` (`89,560,883` bytes) and lengthening every CI install, npm MCP cold start, and multi-platform release build. Splitting into separate per-binary archives would have exploded the release contract from 9 verified assets to 25–33 assets or broken `v1.x` URL/checksum expectations for existing installers.

2. **Duplicate CLI invocations, anonymous GitHub API rate-limit exposure, and missing SARIF/config-lint gates in `action.yml`:**
   The composite GitHub Action previously executed `deltascope audit` three times per run in `ordered`/`git-diff` mode (`json`, `github-actions`, `github-summary`) and `3N` times in `independent` mode across `N` files. Defaulting `inputs.version` to `'latest'` triggered an unauthenticated GitHub Releases API request even when callers pinned `uses: Fanduzi/DeltaScope@vX.Y.Z`. In addition, the Action did not cache the verified binary in `RUNNER_TOOL_CACHE` across steps/jobs, did not emit SARIF 2.1.0 files directly for GitHub Code Scanning, and did not offer a pre-audit `config lint` gate.

3. **MCP cloud TLS gap, 197.7 KiB `list_rules` context load, and full-archive memory buffering in `@fanduzi/deltascope-mcp`:**
   - Although `auditmeta`, `connresolve`, and all four dialect metadata providers already supported strict TLS, `metadata.ConnectionInput` and the MCP adapter lacked `tls_mode` and `tls_ca_file`, blocking MCP metadata-aware audits against TLS-requiring cloud databases (RDS, Aurora, Cloud SQL, TiDB Cloud, ClickHouse Cloud).
   - With 662 shipped rules in the Rule Catalog, an unfiltered MCP `list_rules` call emitted `197.7 KiB` across `structuredContent` and `content[0].text` (`~50.6k` tokens), consuming substantial agent context when an agent only needed rules for one dialect, Finding Level, kind, or preset.
   - `packages/deltascope-mcp/lib/download.js` buffered the entire release tarball into memory via `arrayBuffer()` before hashing and unpacked every member of the archive even though the launcher only executes `deltascope-mcp`.

## Decision

### 1. Distribution Slimming: Multi-Call Binary, Stripped Builds, and Symlink Packaging

Adopt a **Multi-Call single binary** (`deltascope`) compiled with `-s -w -trimpath`, paired with relative symlinks inside release archives:

- **Layer-preserving runner extraction:**
  Move HTTP and MCP flag-parsing/startup runners into `internal/interfaces/http/run.go` (`httpapi.Run`) and `internal/interfaces/mcp/run.go` (`mcpapi.Run`, `mcpapi.RunWithOptions`), while preserving thin `cmd/deltascope-server/main.go` and `cmd/deltascope-mcp/main.go` entrypoints (`go run`, `go install`, and E2E suites continue working unchanged). `internal/interfaces/cli` does **not** import `http` or `mcp`.
- **Deterministic dispatch in `cmd/deltascope/main.go`:**
  1. Inspect `filepath.Base(os.Args[0])` (stripping a case-insensitive `.exe` suffix): `"deltascope-mcp"` invokes `mcpapi.Run(...)`; `"deltascope-server"` invokes `httpapi.Run(...)`.
  2. Otherwise, explicit leading subcommands `deltascope mcp ...` and `deltascope server ...` forward trailing native flags verbatim to `mcpapi.Run` and `httpapi.Run`.
  3. Any other invocation name (including custom symlinks such as `ds -> deltascope`) falls through to `cli.Execute(...)`.
- **Preserved version contracts:**
  `deltascope --version` prints `deltascope <tag> (mysql, tidb, postgresql, clickhouse)`; `deltascope-server --version` and `deltascope-mcp -version` / `--version` print `<tag>` (`^vX\.Y\.Z$`).
- **Single-build stripped packaging preserving the 9-asset contract:**
  Converge `.goreleaser.yml`, `.goreleaser.pg-smoke.yml`, and `.goreleaser.pg-smoke-arm64.yml` to a single `deltascope` build with `-tags=postgresql -buildvcs=false -trimpath` and `-ldflags="-s -w -X github.com/Fanduzi/DeltaScope/internal/interfaces/cli.Version={{ .Tag }}"`, creating `dist/symlinks/deltascope-{mcp,server} -> deltascope` in `builds[].hooks.post` and archiving them with `strip_parent: true` (using `{{ .Version }}` in `name_template` so prerelease smoke tags match `verify_release_archive.sh` while stable tags stay byte-identical). `scripts/package_host_release_archive.sh` builds once and packages the same regular file plus relative symlinks. Exact 9 GitHub Release assets remain unchanged.
- **Verification and installer hardening:**
  `scripts/verify_release_archive.sh` validates that `deltascope` is a regular executable, validates `deltascope-server` and `deltascope-mcp` symlinks point strictly to `deltascope`, smoke-tests direct and subcommand entrypoints, and uses `file -L` so Linux GNU `file` dereferences symlinks during the `GLIBC_2.17` baseline gate. `install.sh` installs relative symlinks (`ln -sfn deltascope`) when `deltascope` is part of `BINARIES` (avoiding ~116 MiB of duplicate disk usage) and dereference-copies via `install -m 0755` for standalone subset installs such as `DELTASCOPE_BINARIES="deltascope-mcp"`, rejecting unexpected symlink targets before installation.

### 2. CLI `--output-file` & Single-Pass GitHub Action Upgrade

Eliminate duplicate audit runs by extending the CLI renderer sink rather than re-implementing renderers in Python inside `action.yml`:

- **CLI `--output-file <format>=<path>` (`internal/interfaces/cli/audit_output_files.go`):**
  - Repeatable `audit`-only flag supporting all 6 shipped formats (`markdown`, `json`, `github-actions`, `github-summary`, `sarif`, `gitlab-codequality`).
  - Fail-closed preflight runs before SQL loading, Git inspection, or database connection open: splits on the first `=`, rejects unknown formats, duplicate formats, empty/NUL/directory paths, missing parent directories, and canonical duplicate target paths (all exit `2`).
  - Renders each additional output from the single in-memory `report.Result` unaffected by `--quiet`, writes atomically via same-directory temporary file + `os.Rename`, and emits valid empty reports on `--git-diff` zero-changed runs. When no renderable result is produced (input/config/runtime failure), no output files are written.
  - Process exit code remains governed strictly by the main command's Fail Threshold (`--fail-on`) and `result`.
- **SARIF driver version (`internal/infrastructure/output/sarif/render.go`):**
  Extend `sarif.Options` with `Version` and pass `resolvedVersion()` from CLI so `runs[0].tool.driver.version` is populated for GitHub Code Scanning.
- **Composite GitHub Action (`action.yml`) single-pass execution & enhancements:**
  - **Single-pass batch CLI call:** Consolidate both `ordered` and `independent` multi-file runs onto one CLI invocation emitting `--format json` to stdout plus `--output-file` targets for `github-summary`, optional `github-actions`, and optional `sarif` (`3× -> 1×` for `ordered`/`git-diff`; `3N× -> 1×` for `independent`). Under `independent` multi-file mode, `GITHUB_STEP_SUMMARY` now uses the unified `## Files` table and aggregated `## Action Summary` consistent with `ordered` mode, while `outputs.result` retains its per-file JSON array contract.
  - **Version auto-pinning (`inputs.version` default `''`):** Pass `github.action_ref` via `env.DS_ACTION_REF`. When `inputs.version` is empty and `action_ref` matches `^v[0-9]+\.[0-9]+\.[0-9]+$`, lock directly to that tag with **zero GitHub API calls**. Bare `X.Y.Z` normalizes to `vX.Y.Z`. When falling back to `latest` (e.g., `@main` or SHA), authenticate the GitHub API lookup via a `0600` temp `curl -K` config when `inputs.token` is set (never printing tokens) and fall back to the public `/releases/latest` HTTP 302 redirect if the API fails.
  - **Zero-dependency `RUNNER_TOOL_CACHE` caching:** Cache the verified binary at `${RUNNER_TOOL_CACHE:-${RUNNER_TEMP:-/tmp}}/deltascope/<raw-ver>/<arch>/deltascope` guarded by an atomic `<install_dir>.complete` marker, preserving `action_uses == []` (zero external `uses:` actions).
  - **New `sarif-file` input & output:** Validates path safety preflight, creates parent directories, emits SARIF 2.1.0 during the single audit pass (or writes a minimal valid empty SARIF 2.1.0 document when zero files match so downstream `upload-sarif` does not fail), and omits output on pre-audit failure.
  - **New `config-lint` input (`false` | `true` | `strict`):** Runs `deltascope config lint --file <config> [--preset <preset>] [--strict]` prior to auditing when `config` is set; skips cleanly when `config` is empty. On failure (exit `2`), halts auditing and emits a bounded notice in Step Summary and PR comments without echoing local config contents.
  - **Retained 10-line `numeric_sort_key` in `action.yml`:** Deliberately kept rather than delegating multi-pattern `--glob` directly to CLI, preserving two distinct accepted contracts: `action.yml` treats 0 matched files as a clean exit-0 pass and globally sorts the union of `inputs.files` globs, whereas CLI M2-T2 (`2026-12-05-m2-t2-cli-multifile-and-migration-chain.md`) fails closed on 0-match `--glob` outside `--git-diff` and preserves per-selector expansion order.

### 3. MCP Cloud TLS, `list_rules` Filtering/Pagination, and Streaming Launcher

- **Four-dialect MCP cloud TLS via shared `connresolve.Resolve`:**
  - Extend `internal/interfaces/metadata.ConnectionInput` with `TLSMode` (`tls_mode`) and `TLSCAFile` (`tls_ca_file`) (`json`, `yaml`, `jsonschema`), covering both inline `connection` and `connections.yaml` (`connection_ref`) profiles, and include both in non-password field presence validation.
  - Route `internal/interfaces/mcp/connection.go` through `connresolve.Resolve` (leaving dialect/database/schema unbound for delayed `auditmeta.Prepare` resolution) while enforcing regular-file checks (`os.Stat` before `os.Open` so FIFOs/devices fail fast without blocking) and a `1 MiB` read cap on CA/secret files.
  - Forward `TLSMode` and `CACert` to `auditmeta.ConnectionConfig` in `audit_tool.go` (covering MySQL, TiDB, PostgreSQL, and ClickHouse with strict hostname and CA verification; no `skip-verify`/`insecure` mode is permitted).
  - Advertise `"connection.tls_mode"` and `"connection.tls_ca_file"` in `get_capabilities` (`connection_inputs`).
  - Map `connresolve.Error` to fixed bounded `connection_invalid` messages and `auditmeta.ErrorConnectionOpen` through `connresolve.Classify` to 5 fixed bounded `connection_failed` TLS Connection Failure Class messages (`TLS hostname mismatch`, `TLS unknown certificate authority`, `TLS server did not offer TLS`, `TLS certificate verification failed`, `TLS handshake failed`), keeping `"connection failed"` for all other open failures.
- **Backward-compatible `list_rules` filtering and pagination:**
  - Extend `listRulesInput` with optional `dialect` (`mysql|tidb|postgresql|clickhouse|common`), `level` (`blocker|warning|notice`), `kind` (`ddl|dml`), `category`, `preset` (`safety|standard|strict`), `limit` (`>= 0`, `0` = unlimited), and `offset` (`>= 0`).
  - Apply deterministic pipeline: `rulecatalog.Search(query)` -> `rulecatalog.QueryEntries(...)` -> `domainpolicy.ForPreset(preset)` (`Enabled == true` only) -> overflow-safe slice `[offset : min(offset+limit, total)]`. Reject invalid filter enums or negative `limit`/`offset` with `bad_request`.
  - Extend `listRulesResponse` additively with echoed active filters, `total`, `offset`, `limit`, and `has_more` while keeping `count == len(rules)` and the exact 5-field compact `ruleListItem` shape. Empty `{}` calls return the complete Rule Catalog (`count == total == len(rules)`, pagination/filter fields omitted), preserving 100% compatibility with existing callers.
  - Update `renderListRulesText` to include a compact filter/pagination header when filters or pagination are active (`<count> of <total> rules (...; <N> more available)`).
- **Streaming download & allowlisted symlink extraction in `@fanduzi/deltascope-mcp`:**
  - Refactor `packages/deltascope-mcp/lib/download.js` to stream the archive response directly to disk through a SHA-256 `Transform` `pipeline` (falling back safely to `arrayBuffer()` for legacy test mocks), reducing peak download heap usage from ~170 MiB to constant stream buffer size (~64 KiB) while preserving checksum-before-extract ordering and `finally` temp cleanup.
  - Extract only `deltascope-mcp` on demand: if `lstat` is a regular file (`<= v1.2.1` archives), copy directly; if `lstat` is a symlink (`>= v1.3.0` Multi-Call archives), verify `readlink === "deltascope"` strictly before extracting regular file `deltascope` and copying it to cached `.../deltascope-mcp`; reject all other file types or symlink targets fail-closed.
- **Keep `engines.node >= 24`:**
  Retain `engines.node >= 24` in `packages/deltascope-mcp/package.json` and fail-closed version checks in `lib/launcher.js` per accepted ADR #69 (`2026-09-04-named-public-signals.md`). `NODE_USE_ENV_PROXY=1` proxy support was introduced in Node 24.0.0 (never supported on EOL Node 20, while Node 22 approaches EOL in 2027-04).

## Public Contract & Bidirectional Compatibility Matrix

### New & Updated Surface Contracts

- **CLI (`deltascope audit`):**
  - `--output-file <format>=<path>` (repeatable; `audit`-only; exits `2` on invalid spec/format/path/duplicate, `3` on write failure).
  - `deltascope server ...` and `deltascope mcp ...` explicit Multi-Call subcommands; `deltascope-server` and `deltascope-mcp` argv0 dispatch unchanged.
  - SARIF 2.1.0 `runs[0].tool.driver.version` populated with CLI version.
- **GitHub Action (`action.yml`):**
  - Inputs: `version` default changed from `'latest'` to `''` (auto-pin to `vX.Y.Z` `action_ref`); added `sarif-file` (default `''`) and `config-lint` (default `'false'`: `false|true|strict`).
  - Outputs: added `sarif-file`; preserved `has-issues` and `result`.
- **MCP (`deltascope-mcp`):**
  - `audit_sql` `connection` and `connections.yaml` accept `tls_mode` (`disabled|enabled`) and `tls_ca_file`; `get_capabilities` advertises `connection.tls_mode` and `connection.tls_ca_file`.
  - `list_rules` accepts optional `query`, `dialect`, `level`, `kind`, `category`, `preset`, `limit`, `offset` and returns `count`, `total`, optional echoed filters, `offset`, `limit`, `has_more`, and compact `rules`.
- **Official Distribution Archives:**
  - Exact 9 GitHub Release assets unchanged (`4 tar.gz + 4 platform checksums + 1 combined checksums`).
  - Archive members: regular executable `deltascope`, relative symlinks `deltascope-server -> deltascope` and `deltascope-mcp -> deltascope`, plus `README.md`, `README_ZH.md`, `CHANGELOG.md`, `SECURITY.md`.

### Bidirectional Compatibility Matrix (`<= v1.2.1` vs `>= v1.3.0`)

| Client / Consumer | Fetching `<= v1.2.1` archive (3 standalone binaries) | Fetching `>= v1.3.0` archive (Multi-Call + symlinks) |
|---|---|---|
| **`install.sh` (`<= v1.2.1`)** | Unpacks all & copies 3 binaries (works) | Unpacks all; `install -m 0755` dereferences symlinks to working binaries (compatible) |
| **`install.sh` (`>= v1.3.0`)** | Unpacks all & installs regular files (compatible) | Deduplicates multi-binary installs via `ln -sfn deltascope`; dereferences standalone subset installs (compatible) |
| **Homebrew Cask** | Extracts regular `deltascope` binary (works) | Extracts regular `deltascope` binary (zero changes, compatible) |
| **`action.yml` (`<= v1.2.1`)** | Extracts regular `deltascope` binary (works) | Extracts regular `deltascope` binary (compatible) |
| **`action.yml` (`>= v1.3.0`)** | **Incompatible** with explicit `version: <= v1.2.1` (the single-pass Action relies on `--output-file`, which shipped in `v1.3.0`, and fails with CLI exit `2`); pair with CLI `>= v1.3.0` or leave `version` empty so `action_ref` auto-pins to the matching `v1.3.0+` binary | Single-pass `--output-file` + `RUNNER_TOOL_CACHE` (recommended) |
| **`@fanduzi/deltascope-mcp@1.2.1`** | Full `tar -xzf` + `copyFile("deltascope-mcp")` (works) | Full `tar -xzf` unpacks target + symlink; `copyFile` dereferences to regular `deltascope-mcp` (compatible) |
| **`@fanduzi/deltascope-mcp` (`>= v1.3.0`)** | On-demand extract sees `lstat.isFile()` -> copies directly (compatible) | On-demand extract verifies symlink target `=== "deltascope"`, extracts `deltascope`, caches as regular `deltascope-mcp` (compatible) |

## Privacy / No-Leak Contract

- **MCP TLS error and file-read hygiene:** `tls_ca_file` paths, system `errno` differences (`ENOENT` vs `EACCES`), PEM contents, host/port/user/password values, and raw database driver diagnostics are never echoed into MCP `content[0].text` or `structuredContent`. `os.Stat` runs before `os.Open` to reject non-regular files (FIFOs/devices) without blocking, and reads are capped at `1 MiB`.
- **Action PR comment & token hygiene:** `config-lint` failures emit only a fixed bounded summary (`Policy config lint failed (CLI exit 2). See the job log for details.`) to PR comments without leaking config paths or YAML contents. When `inputs.token` is used to query the GitHub Releases API, it is written to a `0600` temporary `curl -K` file cleaned up on `EXIT` and never printed to stdout/stderr.
- **Symlink allowlist:** `packages/deltascope-mcp/lib/download.js`, `install.sh` (enforcing `need_cmd readlink`), and `scripts/verify_release_archive.sh` all fail closed if `deltascope-mcp` or `deltascope-server` is a symlink targeting anything other than the exact relative name `deltascope`, or if `deltascope` itself is a symlink (blocking chained symlinks and archive symlink traversal).

## Deferred / Out Of Scope

- Splitting release archives into per-binary downloads (25–33 assets); Multi-Call already delivers >80% reduction while preserving the 9-asset SemVer `v1.x` contract.
- Embedding external Actions (`actions/cache`, `github/codeql-action/upload-sarif`) inside `action.yml`; `action.yml` preserves its zero-external-`uses:` guarantee (`RUNNER_TOOL_CACHE` provides built-in reuse, and callers may optionally upload `outputs.sarif-file`).
- Changing parameterless MCP `list_rules` (`{}`) to truncate by default; keeping full-catalog return preserves backward compatibility while giving agents explicit filtering and pagination.
- Adding matching `preset`/pagination query parameters to HTTP `GET /v1/rules` (can be evaluated independently in a future slice).
- Lowering `@fanduzi/deltascope-mcp` `engines.node` below Node 24.
- Replacing `action.yml`'s 10-line `numeric_sort_key` / glob expansion with direct CLI `--glob` passthrough.

## Relations to Existing ADRs

- **Extends [`2026-12-05-dx-t3-action-output-and-pr-comment-contract.md`](2026-12-05-dx-t3-action-output-and-pr-comment-contract.md):** preserves native CLI renderer reuse by shifting from repeated invocations to single-pass CLI `--output-file`, and adds `sarif-file`, `config-lint`, `action_ref` auto-pinning, and `RUNNER_TOOL_CACHE`.
- **Extends [`2026-08-18-mcp-list-rules-compact-output.md`](2026-08-18-mcp-list-rules-compact-output.md):** realizes its anticipated pagination/filtering evolution additively while preserving the compact 5-field row and parameterless full-catalog contract.
- **Extends [`2026-09-06-transport-connection-resolution.md`](2026-09-06-transport-connection-resolution.md):** completes MCP integration with `connresolve.Resolve` and `connresolve.Classify` for four-dialect TLS (`tls_mode` / `tls_ca_file`), closing the prior MCP-TLS non-goal.
- **Preserves [`2026-09-04-named-public-signals.md`](2026-09-04-named-public-signals.md):** retains `engines.node >= 24` (#69) and bounded connection failure classifications.
- **Preserves [`2026-12-05-m2-t2-cli-multifile-and-migration-chain.md`](2026-12-05-m2-t2-cli-multifile-and-migration-chain.md):** keeps CLI per-selector expansion ordering and 0-match fail-closed semantics intact.

## Verification Evidence & Links

### Measured Release Archive Sizes (Integrated `v1.3.0` Branch, `VERSION=v0.0.0-dev`)

- **macOS `darwin/arm64` (`make verify-pg-host-release-archive`):** `17,336,015` bytes (`16.53 MiB`, SHA-256 `b8c0e7a1cd3788a6a45479db0907aeef2b1fe884f167a944545bb7c1504afbb1`) vs `85.41 MiB` (`89,560,883` B) `v1.2.1` baseline (**-80.6%**); regular `deltascope` binary `61,313,890` bytes (`58.47 MiB`), `deltascope-server -> deltascope` (`0` B symlink), `deltascope-mcp -> deltascope` (`0` B symlink).
- **Linux `linux/amd64` (`make verify-pg-linux-release-archive VERSION=v0.0.0-dev`, `manylinux2014_x86_64`, GoReleaser `v2.12.7`):** `19,047,762` bytes (`18.17 MiB`, SHA-256 `5923bae059904450e746836fd0dcec683a3764ee9ac27bfb113d01a49d162f14`); regular stripped ELF `deltascope` binary `64,809,560` bytes (`61.81 MiB`, `file -L` verified `<= GLIBC_2.17`), `deltascope-mcp -> deltascope` (`0` B symlink), `deltascope-server -> deltascope` (`0` B symlink).
- **Cross-module real archive smoke (Task 3 host archive + Task 5 streaming `download.js` + Task 2 MCP stdio):** streamed `deltascope_0.0.0-dev_darwin_arm64.tar.gz` via Web `ReadableStream`, verified SHA-256, allowlist-extracted `deltascope-mcp -> deltascope` as regular executable `deltascope-mcp`, confirmed `-version` prints `v0.0.0-dev`, and verified live MCP stdio `initialize`, filtered `list_rules` (`dialect=clickhouse, limit=3` -> `count=3, total=48, has_more=true`), and `get_capabilities` TLS inputs (`connection.tls_mode`, `connection.tls_ca_file`).

### Gate Verification Summary (Integrated Branch)

- **Go unit, PostgreSQL-tagged, SQL corpus, formatting & static analysis:** `make test`, `make pg-unit-test-gates`, `make sql-corpus-gates`, `make release-gofmt-gate`, `make lint` (`0 issues`) — all PASS.
- **Contract suites:** `python3 scripts/test_action_yml.py` (48 tests OK), `bash scripts/test_install.sh` (71 passed, 0 failed), `python3 scripts/test_homebrew_cask.py` (2 tests OK), `python3 scripts/test_verify_release_assets.py` (24 tests OK), `npm test --prefix packages/deltascope-mcp` (38 passed, 0 failed) — all PASS.
- **Archive & release hygiene:** `make verify-pg-host-release-archive`, `make verify-pg-linux-release-archive VERSION=v0.0.0-dev`, `make release-source-location-smoke`, `make release-dialect-hygiene-gates` — all PASS.
- **Four-dialect + TLS Docker E2E:** `make test-e2e-all` (MySQL, TiDB, PostgreSQL, ClickHouse, CLI TLS 12/12), `make test-e2e-http-tls` (12/12), and `CGO_ENABLED=1 go test -tags 'e2e,tls,postgresql' -count=1 -run 'TestTLSMCP' -v ./cmd/deltascope-mcp` (18/18: 10 stdio + 8 Docker MySQL 8.4/PostgreSQL 17, verified under both macOS LibreSSL 3.3.6 and OpenSSL 3.6.1 after adding explicit RFC 5280 `v3_ca` `basicConstraints = critical, CA:TRUE` extensions in `docker/tls-e2e/generate-certs.sh`) — all PASS.
- **Docs, ADR & verification hygiene:** `make docs-example-gates`, `make decision-record-gate`, `make verification-hygiene-gate` — all PASS.

### Key Implementation, Test, and Verification Links

- **CLI `--output-file` & SARIF driver version:** [`internal/interfaces/cli/audit_output_files.go`](../../internal/interfaces/cli/audit_output_files.go), [`internal/interfaces/cli/audit_output_files_test.go`](../../internal/interfaces/cli/audit_output_files_test.go), [`internal/infrastructure/output/sarif/render.go`](../../internal/infrastructure/output/sarif/render.go), [`internal/infrastructure/output/sarif/render_test.go`](../../internal/infrastructure/output/sarif/render_test.go).
- **MCP Cloud TLS & `list_rules` filtering/pagination:** [`internal/interfaces/metadata/connection.go`](../../internal/interfaces/metadata/connection.go), [`internal/interfaces/mcp/connection.go`](../../internal/interfaces/mcp/connection.go), [`internal/interfaces/mcp/tool_errors.go`](../../internal/interfaces/mcp/tool_errors.go), [`internal/interfaces/mcp/rule_tools.go`](../../internal/interfaces/mcp/rule_tools.go), [`internal/interfaces/mcp/server.go`](../../internal/interfaces/mcp/server.go), [`cmd/deltascope-mcp/main_e2e_tls_test.go`](../../cmd/deltascope-mcp/main_e2e_tls_test.go).
- **Multi-Call & stripped symlink packaging:** [`cmd/deltascope/main.go`](../../cmd/deltascope/main.go), [`cmd/deltascope/main_multicall_test.go`](../../cmd/deltascope/main_multicall_test.go), [`internal/interfaces/http/run.go`](../../internal/interfaces/http/run.go), [`internal/interfaces/mcp/run.go`](../../internal/interfaces/mcp/run.go), [`.goreleaser.yml`](../../.goreleaser.yml), [`.goreleaser.pg-smoke.yml`](../../.goreleaser.pg-smoke.yml), [`.goreleaser.pg-smoke-arm64.yml`](../../.goreleaser.pg-smoke-arm64.yml), [`scripts/package_host_release_archive.sh`](../../scripts/package_host_release_archive.sh), [`scripts/verify_release_archive.sh`](../../scripts/verify_release_archive.sh), [`install.sh`](../../install.sh), [`scripts/test_install.sh`](../../scripts/test_install.sh).
- **Single-pass GitHub Action:** [`action.yml`](../../action.yml), [`scripts/test_action_yml.py`](../../scripts/test_action_yml.py), [`docs/examples/github-actions.yml`](../../docs/examples/github-actions.yml).
- **Streaming MCP launcher:** [`packages/deltascope-mcp/lib/download.js`](../../packages/deltascope-mcp/lib/download.js), [`packages/deltascope-mcp/test/download.test.js`](../../packages/deltascope-mcp/test/download.test.js), [`packages/deltascope-mcp/README.md`](../../packages/deltascope-mcp/README.md).
- **Milestone commit chain:** `5cdc7357e` (CLI `--output-file` & SARIF driver version) -> `ac2b9b7be` (single-pass Action) -> `7ada35c52` (MCP cloud TLS & `list_rules` filtering/pagination) -> `c711469d0` (Multi-Call binary & stripped symlink packaging) -> `fec45626a` (streaming launcher & allowlisted symlink extraction) -> `df6ef8745` (`docker/tls-e2e/generate-certs.sh` LibreSSL RFC 5280 `v3_ca` fix) -> `15347b4d4` (milestone ADR & bilingual docs) -> blind-review defense-in-depth & ADR accuracy follow-up commit.

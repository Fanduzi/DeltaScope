# Decision: Add MCP Registry and Repository Discovery Metadata

- Date: 2026-08-18
- Status: Accepted
- Pull request: [#27](https://github.com/Fanduzi/DeltaScope/pull/27)

## Context

DeltaScope already publishes the `@fanduzi/deltascope-mcp` stdio launcher, but
the repository has no official MCP Registry metadata or repository-root MCP
configuration for catalogs that discover one automatically.

The official registry also verifies the namespace against an ownership marker
in the published npm package. The current `0.480.0` package predates that
marker, so repository metadata can land now while registry publication must
wait for the next release.

## Decision

- Reserve `io.github.fanduzi/deltascope` as the registry name in `server.json`
  and the npm package's `mcpName`.
- Add a repository-root `.mcp.json` that launches the existing package with
  `npx -y @fanduzi/deltascope-mcp` over stdio.
- Keep registry and npm package versions synchronized through the existing
  release-version-surface gate.
- Defer `mcp-publisher publish` until a newly published npm package contains
  the ownership marker.

## Boundaries

This metadata does not add an MCP tool, change transport behavior, modify audit
results, publish a package, or register the server. Registry login and publish
remain explicit release operations.

## Acceptance Criteria

The official `mcp-publisher` 1.8.1 validated `server.json`; npm, docs, release,
lint, and default test gates passed. Review of fixed range
`af70e8e954998c07fe1623c2a22723aade248d1c...0adc46db776b07a024a7afcf68b6b76daf4ea18b`
found no unresolved P0, P1, or P2. The refreshed pull-request CI is required to
pass again after this documentation-only acceptance commit before merge.

## Amendment (2027-01-02)

### Context

Attempting `mcp-publisher publish` for `1.3.0` surfaced two Official MCP
Registry server-side enforcement rules that differed from the earlier local
assumptions:

1. `server.json` `description` must be `<= 100` characters (the ClickHouse
   update expanded it to 101 characters, causing HTTP 422).
2. Official MCP Registry GitHub personal namespace authorization is
   case-sensitive: GitHub user `Fanduzi` is granted `io.github.Fanduzi/*`, so
   publishing lowercase `io.github.fanduzi/deltascope` fails with HTTP 403.

Because npm `@fanduzi/deltascope-mcp@1.3.0` is immutable with lowercase
`mcpName` (`io.github.fanduzi/deltascope`) and the launcher derives the GitHub
Release tag `v<version>` directly from `package.json` (`version`), aligning
`mcpName` requires publishing patch release `v1.3.1` across GitHub Release and
npm before running `mcp-publisher publish`.

### Amended Decision

- Supersede the lowercase reservation above: starting with `v1.3.1`, the
  canonical Official MCP Registry name in `server.json` and the npm ownership
  marker `mcpName` in `packages/deltascope-mcp/package.json` are both
  `io.github.Fanduzi/deltascope`.
- Keep `server.json` `description` strictly within `1..100` characters.
- Enforce both the exact-case namespace (`io.github.Fanduzi/deltascope`) and
  the `1..100` description length limit in
  `scripts/verify_release_version_surfaces.sh` and
  `scripts/verify_docs_examples.py` (with unit tests in
  `scripts/test_verify_docs_examples.py`).

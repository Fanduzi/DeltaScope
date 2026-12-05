# Decision on lightweight verification evidence

Date: 2026-12-05
Status: Accepted
Milestone: M2-T3

## Context

At `3036bb52492750addde00f65e8baa713ae1dda45`, `docs/verification/` held
38,202 tracked files and 786,467,287 logical bytes. The 370 Markdown files
accounted for 1,879,839 bytes. The other 37,832 files accounted for
784,587,448 bytes. The published tag `v0.515.0` has the identical tree at
that path.

After pruning the non-Markdown files and adding the policy README and archive
index, the directory holds 372 tracked Markdown files and 1,892,284 logical
bytes. The original 370 Markdown files are byte-for-byte intact.

## Decision

Keep concise verification contracts, closeout summaries, and case matrices in
Markdown, with optional compact `.sha256` manifests for evidence stored
elsewhere. Remove the historical raw files from the current tree and publish
an index for retrieving their original paths from Git.

## Rationale

Maintainers can review the evidence summaries directly in the checkout and
recover the original files on demand. Keeping raw runs out of future commits
reduces checkout size. Scanning the filesystem catches accidental output
before it enters the index, including files Git ignores. The largest retained
Markdown file is 88,920 bytes, so the 256 KiB per-file limit accommodates it.

## Public Contract / Repo Policy

- `docs/verification/` accepts regular `.md` and `.sha256` files. Keep raw
  `artifact.json` files, stdout, stderr, command logs, per-case JSON, SQL or YAML
  dumps, patches, diffs, and copied policy trees outside this directory.
- `make verification-hygiene-gate` checks the filesystem and runs the checker
  tests. It allows at most 256 KiB per file, 1,000 files, and 10 MiB of logical
  file content in total. A missing evidence directory is a gate failure.
- Historical raw paths remain available at `3036bb52` and `v0.515.0`.
  The archive index gives retrieval commands for all 74 top-level directories.

## Deferred / Out Of Scope

Git history and published tags remain untouched. Product behavior, fixture
formats, and workflow wiring remain outside this change. Historical Markdown
references to raw artifacts use the retrieval paths in the archive index.

## Verification Evidence

The baseline and release tag resolve to the same verification tree. Git archive
retrieved the original T06 artifact path from the release tag, and the pruning
audit verified the original Markdown paths and content. The runtime-reference
audit found no scripts, workflows, or tests that require the pruned files.
`make verification-hygiene-gate` passed on the pruned tree and all eleven checker
tests passed, including case-insensitive raw names, nested `.git` rejection,
symlinks, inclusive limits, and the real checkout. The Go,
DDL inventory and golden validator, SQL corpus, documentation, and release
contract checks also passed.

## Consequences

Future verification runs should write raw output outside `docs/verification/`
and record its location and identity in a concise summary. Retrieve older raw
files from Git using their original repository-relative paths.

## Links

- [Issue #157](https://github.com/Fanduzi/DeltaScope/issues/157)
- [Baseline commit](https://github.com/Fanduzi/DeltaScope/commit/3036bb52492750addde00f65e8baa713ae1dda45) and [published tag](https://github.com/Fanduzi/DeltaScope/tree/v0.515.0/docs/verification)
- [Verification evidence policy](../verification/README.md) and [archive index](../verification/ARCHIVE_INDEX.md)
- [Hygiene checker](../../scripts/verify_verification_hygiene.py) and [checker tests](../../scripts/test_verify_verification_hygiene.py)

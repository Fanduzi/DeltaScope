# Verification evidence

Commit concise, human-readable Markdown (`.md`) contracts, closeout summaries,
and case matrices. A compact `.sha256` checksum manifest may accompany a
summary to identify evidence stored elsewhere.

Keep raw `artifact.json` files, stdout, stderr, command logs, per-case JSON,
SQL or YAML dumps, patches, diffs, and copied policy trees outside
`docs/verification/`. Point the summary to the stored evidence and record the
source commit, commands, and results needed to interpret it. Keep inputs that
automated tests need in the appropriate fixture directory under `testdata/`.

Run `make verification-hygiene-gate` before staging evidence. The gate scans
tracked, untracked, and ignored files under `docs/verification/`. It accepts
`.md` and `.sha256` files up to 256 KiB each, with at most 1,000 files and
10 MiB of logical file content in total.

## Retrieve historical evidence

Raw files removed from the current tree remain in commit `3036bb52`. The
published tag `v0.515.0` contains the same pre-M1 verification tree. The
archive index maps the original paths to Git retrieval commands.
[Archive index](ARCHIVE_INDEX.md)

Run these commands from the repository root. The first prints one file. The
second extracts a directory into a temporary location.

```sh
git show 3036bb52:docs/verification/t06-a17/ee06c8e4d45f8d80ae1218b9de1041d9211f3037/golden/T06/artifact.json
evidence_dir=$(mktemp -d)
git archive v0.515.0 docs/verification/t06-a17 | tar -x -C "$evidence_dir"
```

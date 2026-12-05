#!/usr/bin/env python3
"""Check that docs/verification contains only lightweight evidence."""

import argparse
from fnmatch import fnmatchcase
import os
from pathlib import Path
import stat
import sys


ALLOWED_EXTENSIONS = {".md", ".sha256"}
RAW_NAMES = (
    "artifact.json",
    "*-artifact.json",
    "*.stdout.*",
    "*.stderr.*",
    "golden-policy*.yaml",
)
MAX_FILE_BYTES = 256 * 1024
MAX_FILES = 1_000
MAX_TOTAL_BYTES = 10 * 1024**2


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path("."), help="repository root (default: current directory)")
    args = parser.parse_args()
    evidence = args.root / "docs" / "verification"

    errors = []
    count = total_bytes = 0
    try:
        if not stat.S_ISDIR(evidence.lstat().st_mode):
            raise OSError(f"{evidence} must be a directory")
        pending = [evidence]
        while pending:
            with os.scandir(pending.pop()) as entries:
                for entry in entries:
                    info = entry.stat(follow_symlinks=False)
                    path = Path(entry.path)
                    if stat.S_ISDIR(info.st_mode):
                        if entry.name == ".git":
                            relative = path.relative_to(args.root).as_posix()
                            errors.append(f"{relative}: nested .git directories are not allowed under docs/verification")
                            continue
                        pending.append(path)
                        continue

                    relative = path.relative_to(args.root).as_posix()
                    if not stat.S_ISREG(info.st_mode):
                        errors.append(f"{relative}: only regular files are allowed")
                        continue

                    count += 1
                    total_bytes += info.st_size
                    if any(fnmatchcase(entry.name.lower(), pattern) for pattern in RAW_NAMES):
                        errors.append(f"{relative}: raw evidence filename; store the raw file outside docs/verification")
                    elif path.suffix not in ALLOWED_EXTENSIONS:
                        errors.append(f"{relative}: only .md and .sha256 files are allowed; move raw evidence outside docs/verification")
                    if info.st_size > MAX_FILE_BYTES:
                        errors.append(f"{relative}: {info.st_size:,} bytes exceeds 256 KiB per file; keep a concise summary")
    except OSError as error:
        print(f"verification-hygiene: cannot scan {evidence}: {error}", file=sys.stderr)
        return 1

    if count > MAX_FILES:
        errors.append(f"docs/verification: {count:,} files exceeds the 1,000-file limit; consolidate or move evidence")
    if total_bytes > MAX_TOTAL_BYTES:
        errors.append(f"docs/verification: {total_bytes:,} bytes exceeds the 10 MiB total limit; consolidate or move evidence")
    if errors:
        for error in sorted(errors):
            print(f"verification-hygiene: {error}", file=sys.stderr)
        return 1

    print(f"verification-hygiene: PASS ({count:,} files, {total_bytes / 1024**2:.2f} MiB)")
    return 0


if __name__ == "__main__":
    sys.exit(main())

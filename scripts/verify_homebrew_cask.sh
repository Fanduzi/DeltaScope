#!/usr/bin/env bash
set -euo pipefail

CASK="${CASK:-}"
VERSION="${VERSION:-}"
DARWIN_AMD64_SHA256="${DARWIN_AMD64_SHA256:-}"
DARWIN_ARM64_SHA256="${DARWIN_ARM64_SHA256:-}"

fail() {
  printf '[verify-homebrew-cask][FAIL] %s\n' "$*" >&2
  exit 1
}

require_grep() {
  local pattern="$1"
  local description="$2"

  grep -Fq "${pattern}" "${CASK}" || fail "missing ${description}: ${pattern}"
}

main() {
  [[ -n "${CASK}" ]] || fail "CASK is required"
  [[ -n "${VERSION}" ]] || fail "VERSION is required"
  [[ -n "${DARWIN_AMD64_SHA256}" ]] || fail "DARWIN_AMD64_SHA256 is required"
  [[ -n "${DARWIN_ARM64_SHA256}" ]] || fail "DARWIN_ARM64_SHA256 is required"
  [[ -f "${CASK}" ]] || fail "cask file not found: ${CASK}"

  local raw_version
  raw_version="${VERSION#v}"
  [[ -n "${raw_version}" ]] || fail "VERSION must resolve to a non-empty raw version"

  require_grep 'cask "deltascope" do' "cask declaration"
  require_grep "version \"${raw_version}\"" "cask version"
  require_grep 'url "https://github.com/Fanduzi/DeltaScope/releases/download/v#{version}/deltascope_#{version}_darwin_amd64.tar.gz"' "darwin amd64 URL template"
  require_grep 'url "https://github.com/Fanduzi/DeltaScope/releases/download/v#{version}/deltascope_#{version}_darwin_arm64.tar.gz"' "darwin arm64 URL template"
  require_grep "sha256 \"${DARWIN_AMD64_SHA256}\"" "darwin amd64 sha256"
  require_grep "sha256 \"${DARWIN_ARM64_SHA256}\"" "darwin arm64 sha256"
  require_grep '  desc "Offline SQL review for MySQL, TiDB, PostgreSQL, and ClickHouse"' "cask description"
  require_grep '  depends_on macos: :monterey' "macOS-only dependency"
  require_grep 'binary "deltascope"' "binary stanza"
  require_grep '  postflight_steps do' "declarative postflight stanza"
  require_grep '    on_macos do' "declarative macOS guard"
  require_grep '      run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{staged_path}}/deltascope"]' "install-time quarantine step"
}

main "$@"

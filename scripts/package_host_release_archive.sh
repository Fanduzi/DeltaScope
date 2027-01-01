#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BUILD_DIR="${BUILD_DIR:-bin}"
DIST_DIR="${DIST_DIR:-dist}"
VERSION="${VERSION:-}"
RAW_VERSION="${VERSION#v}"
PACKAGE_DIR=""

cleanup() {
  if [[ -n "${PACKAGE_DIR}" ]]; then
    rm -rf "${PACKAGE_DIR}"
  fi
}

resolve_path() {
  case "$1" in
    /*) printf '%s' "$1" ;;
    *) printf '%s/%s' "${ROOT_DIR}" "$1" ;;
  esac
}

fail() {
  printf '[host-release-package][FAIL] %s\n' "$*" >&2
  exit 1
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "missing required command: $1"
}

detect_os() {
  case "$(uname -s)" in
    Darwin) printf 'darwin' ;;
    Linux) printf 'linux' ;;
    *) fail "unsupported operating system: $(uname -s)" ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
  esac
}

main() {
  require_cmd cp
  require_cmd ln
  require_cmd mkdir
  require_cmd mktemp
  require_cmd rm
  require_cmd tar
  require_cmd shasum

  [[ -n "${VERSION}" ]] || fail "VERSION is required (example: VERSION=v0.17.0)"
  [[ -n "${RAW_VERSION}" ]] || fail "VERSION must resolve to a non-empty raw version"

  local build_dir_abs dist_dir_abs
  build_dir_abs="$(resolve_path "${BUILD_DIR}")"
  dist_dir_abs="$(resolve_path "${DIST_DIR}")"

  local os arch archive_basename archive_path checksum_basename checksum_path
  os="$(detect_os)"
  arch="$(detect_arch)"
  archive_basename="deltascope_${RAW_VERSION}_${os}_${arch}.tar.gz"
  archive_path="${dist_dir_abs}/${archive_basename}"
  checksum_basename="deltascope_${RAW_VERSION}_${os}_${arch}_checksums.txt"
  checksum_path="${dist_dir_abs}/${checksum_basename}"

  [[ -f "${build_dir_abs}/deltascope" ]] || fail "missing binary: ${build_dir_abs}/deltascope"

  mkdir -p "${dist_dir_abs}"
  PACKAGE_DIR="$(mktemp -d "${dist_dir_abs}/host-package.XXXXXX")"
  trap cleanup EXIT

  cp -L "${build_dir_abs}/deltascope" "${PACKAGE_DIR}/deltascope"
  ln -sfn deltascope "${PACKAGE_DIR}/deltascope-server"
  ln -sfn deltascope "${PACKAGE_DIR}/deltascope-mcp"
  cp "${ROOT_DIR}/README.md" "${PACKAGE_DIR}/README.md"
  cp "${ROOT_DIR}/README_ZH.md" "${PACKAGE_DIR}/README_ZH.md"
  cp "${ROOT_DIR}/CHANGELOG.md" "${PACKAGE_DIR}/CHANGELOG.md"
  cp "${ROOT_DIR}/SECURITY.md" "${PACKAGE_DIR}/SECURITY.md"

  COPYFILE_DISABLE=1 tar -C "${PACKAGE_DIR}" -czf "${archive_path}" \
    deltascope deltascope-server deltascope-mcp README.md README_ZH.md CHANGELOG.md SECURITY.md
  printf '%s  %s\n' "$(shasum -a 256 "${archive_path}" | cut -d' ' -f1)" "${archive_basename}" > "${checksum_path}"
}

main "$@"

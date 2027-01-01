#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="${SCRIPT_DIR}/../install.sh"
TEMP_DIR="$(mktemp -d)"
PASSED=0
FAILED=0

cleanup() {
  rm -rf "${TEMP_DIR}"
}
trap cleanup EXIT

pass() {
  printf '  PASS: %s\n' "$1"
  PASSED=$((PASSED + 1))
}

fail() {
  printf '  FAIL: %s\n' "$1"
  FAILED=$((FAILED + 1))
}

setup_case() {
  local name="$1" archive_mode="${2:-regular}" tool command_path

  CASE_DIR="${TEMP_DIR}/${name}"
  mkdir -p "${CASE_DIR}/tools" "${CASE_DIR}/fixture" "${CASE_DIR}/install"
  printf '#!/bin/sh\nprintf '\''invoked:%%s\\n'\'' "${0##*/}"\n' > "${CASE_DIR}/fixture/deltascope"
  chmod +x "${CASE_DIR}/fixture/deltascope"
  case "${archive_mode}" in
    regular)
      cp "${CASE_DIR}/fixture/deltascope" "${CASE_DIR}/fixture/deltascope-server"
      cp "${CASE_DIR}/fixture/deltascope" "${CASE_DIR}/fixture/deltascope-mcp"
      ;;
    symlink)
      ln -sfn deltascope "${CASE_DIR}/fixture/deltascope-server"
      ln -sfn deltascope "${CASE_DIR}/fixture/deltascope-mcp"
      ;;
    bad-symlink)
      ln -sfn deltascope "${CASE_DIR}/fixture/deltascope-server"
      ln -sfn ../escape "${CASE_DIR}/fixture/deltascope-mcp"
      ;;
    chained-symlink)
      rm -f "${CASE_DIR}/fixture/deltascope"
      printf '#!/bin/sh\nprintf '\''external\\n'\''\n' > "${CASE_DIR}/external-target"
      chmod +x "${CASE_DIR}/external-target"
      ln -sfn "${CASE_DIR}/external-target" "${CASE_DIR}/fixture/deltascope"
      ln -sfn deltascope "${CASE_DIR}/fixture/deltascope-server"
      ln -sfn deltascope "${CASE_DIR}/fixture/deltascope-mcp"
      ;;
    *)
      printf 'unknown archive_mode: %s\n' "${archive_mode}" >&2
      exit 1
      ;;
  esac
  tar -czf "${CASE_DIR}/archive.tar.gz" -C "${CASE_DIR}/fixture" deltascope deltascope-server deltascope-mcp

  cat > "${CASE_DIR}/fake-downloader" <<'EOF'
#!/bin/sh
set -eu

client="${0##*/}"
log="${FAKE_LOG:?}"
url=""
output=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    -o)
      output="$2"
      shift 2
      ;;
    -w)
      shift 2
      ;;
    -qO-)
      output="-"
      shift
      ;;
    -qO)
      output="$2"
      shift 2
      ;;
    --*)
      shift
      ;;
    -*)
      shift
      ;;
    *)
      url="$1"
      shift
      ;;
  esac
done

case "${url}" in
  https://api.github.com/repos/Fanduzi/DeltaScope/releases/latest)
    printf 'api\n' >> "${log}"
    response=''
    case "${FAKE_API_MODE}" in
      success) response='{"tag_name":"v1.2.3"}' ;;
      invalid) response='{"tag_name":"latest"}' ;;
      empty) response='' ;;
      failure)
        printf 'untrusted response body: rate limit exceeded\n' >&2
        exit 22
        ;;
      *) exit 1 ;;
    esac
    if [ "${output}" = '-' ] || [ -z "${output}" ]; then
      printf '%s\n' "${response}"
    else
      printf '%s\n' "${response}" > "${output}"
    fi
    ;;
  https://github.com/Fanduzi/DeltaScope/releases/latest)
    printf 'redirect\n' >> "${log}"
    case "${FAKE_REDIRECT_MODE}" in
      success) target='https://github.com/Fanduzi/DeltaScope/releases/tag/v1.2.3' ;;
      invalid) target='https://github.com/Fanduzi/DeltaScope/releases/tag/v1.2' ;;
      nonrelease) target='https://example.test/not-a-release' ;;
      empty) target='' ;;
      failure)
        printf 'untrusted response body: redirect failed\n' >&2
        exit 22
        ;;
      *) exit 1 ;;
    esac
    if [ "${client}" = 'curl' ]; then
      [ -n "${target}" ] && printf '%s\n' "${target}"
    elif [ -n "${target}" ]; then
      printf 'Location: %s [following]\n' "${target}" >&2
    fi
    ;;
  "${FAKE_RELEASE_URL}/${FAKE_ASSET}")
    printf 'asset\n' >> "${log}"
    printf 'download-url:%s\n' "${url}" >> "${log}"
    cp "${FAKE_ARCHIVE}" "${output}"
    if [ "${FAKE_CHECKSUM_MODE}" = corrupted ]; then
      printf 'corruption' >> "${output}"
    fi
    ;;
  "${FAKE_RELEASE_URL}/${FAKE_ASSET%.tar.gz}_checksums.txt")
    printf 'platform-checksum\n' >> "${log}"
    [ "${FAKE_CHECKSUM_MODE}" != generic ] && [ "${FAKE_CHECKSUM_MODE}" != missing ] || exit 22
    cp "${FAKE_CHECKSUMS}" "${output}"
    ;;
  "${FAKE_RELEASE_URL}/deltascope_${FAKE_RAW_VERSION}_checksums.txt")
    printf 'generic-checksum\n' >> "${log}"
    [ "${FAKE_CHECKSUM_MODE}" = generic ] || exit 22
    cp "${FAKE_CHECKSUMS}" "${output}"
    ;;
  *)
    printf 'unexpected URL: %s\n' "${url}" >&2
    exit 1
    ;;
esac
EOF
  chmod +x "${CASE_DIR}/fake-downloader"

  cat > "${CASE_DIR}/tools/tar" <<'EOF'
#!/bin/sh
printf 'extract\n' >> "${FAKE_LOG}"
exec "${FAKE_TAR}" "$@"
EOF
  chmod +x "${CASE_DIR}/tools/tar"

  for tool in awk cp cut gzip head id install ln mkdir mktemp readlink rm sed tail tr uname; do
    if [ "${tool}" = readlink ] && [ "${name}" = "missing-readlink-curl" ]; then
      continue
    fi
    command_path="$(command -v "${tool}")"
    ln -s "${command_path}" "${CASE_DIR}/tools/${tool}"
  done
}

run_case() {
  local name="$1" client="$2" api_mode="$3" redirect_mode="$4" version="$5"
  local checksum_mode="${6:-platform}" hash_mode="${7:-available}"
  local archive_mode="${8:-regular}" binaries_override="${9:-deltascope}" interactive_input="${10:-2}"
  local status os arch tag asset digest fixture_hash tool binaries="${binaries_override}"
  local -a runner=(env)
  if [ "${name}" = interactive ] || [ "${name}" = interactive-symlink ]; then
    binaries=''
    # Give only stdin a terminal; keep stdout and stderr separate on BSD and Linux.
    runner=(python3 -c '
import os, pty, subprocess, sys
choice = sys.argv[1]
master, slave = pty.openpty()
os.write(master, (choice + "\n").encode())
sys.exit(subprocess.run(sys.argv[2:], stdin=slave, timeout=30).returncode)
' "${interactive_input}" env)
  fi

  setup_case "${name}-${client}" "${archive_mode}"
  ln -s "${CASE_DIR}/fake-downloader" "${CASE_DIR}/tools/${client}"
  : > "${CASE_DIR}/calls.log"

  case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; esac
  case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; esac
  tag="${version:-v1.2.3}"
  case "${tag}" in [0-9]*) tag="v${tag}" ;; esac
  asset="deltascope_${tag#v}_${os}_${arch}.tar.gz"

  if command -v sha256sum >/dev/null; then
    fixture_hash="$(sha256sum < "${CASE_DIR}/archive.tar.gz")"
  else
    fixture_hash="$(shasum -a 256 < "${CASE_DIR}/archive.tar.gz")"
  fi
  digest="${fixture_hash%% *}"
  if [ "${hash_mode}" = shasum ]; then
    ln -s "$(command -v shasum)" "${CASE_DIR}/tools/shasum"
  elif [ "${hash_mode}" = available ]; then
    for tool in sha256sum shasum; do
      if command -v "${tool}" >/dev/null; then
        ln -s "$(command -v "${tool}")" "${CASE_DIR}/tools/${tool}"
      fi
    done
  fi
  printf '%s  %s\n' "${digest}" "${asset}.other" > "${CASE_DIR}/checksums.txt"
  if [ "${checksum_mode}" != no-entry ]; then
    printf '%s  %s\n' "${digest}" "${asset}" >> "${CASE_DIR}/checksums.txt"
  fi
  if [ "${checksum_mode}" = duplicate ]; then
    printf '%s  %s\n' "${digest}" "${asset}" >> "${CASE_DIR}/checksums.txt"
  fi

  set +e
  "${runner[@]}" \
    PATH="${CASE_DIR}/tools" \
    FAKE_LOG="${CASE_DIR}/calls.log" \
    FAKE_ARCHIVE="${CASE_DIR}/archive.tar.gz" \
    FAKE_CHECKSUMS="${CASE_DIR}/checksums.txt" \
    FAKE_ASSET="${asset}" \
    FAKE_RAW_VERSION="${tag#v}" \
    FAKE_RELEASE_URL="https://github.com/Fanduzi/DeltaScope/releases/download/${tag}" \
    FAKE_CHECKSUM_MODE="${checksum_mode}" \
    FAKE_TAR="$(command -v tar)" \
    FAKE_API_MODE="${api_mode}" \
    FAKE_REDIRECT_MODE="${redirect_mode}" \
    DELTASCOPE_REPO='Fanduzi/DeltaScope' \
    DELTASCOPE_INSTALL_DIR="${CASE_DIR}/install" \
    DELTASCOPE_BINARIES="${binaries}" \
    DELTASCOPE_VERSION="${version}" \
    /bin/sh "${INSTALLER}" > "${CASE_DIR}/stdout" 2> "${CASE_DIR}/stderr"
  status=$?
  set -e
  CASE_STATUS="${status}"
}

expect_success_with_version() {
  local description="$1" version="$2"

  if [ "${CASE_STATUS}" -eq 0 ] && [ -f "${CASE_DIR}/install/deltascope" ] && grep -Fq "Version: ${version}" "${CASE_DIR}/stdout"; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

expect_success() {
  expect_success_with_version "$1" 'v1.2.3'
}

expect_failure_with_pin_hint() {
  local description="$1"

  if [ "${CASE_STATUS}" -ne 0 ] \
    && grep -Fq 'could not resolve a release version' "${CASE_DIR}/stderr" \
    && grep -Fq 'DELTASCOPE_VERSION=vX.Y.Z' "${CASE_DIR}/stderr" \
    && ! grep -Fq 'untrusted response body' "${CASE_DIR}/stderr"; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

expect_wget_fallback_hint() {
  local description="$1"

  if grep -Fq 'wget latest-release redirect fallback failed or is unsupported' "${CASE_DIR}/stderr" \
    && grep -Fq 'use curl or set DELTASCOPE_VERSION=vX.Y.Z' "${CASE_DIR}/stderr"; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

expect_discovery_calls() {
  local description="$1"
  shift
  local expected

  for expected in "$@"; do
    if ! grep -Fxq "${expected}" "${CASE_DIR}/calls.log"; then
      fail "${description}"
      return
    fi
  done
  pass "${description}"
}

expect_no_call() {
  local description="$1" forbidden="$2"

  if grep -Fxq "${forbidden}" "${CASE_DIR}/calls.log"; then
    fail "${description}"
  else
    pass "${description}"
  fi
}

expect_pinned_downloads() {
  local description="$1"

  if [ "$(grep -E '^(api|redirect|asset|platform-checksum|generic-checksum)$' "${CASE_DIR}/calls.log")" = $'asset\nplatform-checksum' ]; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

expect_checksum_rejection() {
  local description="$1" message="$2"

  if [ "${CASE_STATUS}" -ne 0 ] \
    && grep -Fq "${message}" "${CASE_DIR}/stderr" \
    && ! grep -Fxq 'extract' "${CASE_DIR}/calls.log" \
    && [ ! -e "${CASE_DIR}/install/deltascope" ]; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

expect_download_tag() {
  local description="$1" tag="$2"

  if grep -Fq "/releases/download/${tag}/" "${CASE_DIR}/calls.log"; then
    pass "${description}"
  else
    fail "${description}"
  fi
}

echo '=== test_install (hermetic) ==='

for client in curl wget; do
  run_case api-success "${client}" success failure ''
  expect_success "${client}: API success resolves and installs"
  expect_discovery_calls "${client}: API success avoids redirect" api asset
  expect_no_call "${client}: API success does not call redirect" redirect

  run_case redirect-success "${client}" failure success ''
  expect_success "${client}: API failure falls back to latest redirect"
  expect_discovery_calls "${client}: fallback visits API, redirect, and asset" api redirect asset

  run_case invalid-api "${client}" invalid success ''
  expect_success "${client}: invalid API tag falls back to latest redirect"
  expect_discovery_calls "${client}: invalid API tag visits redirect" api redirect asset

  for redirect_mode in invalid empty nonrelease failure; do
    run_case "redirect-${redirect_mode}" "${client}" failure "${redirect_mode}" ''
    expect_failure_with_pin_hint "${client}: ${redirect_mode} redirect is rejected safely"
    if [ "${client}" = 'wget' ] && [ "${redirect_mode}" = 'failure' ]; then
      expect_wget_fallback_hint "${client}: failed redirect gives supported-client guidance"
    fi
  done

  run_case pinned "${client}" failure failure v1.2.3
  expect_success "${client}: pinned install succeeds without discovery"
  expect_pinned_downloads "${client}: pinned install downloads the release archive and platform manifest"
  expect_download_tag "${client}: prefixed semver pin requests the v-prefixed tag" 'v1.2.3'

  run_case pinned-unprefixed "${client}" failure failure 0.510.3
  expect_success_with_version "${client}: unprefixed semver pin installs the v-prefixed release" 'v0.510.3'
  expect_pinned_downloads "${client}: unprefixed pin downloads the release archive and platform manifest"
  expect_download_tag "${client}: unprefixed semver pin requests the v-prefixed tag" 'v0.510.3'

  run_case pinned-prefixed-issue-tag "${client}" failure failure v0.510.3
  expect_success_with_version "${client}: v-prefixed semver pin stays on the v-prefixed release" 'v0.510.3'
  expect_download_tag "${client}: v-prefixed semver pin requests the v-prefixed tag" 'v0.510.3'

  run_case pinned-nonsemver "${client}" failure failure latest
  expect_success_with_version "${client}: non-semver pin is not rewritten" 'latest'
  expect_download_tag "${client}: non-semver pin keeps the original download tag" 'latest'

  run_case generic-checksum "${client}" failure failure v1.2.3 generic
  expect_success "${client}: release-wide checksum verifies when the platform manifest is unavailable"
  expect_discovery_calls "${client}: checksum fallback tries both manifests" platform-checksum generic-checksum

  run_case corrupted "${client}" failure failure v1.2.3 corrupted
  expect_checksum_rejection "${client}: corrupted archive is rejected before extraction" 'SHA-256 checksum mismatch'

  run_case missing-checksums "${client}" failure failure v1.2.3 missing
  expect_checksum_rejection "${client}: unavailable manifests are rejected before extraction" 'could not download release checksums'

  for checksum_mode in no-entry duplicate; do
    run_case "${checksum_mode}" "${client}" failure failure v1.2.3 "${checksum_mode}"
    expect_checksum_rejection "${client}: ${checksum_mode} is rejected before extraction" 'missing or invalid SHA-256 entry'
    expect_no_call "${client}: ${checksum_mode} does not trigger a checksum fallback" generic-checksum
  done
done

run_case interactive curl failure failure v1.2.3
if [ "${CASE_STATUS}" -eq 0 ] && [ -x "${CASE_DIR}/install/deltascope" ] && [ -x "${CASE_DIR}/install/deltascope-server" ] \
  && grep -Fxq 'Binaries: deltascope deltascope-server' "${CASE_DIR}/stdout" \
  && grep -Fq 'Select binaries to install:' "${CASE_DIR}/stderr" && ! grep -Fq 'Select binaries' "${CASE_DIR}/stdout"; then
  pass 'interactive menu stays on stderr and installs exactly the selected binaries'
else
  fail 'interactive menu stays on stderr and installs exactly the selected binaries'
fi

run_case missing-hash-tool curl failure failure v1.2.3 platform missing
expect_checksum_rejection 'missing SHA-256 tools fail before extraction' 'missing SHA-256 tool'

if command -v shasum >/dev/null; then
  run_case shasum curl failure failure v1.2.3 platform shasum
  expect_success 'shasum verifies when sha256sum is unavailable'
fi

run_case symlink-all curl failure failure v1.3.0 platform available symlink 'deltascope deltascope-server deltascope-mcp'
if [ "${CASE_STATUS}" -eq 0 ] \
  && [ -f "${CASE_DIR}/install/deltascope" ] && [ ! -L "${CASE_DIR}/install/deltascope" ] && [ -x "${CASE_DIR}/install/deltascope" ] \
  && [ -L "${CASE_DIR}/install/deltascope-server" ] && [ "$(readlink "${CASE_DIR}/install/deltascope-server")" = "deltascope" ] \
  && [ -L "${CASE_DIR}/install/deltascope-mcp" ] && [ "$(readlink "${CASE_DIR}/install/deltascope-mcp")" = "deltascope" ] \
  && [ "$("${CASE_DIR}/install/deltascope")" = "invoked:deltascope" ] \
  && [ "$("${CASE_DIR}/install/deltascope-server")" = "invoked:deltascope-server" ] \
  && [ "$("${CASE_DIR}/install/deltascope-mcp")" = "invoked:deltascope-mcp" ]; then
  pass 'symlink archive full install deduplicates aliases as relative symlinks to deltascope'
else
  fail 'symlink archive full install deduplicates aliases as relative symlinks to deltascope'
fi

run_case symlink-reversed curl failure failure v1.3.0 platform available symlink 'deltascope-mcp deltascope'
if [ "${CASE_STATUS}" -eq 0 ] \
  && [ -f "${CASE_DIR}/install/deltascope" ] && [ ! -L "${CASE_DIR}/install/deltascope" ] \
  && [ -L "${CASE_DIR}/install/deltascope-mcp" ] && [ "$(readlink "${CASE_DIR}/install/deltascope-mcp")" = "deltascope" ] \
  && [ "$("${CASE_DIR}/install/deltascope-mcp")" = "invoked:deltascope-mcp" ]; then
  pass 'symlink archive reversed binary order still installs valid relative symlink'
else
  fail 'symlink archive reversed binary order still installs valid relative symlink'
fi

run_case symlink-mcp-only curl failure failure v1.3.0 platform available symlink 'deltascope-mcp'
if [ "${CASE_STATUS}" -eq 0 ] \
  && [ ! -e "${CASE_DIR}/install/deltascope" ] \
  && [ -f "${CASE_DIR}/install/deltascope-mcp" ] && [ ! -L "${CASE_DIR}/install/deltascope-mcp" ] && [ -x "${CASE_DIR}/install/deltascope-mcp" ] \
  && [ "$("${CASE_DIR}/install/deltascope-mcp")" = "invoked:deltascope-mcp" ]; then
  pass 'symlink archive single-binary deltascope-mcp install dereferences into standalone executable'
else
  fail 'symlink archive single-binary deltascope-mcp install dereferences into standalone executable'
fi

run_case symlink-subset-no-cli curl failure failure v1.3.0 platform available symlink 'deltascope-server deltascope-mcp'
if [ "${CASE_STATUS}" -eq 0 ] \
  && [ ! -e "${CASE_DIR}/install/deltascope" ] \
  && [ -f "${CASE_DIR}/install/deltascope-server" ] && [ ! -L "${CASE_DIR}/install/deltascope-server" ] \
  && [ -f "${CASE_DIR}/install/deltascope-mcp" ] && [ ! -L "${CASE_DIR}/install/deltascope-mcp" ] \
  && [ "$("${CASE_DIR}/install/deltascope-server")" = "invoked:deltascope-server" ] \
  && [ "$("${CASE_DIR}/install/deltascope-mcp")" = "invoked:deltascope-mcp" ]; then
  pass 'symlink archive multi-binary subset without deltascope dereferences all aliases'
else
  fail 'symlink archive multi-binary subset without deltascope dereferences all aliases'
fi

run_case interactive-symlink curl failure failure v1.3.0 platform available symlink '' 3
if [ "${CASE_STATUS}" -eq 0 ] \
  && [ -f "${CASE_DIR}/install/deltascope" ] && [ ! -L "${CASE_DIR}/install/deltascope" ] \
  && [ -L "${CASE_DIR}/install/deltascope-server" ] && [ "$(readlink "${CASE_DIR}/install/deltascope-server")" = "deltascope" ] \
  && [ -L "${CASE_DIR}/install/deltascope-mcp" ] && [ "$(readlink "${CASE_DIR}/install/deltascope-mcp")" = "deltascope" ]; then
  pass 'interactive menu option 3 installs deduplicated symlinks from symlink archive'
else
  fail 'interactive menu option 3 installs deduplicated symlinks from symlink archive'
fi

run_case symlink-bad-target curl failure failure v1.3.0 platform available bad-symlink 'deltascope deltascope-mcp'
if [ "${CASE_STATUS}" -ne 0 ] \
  && grep -Fq 'unexpected symlink target' "${CASE_DIR}/stderr" \
  && [ ! -e "${CASE_DIR}/install/deltascope" ] \
  && [ ! -e "${CASE_DIR}/install/deltascope-mcp" ]; then
  pass 'symlink archive with unexpected symlink target is rejected before install'
else
  fail 'symlink archive with unexpected symlink target is rejected before install'
fi

run_case symlink-chained-subset curl failure failure v1.3.0 platform available chained-symlink 'deltascope-mcp'
if [ "${CASE_STATUS}" -ne 0 ] \
  && grep -Fq 'archive entry deltascope must be a regular file, not a symlink' "${CASE_DIR}/stderr" \
  && [ ! -e "${CASE_DIR}/install/deltascope" ] \
  && [ ! -e "${CASE_DIR}/install/deltascope-mcp" ]; then
  pass 'chained symlink archive on standalone deltascope-mcp subset is rejected fail-closed'
else
  fail 'chained symlink archive on standalone deltascope-mcp subset is rejected fail-closed'
fi

run_case symlink-chained-full curl failure failure v1.3.0 platform available chained-symlink 'deltascope deltascope-mcp'
if [ "${CASE_STATUS}" -ne 0 ] \
  && grep -Fq 'archive entry deltascope must be a regular file, not a symlink' "${CASE_DIR}/stderr" \
  && [ ! -e "${CASE_DIR}/install/deltascope" ] \
  && [ ! -e "${CASE_DIR}/install/deltascope-mcp" ]; then
  pass 'chained symlink archive on full install is rejected fail-closed'
else
  fail 'chained symlink archive on full install is rejected fail-closed'
fi

run_case missing-readlink curl failure failure v1.3.0 platform available symlink 'deltascope-mcp'
if [ "${CASE_STATUS}" -ne 0 ] \
  && grep -Fq 'missing required command: readlink' "${CASE_DIR}/stderr" \
  && ! grep -Fxq 'extract' "${CASE_DIR}/calls.log" \
  && [ ! -e "${CASE_DIR}/install/deltascope-mcp" ]; then
  pass 'missing readlink fails closed before download or extraction'
else
  fail 'missing readlink fails closed before download or extraction'
fi

printf '\nResults: %d passed, %d failed\n' "${PASSED}" "${FAILED}"
[ "${FAILED}" -eq 0 ] && echo 'All tests passed.' || exit 1

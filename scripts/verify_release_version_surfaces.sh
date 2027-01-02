#!/usr/bin/env bash
set -euo pipefail

VERSION="${VERSION:-}"

fail() {
  printf '[release-version-surfaces][FAIL] %s\n' "$*" >&2
  exit 1
}

require_version() {
  [[ -n "${VERSION}" ]] || fail "VERSION is required"
  [[ "${VERSION}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "VERSION must look like vX.Y.Z: ${VERSION}"
}

require_grep_literal() {
  local needle="$1"
  local file="$2"
  grep -Fq "${needle}" "${file}" || fail "${file} missing literal: ${needle}"
}

require_grep_regex() {
  local pattern="$1"
  local file="$2"
  grep -Eq "${pattern}" "${file}" || fail "${file} missing pattern: ${pattern}"
}

version_i18n_key() {
  local version="$1"
  printf 'v%s' "${version#v}" | tr -d '.'
}

recent_release_versions() {
  grep -Eo '\[v[0-9]+\.[0-9]+\.[0-9]+\]' docs/releases/README.md \
    | tr -d '[]' \
    | awk '!seen[$0]++'
}

require_landing_current_surfaces() {
  local file="docs/landing/index.html"

  # DOM checks — static HTML surfaces
  require_grep_literal "<span class=\"tag tag-new\" data-i18n=\"hero.badge\">${VERSION}" "${file}"
  require_grep_literal "<div class=\"release-version\">${VERSION}</div>" "${file}"
  require_grep_literal "data-i18n=\"footer.links.latest\"" "${file}"
  require_grep_literal "Release Notes ${VERSION}" "${file}"
  require_grep_literal "release-notes-${VERSION}.md" "${file}"
  require_grep_literal "release-notes-${VERSION}.zh-CN.md" "${file}"

  # JS i18n checks — badge and footer latest
  require_grep_literal "badge: '${VERSION}" "${file}"
  require_grep_literal "footer: {" "${file}"
  require_grep_literal "latest: 'Release Notes ${VERSION}'" "${file}"
  require_grep_literal "latest: '${VERSION} 发布说明'" "${file}"

  # Current-release i18n text must exist. Historical release cards may mention older versions.
  require_grep_regex "currentTitle: '([^']+)'" "${file}"
  require_grep_regex "brand: '([^']|\\\\')*${VERSION}" "${file}"
}

require_landing_recent_release_cards() {
  local file="docs/landing/index.html"
  local versions=()
  local cards=()

  mapfile -t versions < <(recent_release_versions)
  [[ "${#versions[@]}" -ge 4 ]] || fail "docs/releases/README.md must list current release plus at least 3 historical releases"
  [[ "${versions[0]}" == "${VERSION}" ]] || fail "docs/releases/README.md first release ${versions[0]} != ${VERSION}"

  mapfile -t cards < <(
    grep -Eo '<div class="release-card-version">v[0-9]+\.[0-9]+\.[0-9]+</div>' "${file}" \
      | sed -E 's#.*>(v[0-9]+\.[0-9]+\.[0-9]+)<.*#\1#'
  )
  [[ "${#cards[@]}" -eq 3 ]] || fail "${file} must render exactly 3 recent release cards, found ${#cards[@]}"

  local i expected key
  for i in 0 1 2; do
    expected="${versions[$((i + 1))]}"
    key="$(version_i18n_key "${expected}")"
    [[ "${cards[$i]}" == "${expected}" ]] || fail "${file} release card $((i + 1)) is ${cards[$i]}, expected ${expected}"

    require_grep_literal "data-i18n=\"releases.labels.${key}\"" "${file}"
    require_grep_literal "data-i18n=\"releases.items.${key}\"" "${file}"
    require_grep_literal "data-i18n=\"releases.links.${key}\"" "${file}"
    require_grep_literal "release-notes-${expected}.md" "${file}"
    require_grep_literal "release-notes-${expected}.zh-CN.md" "${file}"
    require_grep_regex "${key}: '([^']|\\\\')*${expected}" "${file}"
  done
}

main() {
  require_version

  local raw_version="${VERSION#v}"
  local en_notes="docs/releases/release-notes-${VERSION}.md"
  local zh_notes="docs/releases/release-notes-${VERSION}.zh-CN.md"

  [[ -f "${en_notes}" ]] || fail "missing English release notes: ${en_notes}"
  [[ -f "${zh_notes}" ]] || fail "missing Chinese release notes: ${zh_notes}"

  require_grep_literal "# DeltaScope ${VERSION} Release Notes" "${en_notes}"
  require_grep_literal "# DeltaScope ${VERSION} 发行说明" "${zh_notes}"

  require_grep_literal "DefaultVersion = \"${VERSION}\"" "pkg/deltascope/version.go"
  require_grep_literal "DefaultVersion\` is \`${VERSION}" "pkg/deltascope/README.md"

  local npm_version registry_name registry_version registry_package_version registry_description_length
  npm_version="$(node -p 'require("./packages/deltascope-mcp/package.json").version')"
  [[ "${npm_version}" == "${raw_version}" ]] || fail "npm package version ${npm_version} != ${raw_version}"

  registry_name="$(node -p 'require("./server.json").name')"
  registry_version="$(node -p 'require("./server.json").version')"
  registry_package_version="$(node -p 'require("./server.json").packages[0].version')"
  registry_description_length="$(node -e 'const d = require("./server.json").description; console.log(typeof d === "string" && d.trim().length > 0 ? Array.from(d).length : 0)')"
  [[ "${registry_name}" == "io.github.Fanduzi/deltascope" ]] || fail "server.json name ${registry_name} != io.github.Fanduzi/deltascope"
  [[ "$(node -p 'require("./packages/deltascope-mcp/package.json").mcpName')" == "${registry_name}" ]] || fail "npm mcpName does not match server.json name"
  [[ "${registry_version}" == "${raw_version}" ]] || fail "server.json version ${registry_version} != ${raw_version}"
  [[ "${registry_package_version}" == "${raw_version}" ]] || fail "server.json package version ${registry_package_version} != ${raw_version}"
  [[ "${registry_description_length}" -ge 1 && "${registry_description_length}" -le 100 ]] || fail "server.json description length ${registry_description_length} must be between 1 and 100"

  require_grep_literal "https://raw.githubusercontent.com/Fanduzi/DeltaScope/${VERSION}/install.sh" "README.md"
  require_grep_literal "DELTASCOPE_VERSION=${VERSION} sh" "README.md"
  require_grep_literal "https://raw.githubusercontent.com/Fanduzi/DeltaScope/${VERSION}/install.sh" "README_ZH.md"
  require_grep_literal "DELTASCOPE_VERSION=${VERSION} sh" "README_ZH.md"

  require_grep_literal "release-notes-${VERSION}.md" "docs/releases/README.md"
  require_grep_literal "release-notes-${VERSION}.zh-CN.md" "docs/releases/README.md"

  require_landing_current_surfaces
  require_landing_recent_release_cards
}

main "$@"

# DeltaScope v1.2.1 Release Notes

Release date: 2026-12-26

DeltaScope v1.2.1 hardens real-world MySQL/TiDB migration auditing and release packaging based on production CI dogfooding: it expands deterministic built-in function recognition in generated columns, removes false-positive syntactic blanket blockers on restated MySQL/TiDB `MODIFY`/`CHANGE COLUMN` clauses in the `standard` and `safety` presets, adds offline-coverage clarity to GitHub Actions PR comments, and updates the rendered Homebrew Cask for Homebrew 7.0.22+ cross-platform tap validation.

## Deterministic MySQL/TiDB generated-column built-ins

- Expanded `recognizedExpressionFunctions` in the MySQL/TiDB expression extractor to recognize common locale- and timezone-independent pure scalar built-ins allowed in generated columns (`if`, `nullif`, `concat_ws`, `lpad`, `rpad`, `left`, `right`, `substring`, `substr`, `substring_index`, `trim`, `ltrim`, `rtrim`, `length`, `char_length`, `character_length`, `octet_length`, `replace`, `reverse`, `to_base64`, `from_base64`, `ceil`, `ceiling`, `floor`, `round`, `sign`, `greatest`, `least`, and pure `json_*` inspectors alongside existing `coalesce`, `ifnull`, `concat`, `hex`, `unhex`, `sha2`, `abs`, and JSON constructors).
- Partial-unique stored generated columns using expressions such as `IF(..., CONCAT(..., UNHEX(LPAD(HEX(...), 16, '0'))), NULL)` now audit with complete expression coverage instead of emitting `unknown_function` gaps, while all 23 non-deterministic built-ins remain rejected as blockers (including inside `IF(...)`) and unrecognized or schema-qualified callees remain fail-closed.

## `standard` and `safety` preset refinement and PR comment clarity

- Moved syntactic MySQL/TiDB `MODIFY`/`CHANGE COLUMN` blanket bans (`ddl.alter.modify_column.explicit_default_change.forbid`, `ddl.alter.change_column.explicit_default_change.forbid`, and `ddl.alter.change_column.explicit_nullability_change.forbid`) to `strict` (`policy.Default()`) only. Under `standard` and `safety`, restating an unchanged `NOT NULL DEFAULT ''` for collation or comment changes no longer triggers false blockers, while genuine default and nullability transitions remain blocked by `ddl.alter.{modify,change}_column.compatibility.require` and metadata-aware `ddl.alter.modify_column.explicit_nullability_change.forbid`, and PostgreSQL single-purpose `SET`/`DROP DEFAULT` and `SET`/`DROP NOT NULL` rules remain enabled.
- Disabled pure-notice `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory` in `safety` (kept enabled in `standard` and `strict`) and corrected bilingual configuration reference notes for the three syntactic rules.
- Updated `action.yml` PR comments to append a concise explanatory note whenever any audited file reports offline `Coverage: unverified` (`Verdict: review`), and updated `scripts/render_homebrew_cask.sh` to emit `depends_on macos: :monterey` and the four-dialect ClickHouse-inclusive description.

[ControlHub dogfooding hardening decision](../decisions/2026-12-26-controlhub-dogfooding-builtins-presets-pr-comment.md)

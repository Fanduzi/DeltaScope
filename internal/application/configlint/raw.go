package configlint

import (
	"bytes"
	"errors"
	"io"

	"go.yaml.in/yaml/v3"
)

// rawConfigFile mirrors the on-disk YAML closely enough to detect which fields a
// user wrote explicitly. Pointers distinguish "absent" from "empty/zero" so the
// warning layer can report omission rather than a deliberate empty value. This
// shape intentionally matches internal/application/configstatus so the two stay
// in lockstep; see the package README for the deferred consolidation note.
type rawConfigFile struct {
	Preset            string                      `yaml:"preset"`
	InlineSuppression *rawInlineSuppressionConfig `yaml:"inline_suppression"`
	Rules             map[string]rawRuleConfig    `yaml:"rules"`
	Overrides         map[string]rawRuleConfig    `yaml:"overrides"`
}

type rawInlineSuppressionConfig struct {
	Enabled      *bool `yaml:"enabled"`
	AllowBlocker *bool `yaml:"allow_blocker"`
}

type rawRuleConfig struct {
	Enabled *bool          `yaml:"enabled"`
	Level   *string        `yaml:"level"`
	Params  map[string]any `yaml:"params"`
}

// parseRaw unmarshals config bytes into a rawConfigFile, failing closed on
// unknown top-level and rule/override keys. Nil maps are normalized to empty
// maps so callers can range over them safely.
func parseRaw(content []byte) (rawConfigFile, error) {
	var raw rawConfigFile
	if len(bytes.TrimSpace(content)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(content))
		dec.KnownFields(true)
		if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
			return rawConfigFile{}, err
		}
	}
	if raw.Rules == nil {
		raw.Rules = map[string]rawRuleConfig{}
	}
	if raw.Overrides == nil {
		raw.Overrides = map[string]rawRuleConfig{}
	}
	return raw, nil
}

// Package viperconfig loads YAML policy files with strict schema validation.
package viperconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"go.yaml.in/yaml/v3"
)

type fileConfig struct {
	Preset            string                        `yaml:"preset"`
	InlineSuppression *inlineSuppressionConfig      `yaml:"inline_suppression"`
	Rules             map[string]policy.RulePolicy  `yaml:"rules"`
	Overrides         map[string]overrideRuleConfig `yaml:"overrides"`
}

type inlineSuppressionConfig struct {
	Enabled      *bool `yaml:"enabled"`
	AllowBlocker *bool `yaml:"allow_blocker"`
}

type overrideRuleConfig struct {
	Enabled *bool          `yaml:"enabled"`
	Level   *string        `yaml:"level"`
	Params  map[string]any `yaml:"params"`
}

// LoadPolicy returns the default policy or applies file-based overrides when a YAML path is provided.
func LoadPolicy(path string) (policy.Policy, error) {
	return LoadPolicyWithPreset(path, "")
}

// LoadPolicyWithPreset resolves the effective policy from an optional built-in preset
// and an optional YAML config file supporting `preset:`, incremental `overrides:`, and
// whole-rule `rules:` replacement.
func LoadPolicyWithPreset(path string, preset string) (policy.Policy, error) {
	requestedPreset, err := policy.ParsePreset(preset)
	if err != nil {
		return policy.Policy{}, err
	}
	if path == "" {
		return policy.ForPreset(requestedPreset)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return policy.Policy{}, fmt.Errorf("read policy config %q: %w", path, err)
	}

	return LoadPolicyBytesWithPreset(content, string(requestedPreset))
}

// LoadPolicyBytesWithPreset resolves the effective policy from YAML bytes and an
// optional built-in preset. Callers that already read a config file from disk can
// pass those bytes directly to avoid reading the file twice.
func LoadPolicyBytesWithPreset(content []byte, preset string) (policy.Policy, error) {
	requestedPreset, err := policy.ParsePreset(preset)
	if err != nil {
		return policy.Policy{}, err
	}

	var raw fileConfig
	if len(bytes.TrimSpace(content)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(content))
		dec.KnownFields(true)
		if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
			return policy.Policy{}, fmt.Errorf("unmarshal policy config: %w", err)
		}
	}

	filePreset, err := policy.ParsePreset(raw.Preset)
	if err != nil {
		return policy.Policy{}, err
	}
	if requestedPreset != "" && filePreset != "" && requestedPreset != filePreset {
		return policy.Policy{}, fmt.Errorf("%w: requested preset %q conflicts with config file preset %q", policy.ErrPresetConflict, requestedPreset, filePreset)
	}

	effectivePreset := requestedPreset
	if effectivePreset == "" {
		effectivePreset = filePreset
	}
	if effectivePreset == "" {
		effectivePreset = policy.PresetStrict
	}

	if err := policy.CheckRuleOverrideOverlap(raw.Rules, raw.Overrides); err != nil {
		return policy.Policy{}, err
	}

	cfg, err := policy.ForPreset(effectivePreset)
	if err != nil {
		return policy.Policy{}, err
	}

	if raw.InlineSuppression != nil {
		if raw.InlineSuppression.Enabled != nil {
			cfg.InlineSuppression.Enabled = *raw.InlineSuppression.Enabled
		}
		if raw.InlineSuppression.AllowBlocker != nil {
			cfg.InlineSuppression.AllowBlocker = *raw.InlineSuppression.AllowBlocker
		}
	}

	// Legacy `rules:` keeps exact whole-rule replacement semantics while failing
	// closed on unrecognized non-empty levels.
	for _, ruleID := range sortedMapKeys(raw.Rules) {
		ruleCfg := raw.Rules[ruleID]
		if ruleCfg.Level != "" && !isValidRuleLevel(ruleCfg.Level) {
			return policy.Policy{}, fmt.Errorf("invalid level %q for rule %q", ruleCfg.Level, ruleID)
		}
		cfg.Rules[ruleID] = ruleCfg
	}

	// `overrides:` validates rule ID, level, and params strictly, then merges only
	// explicitly present fields onto the base rule policy.
	for _, ruleID := range sortedMapKeys(raw.Overrides) {
		override := raw.Overrides[ruleID]
		base, ok := baseRulePolicy(cfg, ruleID)
		if !ok {
			return policy.Policy{}, fmt.Errorf("unknown rule %q", ruleID)
		}
		if override.Level != nil {
			level := rule.Level(*override.Level)
			if !isValidRuleLevel(level) {
				return policy.Policy{}, fmt.Errorf("invalid level %q for rule %q", *override.Level, ruleID)
			}
			base.Level = level
		}
		if err := policy.ValidateRuleParams(ruleID, override.Params, base.Params); err != nil {
			return policy.Policy{}, err
		}
		if override.Enabled != nil {
			base.Enabled = *override.Enabled
		}
		if len(override.Params) > 0 {
			merged := policy.CloneParams(base.Params)
			for key, val := range override.Params {
				merged[key] = val
			}
			base.Params = merged
		}
		cfg.Rules[ruleID] = base
	}

	return cfg, nil
}

func isValidRuleLevel(level rule.Level) bool {
	return level == rule.LevelBlocker || level == rule.LevelWarning || level == rule.LevelNotice
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func baseRulePolicy(cfg policy.Policy, ruleID string) (policy.RulePolicy, bool) {
	if base, ok := cfg.Rules[ruleID]; ok {
		base.Params = policy.CloneParams(base.Params)
		return base, true
	}
	if entry, ok := catalog.Lookup(ruleID); ok {
		return policy.RulePolicy{
			Enabled: entry.DefaultEnabled,
			Level:   entry.DefaultLevel,
			Params:  policy.CloneParams(entry.DefaultParams),
		}, true
	}
	return policy.RulePolicy{}, false
}

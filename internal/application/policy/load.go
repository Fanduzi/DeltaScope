// Package policy loads audit policy for application use cases.
package policy

import (
	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	viperconfig "github.com/Fanduzi/DeltaScope/internal/infrastructure/config/viper"
)

var (
	// ErrInvalidPreset indicates an unsupported built-in policy preset name.
	ErrInvalidPreset = domainpolicy.ErrInvalidPreset
	// ErrPresetConflict indicates a requested preset conflicts with the config file preset.
	ErrPresetConflict = domainpolicy.ErrPresetConflict
)

// LoadOptions configures policy loading from an optional config file and preset.
type LoadOptions struct {
	Path   string
	Preset string
}

// Load returns the effective policy using defaults plus any optional file override.
func Load(path string) (domainpolicy.Policy, error) {
	return LoadWithOptions(LoadOptions{Path: path})
}

// LoadWithOptions returns the effective policy resolved from an optional preset and config file.
func LoadWithOptions(opts LoadOptions) (domainpolicy.Policy, error) {
	return viperconfig.LoadPolicyWithPreset(opts.Path, opts.Preset)
}

// LoadBytesWithOptions returns the effective policy resolved from YAML bytes and an optional preset.
func LoadBytesWithOptions(content []byte, preset string) (domainpolicy.Policy, error) {
	return viperconfig.LoadPolicyBytesWithPreset(content, preset)
}

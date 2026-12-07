// Package policy loads audit policy for application use cases.
package policy

import (
	"context"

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

type loadedPolicyKey struct{}

type loadedPolicy struct {
	options LoadOptions
	policy  domainpolicy.Policy
}

// WithLoadedPolicy carries a validated policy to the audit using the same options.
func WithLoadedPolicy(ctx context.Context, opts LoadOptions, policy domainpolicy.Policy) context.Context {
	return context.WithValue(ctx, loadedPolicyKey{}, loadedPolicy{options: opts, policy: policy})
}

// LoadForAudit reuses a policy validated during request preflight when the options match.
func LoadForAudit(ctx context.Context, opts LoadOptions) (domainpolicy.Policy, error) {
	if loaded, ok := ctx.Value(loadedPolicyKey{}).(loadedPolicy); ok && loaded.options == opts {
		return loaded.policy, nil
	}
	return LoadWithOptions(opts)
}

// LoadBytesWithOptions returns the effective policy resolved from YAML bytes and an optional preset.
func LoadBytesWithOptions(content []byte, preset string) (domainpolicy.Policy, error) {
	return viperconfig.LoadPolicyBytesWithPreset(content, preset)
}

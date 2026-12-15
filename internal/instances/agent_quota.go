package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const agentQuotaSettingKey = "global.agentQuota"

// AgentQuotaSettings sets a fleet-wide default and optional owner-specific
// limits. A nil limit means unlimited; a nil override explicitly clears the
// default for that owner.
type AgentQuotaSettings struct {
	DefaultLimit *int            `json:"defaultLimit"`
	Overrides    map[string]*int `json:"overrides"`
}

func validateAgentQuotaSettings(value AgentQuotaSettings) error {
	check := func(label string, limit *int) error {
		if limit != nil && (*limit < 0 || *limit > 10000) {
			return fmt.Errorf("%s must be between 0 and 10000", label)
		}
		return nil
	}
	if err := check("defaultLimit", value.DefaultLimit); err != nil {
		return err
	}
	seen := map[string]bool{}
	for subject, limit := range value.Overrides {
		normalized := strings.TrimSpace(subject)
		if normalized == "" {
			return fmt.Errorf("override subject must not be empty")
		}
		if normalized != subject {
			return fmt.Errorf("override subject must not have surrounding whitespace")
		}
		if seen[normalized] {
			return fmt.Errorf("duplicate override subject %q", normalized)
		}
		seen[normalized] = true
		if err := check("override for "+subject, limit); err != nil {
			return err
		}
	}
	return nil
}

func (s *AgentSettingsStore) GetAgentQuotaSettings(ctx context.Context) (AgentQuotaSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return AgentQuotaSettings{}, err
	}
	value := AgentQuotaSettings{Overrides: map[string]*int{}}
	if raw := data[agentQuotaSettingKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			return AgentQuotaSettings{}, fmt.Errorf("decoding agent quota settings: %w", err)
		}
	}
	if value.Overrides == nil {
		value.Overrides = map[string]*int{}
	}
	if err := validateAgentQuotaSettings(value); err != nil {
		return AgentQuotaSettings{}, fmt.Errorf("invalid stored agent quota settings: %w", err)
	}
	return value, nil
}

func (s *AgentSettingsStore) SetAgentQuotaSettings(ctx context.Context, value AgentQuotaSettings) error {
	if err := validateAgentQuotaSettings(value); err != nil {
		return err
	}
	if value.Overrides == nil {
		value.Overrides = map[string]*int{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.setJSONKey(ctx, agentQuotaSettingKey, string(raw))
}

// EffectiveAgentQuota returns nil for unlimited, otherwise the configured
// limit for subject. An explicit null override clears the default.
func (s *AgentSettingsStore) EffectiveAgentQuota(ctx context.Context, subject string) (*int, error) {
	settings, err := s.GetAgentQuotaSettings(ctx)
	if err != nil {
		return nil, err
	}
	if limit, ok := settings.Overrides[EffectiveOwner(subject)]; ok {
		return limit, nil
	}
	return settings.DefaultLimit, nil
}

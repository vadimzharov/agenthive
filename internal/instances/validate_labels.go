package instances

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const maxCustomPodLabels = 20

var reservedPodLabelDomains = []string{
	"agenthive.io",
	"tag.agenthive.io",
	"kubernetes.io",
	"k8s.io",
}

var reservedPodLabelNames = map[string]struct{}{
	"app":                      {},
	"job-name":                 {},
	"controller-uid":           {},
	"controller-revision-hash": {},
}

// validateCustomPodLabels checks user-provided pod label keys and values.
func validateCustomPodLabels(labels map[string]string) error {
	if len(labels) > maxCustomPodLabels {
		return fmt.Errorf("labels has %d entries (maximum %d)", len(labels), maxCustomPodLabels)
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := labels[key]
		if _, reserved := reservedPodLabelNames[key]; reserved {
			return fmt.Errorf("label key %q is reserved by Kubernetes or AgentHive", key)
		}
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return fmt.Errorf("label key %q is invalid: %s", key, quoteComma(errs))
		}
		if prefix, _, qualified := strings.Cut(key, "/"); qualified {
			for _, domain := range reservedPodLabelDomains {
				if prefix == domain || strings.HasSuffix(prefix, "."+domain) {
					return fmt.Errorf("label key %q uses reserved domain %q", key, domain)
				}
			}
		}
		if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
			return fmt.Errorf("label key %q has invalid value: %s", key, quoteComma(errs))
		}
	}
	return nil
}

func (p *Provisioner) validateCreateCustomPodLabels(ctx context.Context, labels map[string]string) error {
	allowed, err := p.agentSettings.GetAllowCustomPodLabels(ctx)
	if err != nil {
		return err
	}
	if !allowed && len(labels) > 0 {
		return fmt.Errorf("labels are not allowed (disabled in Settings)")
	}
	return validateCustomPodLabels(labels)
}

func (p *Provisioner) validateUpdateCustomPodLabels(ctx context.Context, labels *map[string]string) error {
	if labels == nil {
		return nil
	}
	allowed, err := p.agentSettings.GetAllowCustomPodLabels(ctx)
	if err != nil {
		return err
	}
	if !allowed && len(*labels) > 0 {
		return fmt.Errorf("labels are not allowed (disabled in Settings)")
	}
	return validateCustomPodLabels(*labels)
}

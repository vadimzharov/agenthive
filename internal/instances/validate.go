package instances

import (
	"fmt"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ValidateName checks an instance name's shape. Since issue #110 a name is
// no longer a namespace or Helm release name (see StoredSpec.ID/
// Namespace), so there are no reserved namespace names to protect -- but
// it still appears in API paths, ConfigMap names and label values, so it
// stays a DNS-1123 label.
func ValidateName(name string) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid instance name %q: %s", name, strings.Join(errs, "; "))
	}
	return nil
}

// ValidateVolumeRetentionPolicy checks that policy is one of the allowed
// values. Empty string ("") is normalized to "delete" and accepted.
func ValidateVolumeRetentionPolicy(policy string) error {
	switch policy {
	case "", "delete", "retain":
		return nil
	}
	return fmt.Errorf("volumeRetentionPolicy must be \"delete\" or \"retain\", got %q", policy)
}

// normalizeRetention maps empty string to "delete" (the default).
func normalizeRetention(policy string) string {
	if policy == "" {
		return "delete"
	}
	return policy
}

// createQuantityFields and updateQuantityFields list the request fields
// that must be Kubernetes quantities (#233), keyed by their JSON names so
// the error names the field the client sent. An update falls back to the
// stored value for a field it doesn't set.
func createQuantityFields(req CreateRequest) map[string]string {
	return map[string]string{
		"storageConfigSize":      req.StorageConfigSize,
		"storageDataSize":        req.StorageDataSize,
		"storageWorkspaceSize":   req.StorageWorkspaceSize,
		"storageHomeSize":        req.StorageHomeSize,
		"resourceRequestsCpu":    req.ResourceRequestsCPU,
		"resourceRequestsMemory": req.ResourceRequestsMemory,
		"resourceLimitsMemory":   req.ResourceLimitsMemory,
		"resourceLimitsCpu":      req.ResourceLimitsCPU,
	}
}

func updateQuantityFields(req UpdateRequest, existing *StoredSpec) map[string]string {
	return map[string]string{
		"storageConfigSize":      firstNonEmpty(req.StorageConfigSize, existing.StorageConfigSize),
		"storageDataSize":        firstNonEmpty(req.StorageDataSize, existing.StorageDataSize),
		"storageWorkspaceSize":   firstNonEmpty(req.StorageWorkspaceSize, existing.StorageWorkspaceSize),
		"storageHomeSize":        updateHomeSizeField(req.StorageHomeSize, existing.StorageHomeSize),
		"resourceRequestsCpu":    updateResourceField(req.ResourceRequestsCPU, existing.ResourceRequestsCPU, req.resourceRequestsCPUPresent),
		"resourceRequestsMemory": updateResourceField(req.ResourceRequestsMemory, existing.ResourceRequestsMemory, req.resourceRequestsMemoryPresent),
		"resourceLimitsMemory":   updateResourceField(req.ResourceLimitsMemory, existing.ResourceLimitsMemory, req.resourceLimitsMemoryPresent),
		"resourceLimitsCpu":      updateResourceField(req.ResourceLimitsCPU, existing.ResourceLimitsCPU, req.resourceLimitsCPUPresent),
	}
}

func updateHomeSizeField(requested *string, existing string) string {
	if requested == nil {
		return existing
	}
	return *requested
}

func validateStorageSizeUpdate(req UpdateRequest, existing *StoredSpec) error {
	for _, field := range []struct{ name, value, current string }{
		{"storageConfigSize", req.StorageConfigSize, existing.StorageConfigSize},
		{"storageDataSize", req.StorageDataSize, existing.StorageDataSize},
		{"storageWorkspaceSize", req.StorageWorkspaceSize, existing.StorageWorkspaceSize},
	} {
		if field.value != "" {
			proposed, err := resource.ParseQuantity(field.value)
			if err != nil {
				continue
			} // validateQuantities reports the field-specific parse error first.
			current, err := resource.ParseQuantity(field.current)
			if err == nil && proposed.Cmp(current) != 0 {
				return fmt.Errorf("%s cannot be changed on an existing instance; volumes can't be resized from AgentHive yet", field.name)
			}
		}
	}
	return nil
}

func ValidateStorageDefaults(value StorageDefaults) error {
	return validateQuantities(map[string]string{
		"storageConfigSize":      value.StorageConfigSize,
		"storageDataSize":        value.StorageDataSize,
		"storageWorkspaceSize":   value.StorageWorkspaceSize,
		"temporaryWorkspaceSize": value.TemporaryWorkspaceSize,
		"storageHomeSize":        value.StorageHomeSize,
	}, "storageConfigSize", "storageDataSize", "storageWorkspaceSize")
}

// validateQuantities checks fields in name order, so the error for a
// request with several bad values is always the same one.
func validateQuantities(fields map[string]string, requiredFields ...string) error {
	required := make(map[string]bool, len(requiredFields))
	for _, field := range requiredFields {
		required[field] = true
	}
	names := make([]string, 0, len(fields))
	for field := range fields {
		names = append(names, field)
	}
	sort.Strings(names)
	for _, field := range names {
		value := fields[field]
		if value == "" && !required[field] {
			continue
		}
		quantity, err := resource.ParseQuantity(value)
		if err != nil {
			return fmt.Errorf("%s %q: must be a Kubernetes quantity like 5Gi", field, value)
		}
		if quantity.Sign() <= 0 {
			return fmt.Errorf("%s %q: must be greater than zero", field, value)
		}
	}
	return nil
}

func validateMemoryRequestLimit(request, limit string) error {
	if request == "" || limit == "" {
		return nil
	}
	requestQuantity, err := resource.ParseQuantity(request)
	if err != nil {
		return nil
	} // validateQuantities reports the more specific parse error.
	limitQuantity, err := resource.ParseQuantity(limit)
	if err != nil {
		return nil
	}
	if requestQuantity.Cmp(limitQuantity) > 0 {
		return fmt.Errorf("resourceRequestsMemory must be less than or equal to resourceLimitsMemory")
	}
	return nil
}

// ValidateWorkspaceVolume checks that workspaceVolume is one of the allowed
// values. Empty string ("") is the default (persistent) and accepted.
func ValidateWorkspaceVolume(workspaceVolume string) error {
	switch workspaceVolume {
	case "", "persistent", "ephemeral":
		return nil
	}
	return fmt.Errorf("workspaceVolume must be \"persistent\" or \"ephemeral\", got %q", workspaceVolume)
}

// ValidateWorkspaceVolumeTaskMode rejects workspaceVolume != "" when mode
// is not "task".
func ValidateWorkspaceVolumeTaskMode(workspaceVolume, mode string) error {
	if workspaceVolume != "" && firstNonEmpty(mode, "persistent") != "task" {
		return fmt.Errorf("workspaceVolume is only supported for mode \"task\"")
	}
	return nil
}

// ValidateWorkspaceVolumeRetain rejects ephemeral workspace with retain
// volume policy.
func ValidateWorkspaceVolumeRetain(workspaceVolume, volumeRetentionPolicy string) error {
	if workspaceVolume == "ephemeral" && volumeRetentionPolicy == "retain" {
		return fmt.Errorf("volumeRetentionPolicy \"retain\" is not supported with workspaceVolume \"ephemeral\" — ephemeral workspaces are not retained after the task finishes")
	}
	return nil
}

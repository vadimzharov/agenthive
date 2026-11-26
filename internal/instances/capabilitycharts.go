package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/builtincharts"
	"github.com/vadimzharov/agenthive/internal/capabilitycharts"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	"sigs.k8s.io/yaml"
)

type capabilityChartInstaller interface {
	RenderChart(context.Context, string, string, *chart.Chart, map[string]interface{}) (*release.Release, error)
	InstallOrUpgradeChart(context.Context, string, string, *chart.Chart, map[string]interface{}, postrender.PostRenderer) (*release.Release, error)
	Uninstall(context.Context, string, string) error
}

func capabilityChartItems(ctx context.Context, spec StoredSpec, renderer *ExtensionRenderer) []v1alpha1.StepItem {
	if renderer == nil {
		return nil
	}
	ids := make([]string, 0, len(spec.Capabilities))
	for id, raw := range spec.Capabilities {
		if raw != nil && string(raw) != "null" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var items []v1alpha1.StepItem
	for _, id := range ids {
		cap, err := renderer.GetCapabilityCR(ctx, id)
		if err == nil && cap.Spec.Chart != nil && cap.Spec.Chart.Oci != "" {
			items = append(items, v1alpha1.StepItem{Name: id, State: v1alpha1.StepPending})
		}
	}
	return items
}

func (p *Provisioner) hasCapabilityCharts(ctx context.Context, spec StoredSpec) bool {
	return len(capabilityChartItems(ctx, spec, p.extensionRenderer)) != 0
}

func (p *Provisioner) uninstallCapabilityChart(ctx context.Context, namespace string) error {
	if p.capabilityCharts == nil {
		return nil
	}
	return p.capabilityCharts.Uninstall(ctx, namespace, namespace)
}

func (p *Provisioner) applyCapabilityCharts(ctx context.Context, spec StoredSpec) error {
	if p.extensionRenderer == nil || spec.Capabilities == nil {
		return nil
	}
	ids := make([]string, 0, len(spec.Capabilities))
	for id, raw := range spec.Capabilities {
		if raw != nil && string(raw) != "null" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	items := make([]v1alpha1.StepItem, 0, len(ids))
	for _, id := range ids {
		raw := spec.Capabilities[id]
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			return fmt.Errorf("capability %s: loading definition: %w", id, err)
		}
		if cap.Spec.Chart == nil || cap.Spec.Chart.Oci == "" {
			continue
		}
		item := v1alpha1.StepItem{Name: id}
		items = append(items, item)
		namespace := capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
		chartName, err := builtincharts.ParseRef(cap.Spec.Chart.Oci)
		if err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}
		chrt, err := builtincharts.Load(chartName)
		if err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}
		fleetSettings, _ := p.agentSettings.GetExtensionFleetSettings(ctx, id)
		fleet := make(map[string]interface{})
		for key, value := range fleetSettings {
			setNestedValue(fleet, key, value)
		}
		for _, setting := range cap.Spec.FleetSettings {
			if _, ok := fleet[setting.Key]; !ok && setting.Default.Raw != nil {
				var value interface{}
				if err := json.Unmarshal(setting.Default.Raw, &value); err == nil {
					fleet[setting.Key] = value
				}
			}
		}
		instanceSettings := make(map[string]interface{})
		_ = json.Unmarshal(raw, &instanceSettings)
		valuesYAML, err := capabilityrender.RenderTemplate(cap.Spec.Chart.Values, capabilityTemplateData(spec, id, namespace, instanceSettings, fleet))
		if err != nil {
			return fmt.Errorf("capability %s: rendering chart values: %w", id, err)
		}
		values := make(map[string]interface{})
		if err := yaml.Unmarshal([]byte(valuesYAML), &values); err != nil {
			return fmt.Errorf("capability %s: parsing chart values YAML: %w", id, err)
		}
		if p.capabilityCharts == nil {
			return fmt.Errorf("capability %s: chart installer is unavailable", id)
		}
		name := namespace
		rendered, err := p.capabilityCharts.RenderChart(ctx, namespace, name, chrt, values)
		if err != nil {
			return fmt.Errorf("capability %s: rendering chart: %w", id, err)
		}
		if err := capabilitycharts.ValidateManifests(namespace, []byte(rendered.Manifest), rendered.Hooks); err != nil {
			return fmt.Errorf("capability %s: chart validation failed: %w", id, err)
		}
		if _, err := p.capabilityCharts.InstallOrUpgradeChart(ctx, namespace, name, chrt, values, capabilitycharts.PostRenderer{Namespace: namespace}); err != nil {
			return fmt.Errorf("capability %s: installing chart: %w", id, err)
		}
	}
	return nil
}

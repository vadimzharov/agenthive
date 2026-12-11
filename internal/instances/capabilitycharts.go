package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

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

func capabilityChartItemResults(items []v1alpha1.StepItem, err error) []v1alpha1.StepItem {
	result := make([]v1alpha1.StepItem, len(items))
	copy(result, items)
	if err == nil {
		for i := range result {
			result[i].State = v1alpha1.StepDone
		}
		return result
	}
	// Capabilities are applied in sorted order and the first error stops
	// the step: items before the failed one were installed.
	message := err.Error()
	for i := range result {
		if strings.HasPrefix(message, "capability "+result[i].Name+":") {
			result[i].State = v1alpha1.StepFailed
			result[i].Error = message
			for j := 0; j < i; j++ {
				result[j].State = v1alpha1.StepDone
			}
			break
		}
	}
	return result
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
		// Same filter as applyCapabilityCharts, so a skipped (invalid)
		// definition isn't listed and then reported as done.
		if err == nil && isCapabilityValid(cap) && cap.Spec.Chart != nil && cap.Spec.Chart.Oci != "" {
			items = append(items, v1alpha1.StepItem{Name: id, State: v1alpha1.StepPending})
		}
	}
	return items
}

func (p *Provisioner) uninstallCapabilityChart(ctx context.Context, namespace string) error {
	if p.capabilityCharts == nil {
		return nil
	}
	return p.capabilityCharts.Uninstall(ctx, namespace, namespace)
}

func (p *Provisioner) applyCapabilityCharts(ctx context.Context, spec StoredSpec, inputs renderInputs) error {
	if p.extensionRenderer == nil || spec.Capabilities == nil {
		return nil
	}
	ids := make([]string, 0, len(spec.Capabilities))
	for id, raw := range spec.Capabilities {
		// Hard-coded capabilities (toolbox, terminal, browser, buildkit)
		// have no AgentCapability definition and no chart.
		if raw != nil && string(raw) != "null" && !isHardcodedCatalogID(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	// Node scheduling (issue #793): pass effective values to capability charts.
	var ns map[string]string
	var ts []Toleration
	if inputs.allowNodeScheduling {
		ns, ts = spec.NodeSelector, spec.Tolerations
	}
	for _, id := range ids {
		raw := spec.Capabilities[id]
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			return fmt.Errorf("capability %s: loading definition: %w", id, err)
		}
		if !isCapabilityValid(cap) || cap.Spec.Chart == nil || cap.Spec.Chart.Oci == "" {
			continue
		}
		namespace := capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
		chartName, err := builtincharts.ParseRef(cap.Spec.Chart.Oci)
		if err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}
		chrt, err := builtincharts.Load(chartName)
		if err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}
		fleet := p.capabilityFleetValues(ctx, id, cap)
		instanceSettings := make(map[string]interface{})
		_ = json.Unmarshal(raw, &instanceSettings)
		valuesYAML, err := capabilityrender.RenderTemplate(cap.Spec.Chart.Values, capabilityTemplateDataWithScheduling(spec, id, namespace, instanceSettings, fleet, ns, ts))
		if err != nil {
			return fmt.Errorf("capability %s: rendering chart values: %w", id, err)
		}
		values := make(map[string]interface{})
		if err := yaml.Unmarshal([]byte(valuesYAML), &values); err != nil {
			return fmt.Errorf("capability %s: parsing chart values YAML: %w", id, err)
		}
		if credentialIDs := p.extensionPullCredentials(ctx, spec)[namespace]; len(credentialIDs) > 0 {
			secrets := make([]map[string]string, 0, len(credentialIDs))
			for _, credentialID := range credentialIDs {
				secrets = append(secrets, map[string]string{"name": pullSecretName(spec.releaseName(), credentialID)})
			}
			values["imagePullSecrets"] = secrets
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
		if _, err := p.capabilityCharts.InstallOrUpgradeChart(ctx, namespace, name, chrt, values, capabilitycharts.PostRenderer{Namespace: namespace, InstanceID: spec.ID, Stopped: spec.Stopped}); err != nil {
			return fmt.Errorf("capability %s: installing chart: %w", id, err)
		}
	}
	return nil
}

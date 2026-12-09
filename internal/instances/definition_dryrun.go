package instances

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

// ValidateDefinitionRender checks both supported workload shapes through the
// values builder and embedded chart renderer used by provisioning.
func (p *Provisioner) ValidateDefinitionRender(ctx context.Context, d *v1alpha1.AgentDefinition) []error {
	typ, cleanup, err := registerDraftDefinition(d)
	if err != nil {
		return []error{fmt.Errorf("registering validation draft: %w", err)}
	}
	defer cleanup()
	inputs, err := p.loadRenderInputs(ctx)
	if err != nil {
		return []error{fmt.Errorf("loading render settings: %w", err)}
	}
	// Use the embedded chart and Helm engine without an action or Kubernetes call.
	ch, err := cachedInstanceChart()
	if err != nil {
		return []error{err}
	}
	started := time.Now()
	var errs []error
	for _, sample := range []struct{ name, mode, instructions string }{
		{"persistent", "persistent", ""},
		{"task", "task", "Validate this task render."},
	} {
		// Exercise credential-free buildkit and headless-browser branches.
		// The interactive browser needs a generated password; agenthive-access
		// needs credentials/cluster integration; opencodeTerminal is tied to
		// the opencode agentType and cannot be used with this synthetic type.
		spec := StoredSpec{ID: "dryrun", Name: "dryrun", Namespace: "dryrun", AgentType: typ, WorkloadName: "dryrun", Mode: sample.mode, TaskInstructions: sample.instructions, StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "1Gi", BuildkitEnabled: true, BrowserHeadlessEnabled: true}
		if e := validateDefinitionTemplates(ctx, p, spec, sample.name); e != nil {
			errs = append(errs, e)
			continue
		}
		values, e := p.buildValues(ctx, spec, inputs, "", "", nil)
		if e == nil {
			var rendered chartutil.Values
			rendered, e = chartutil.ToRenderValues(ch, values, chartutil.ReleaseOptions{Name: "dryrun", Namespace: "dryrun"}, nil)
			if e == nil {
				_, e = engine.Render(ch, rendered)
			}
		}
		if e != nil {
			errs = append(errs, fmt.Errorf("render.%s: %w", sample.name, e))
		}
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		log.Printf("agent definition dry-run took %s", elapsed)
	}
	return errs
}

// validateDefinitionTemplates checks definition-owned env and file templates
// strictly using the same context assembled by buildAgentValues.
func validateDefinitionTemplates(ctx context.Context, p *Provisioner, spec StoredSpec, mode string) error {
	d, err := p.agentDefinition(ctx, spec.AgentType)
	if err != nil {
		return fmt.Errorf("render.%s: load definition: %w", mode, err)
	}
	llm, llmEnv, err := agentLLMValues(spec, d.Spec)
	if err != nil {
		return fmt.Errorf("render.%s: build template context: %w", mode, err)
	}
	data := definitionTemplateContext(spec, d.Spec, llm)
	for _, env := range append(append([]v1alpha1.AgentEnvSpec{}, d.Spec.Env...), llmEnv...) {
		if _, err := capabilityrender.RenderTemplateStrict(env.Value, data); err != nil {
			return fmt.Errorf("render.%s: env %s: %w", mode, env.Name, err)
		}
	}
	for _, file := range d.Spec.Files {
		if file.FromAdapter {
			continue
		}
		if _, err := capabilityrender.RenderTemplateStrict(file.Content, data); err != nil {
			return fmt.Errorf("render.%s: file %s: %w", mode, file.Path, err)
		}
	}
	return nil
}

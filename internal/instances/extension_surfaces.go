package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// fillExtensionSurfaceDefaultHosts gives every extension surface that asks
// for an external URL without naming a host ({"external": true} and no
// "host") the generated default hive-<id>-<hostSuffix>.<domain>, the
// hostSuffix coming from the capability definition's surface setting.
// It is the generic counterpart of the terminal's own default-host rule
// (syncTerminalTTYIngressHost): without it, ticking a surface's external
// URL in the dialog and leaving Host empty stored external:true with no
// host, and no route was ever rendered.
//
// Extension surfaces and the core surfaces listed below share this rule. Task agents
// get nothing: they have no UI to expose. Without a configured domain the
// request is rejected rather than silently left without a URL.
//
// before is the stored map on Update (nil on Create): a surface whose
// value is unchanged from before is left alone, so an agent stored with
// external:true and no host (possible before this rule existed) neither
// gains a URL nor starts failing on an unrelated edit.
type coreSurfaceDefaultHost struct {
	capabilityID string
	key          string
	hostSuffix   string
	opencodeOnly bool
}

var coreSurfaceDefaultHosts = []coreSurfaceDefaultHost{
	{capabilityID: "browser", key: "web", hostSuffix: hostSuffixBrowser},
	{capabilityID: "terminal", key: "tty", hostSuffix: hostSuffixTerminal, opencodeOnly: true},
}

func fillCoreSurfaceDefaultHosts(spec *StoredSpec, before map[string]json.RawMessage, domain string) error {
	for _, surface := range coreSurfaceDefaultHosts {
		if surface.opencodeOnly && isTerminalAgent(spec.AgentType) || spec.Mode == "task" {
			continue
		}
		raw := spec.Capabilities[surface.capabilityID]
		var obj map[string]json.RawMessage
		if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
			continue
		}
		value, ok := obj[surface.key]
		var state map[string]interface{}
		if !ok || json.Unmarshal(value, &state) != nil {
			continue
		}
		external, _ := state["external"].(bool)
		host, _ := state["host"].(string)
		if !external || host != "" || surfaceUnchanged(before, surface.capabilityID, surface.key, value) {
			continue
		}
		if domain == "" {
			return fmt.Errorf("capabilities.%s.%s.external needs a host, or a domain configured in Settings to generate one", surface.capabilityID, surface.key)
		}
		state["host"] = spec.defaultHost(surface.hostSuffix, domain)
		obj[surface.key], _ = json.Marshal(state)
		spec.Capabilities[surface.capabilityID], _ = json.Marshal(obj)
	}
	return nil
}

func fillExtensionSurfaceDefaultHosts(spec *StoredSpec, before map[string]json.RawMessage, extensions []CapabilityInfo, domain string) error {
	if err := fillCoreSurfaceDefaultHosts(spec, before, domain); err != nil {
		return err
	}
	if spec.Capabilities == nil || spec.Mode == "task" {
		return nil
	}
	byID := make(map[string]CapabilityInfo, len(extensions))
	for _, e := range extensions {
		byID[e.ID] = e
	}
	ids := make([]string, 0, len(spec.Capabilities))
	for id := range spec.Capabilities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		raw := spec.Capabilities[id]
		if isHardcodedCatalogID(id) || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		info, ok := byID[id]
		if !ok {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		changed := false
		for _, setting := range info.Settings {
			if setting.Type != "surface" || setting.HostSuffix == "" {
				continue
			}
			surfaceRaw, ok := obj[setting.Key]
			if !ok {
				continue
			}
			var surface map[string]interface{}
			if err := json.Unmarshal(surfaceRaw, &surface); err != nil {
				continue
			}
			external, _ := surface["external"].(bool)
			host, _ := surface["host"].(string)
			if !external || host != "" {
				continue
			}
			if surfaceUnchanged(before, id, setting.Key, surfaceRaw) {
				continue
			}
			if domain == "" {
				return fmt.Errorf("capabilities.%s.%s.external needs a host, or a domain configured in Settings to generate one", id, setting.Key)
			}
			surface["host"] = spec.defaultHost(setting.HostSuffix, domain)
			updated, err := json.Marshal(surface)
			if err != nil {
				return err
			}
			obj[setting.Key] = updated
			changed = true
		}
		if changed {
			updated, err := json.Marshal(obj)
			if err != nil {
				return err
			}
			spec.Capabilities[id] = updated
		}
	}
	return nil
}

// fillSurfaceDefaultHosts is fillExtensionSurfaceDefaultHosts with the
// fleet domain looked up first (Update and the dialog prechecks; Create
// already has it).
func (p *Provisioner) fillSurfaceDefaultHosts(ctx context.Context, spec *StoredSpec, before map[string]json.RawMessage, extensions []CapabilityInfo) error {
	domain := ""
	if p.agentSettings != nil {
		d, err := p.agentSettings.GetDomain(ctx)
		if err != nil {
			return fmt.Errorf("resolving default domain: %w", err)
		}
		domain = d
	}
	return fillExtensionSurfaceDefaultHosts(spec, before, extensions, domain)
}

// surfaceUnchanged reports whether before already held the same value for
// capabilities.<capID>.<key>.
func surfaceUnchanged(before map[string]json.RawMessage, capID, key string, current json.RawMessage) bool {
	raw, ok := before[capID]
	if !ok {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	prev, ok := obj[key]
	if !ok {
		return false
	}
	var a, b interface{}
	if json.Unmarshal(prev, &a) != nil || json.Unmarshal(current, &b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// SurfaceURL is one exposed extension surface on an Instance: what the
// Agents table and agent page list as a link, generically for every
// extension (code-server's IDE, web-share's share, ...), instead of one
// hand-added field per capability like codeServerUrl.
type SurfaceURL struct {
	// Capability is the capability ID (e.g. "web-share").
	Capability string `json:"capability"`
	// Key is the surface's settings key (e.g. "share").
	Key string `json:"key"`
	// Label is the capability's display name.
	Label string `json:"label"`
	// URL is https://<host>, empty when the surface is proxy-only.
	URL string `json:"url"`
	// FrameOrigin is the origin of AgentHive's main URL when it may embed
	// this surface in a frame. Omitted when framing is not available.
	FrameOrigin string `json:"frameOrigin,omitempty"`
	// Auth is the protection mode used by the external URL.
	Auth string `json:"auth"`
	// Username is the HTTP Basic username the surface's login asks for;
	// empty when it only asks for a password.
	Username string `json:"username,omitempty"`
	// Password says GET /api/instances/{id}/password returns this
	// surface's password under surfaces.<capability>.<key>.
	Password bool `json:"password"`
	// Proxy means AgentHive proxies this surface through its own URL.
	Proxy bool `json:"proxy"`
}

// extensionSurfaceURLs lists spec's exposed extension surfaces, sorted by
// capability ID then the definition's surface order. A capability whose
// definition can't be read is skipped (its Status already says why).
func (p *Provisioner) extensionSurfaceURLs(ctx context.Context, spec StoredSpec) []SurfaceURL {
	if p.extensionRenderer == nil || spec.Capabilities == nil || spec.Mode == "task" {
		return nil
	}
	ids := make([]string, 0, len(spec.Capabilities))
	for id, raw := range spec.Capabilities {
		if isHardcodedCatalogID(id) || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []SurfaceURL
	for _, id := range ids {
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil || cap.Spec.Agent == nil {
			continue
		}
		var settings map[string]interface{}
		if json.Unmarshal(spec.Capabilities[id], &settings) != nil {
			continue
		}
		passwords := map[string]bool{}
		for _, s := range cap.Spec.Settings {
			if s.Type == "surface" && s.Password {
				passwords[s.Key] = true
			}
		}
		for _, surface := range cap.Spec.Agent.Surfaces {
			host, _ := getSurfaceHost(settings, surface.Key)
			if host == "" && !surface.Proxy {
				continue
			}
			url := ""
			if host != "" {
				url = "https://" + host
			}
			out = append(out, SurfaceURL{
				Capability: id,
				Key:        surface.Key,
				Label:      firstNonEmpty(cap.Spec.DisplayName, id),
				URL:        url,
				Auth:       getSurfaceAuth(settings, surface.Key),
				Username:   surface.Username,
				Password:   passwords[surface.Key],
				Proxy:      surface.Proxy,
			})
		}
	}
	return out
}

// extensionSurfacePasswords reads the passwords of spec's exposed
// extension surfaces from each capability's extension Secret, keyed
// capability -> surface key. Same deliberate exception to "never
// round-trip secrets" as GetPasswords itself: only on request, only for
// surfaces that have an external URL (the URL's own login asks for it).
func (p *Provisioner) extensionSurfacePasswords(ctx context.Context, spec StoredSpec) map[string]map[string]string {
	var out map[string]map[string]string
	for _, s := range p.extensionSurfaceURLs(ctx, spec) {
		if !s.Password || s.Auth == "agenthive" {
			continue
		}
		secrets, err := p.GetExtensionSecrets(ctx, spec.Namespace, s.Capability)
		if err != nil {
			continue
		}
		pw, ok := secrets["surface-"+s.Key+"-password"]
		if !ok || pw == "" {
			continue
		}
		if out == nil {
			out = map[string]map[string]string{}
		}
		if out[s.Capability] == nil {
			out[s.Capability] = map[string]string{}
		}
		out[s.Capability][s.Key] = pw
	}
	return out
}

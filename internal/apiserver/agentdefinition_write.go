package apiserver

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const definitionInUseFinalizer = "agenthive.io/in-use"

var svgElements = map[string]bool{"svg": true, "g": true, "path": true, "circle": true, "ellipse": true, "rect": true, "line": true, "polyline": true, "polygon": true, "title": true}
var svgAttributes = map[string]bool{"xmlns": true, "viewBox": true, "width": true, "height": true, "fill": true, "fill-rule": true, "clip-rule": true, "stroke": true, "stroke-width": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-dasharray": true, "stroke-dashoffset": true, "opacity": true, "fill-opacity": true, "stroke-opacity": true, "transform": true, "d": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true, "x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true, "points": true}

func sanitizeDefinitionSVG(src string) (string, error) {
	if len(src) > 16*1024 {
		return "", errors.New("icon exceeds 16 KiB")
	}
	if strings.Contains(src, "<!DOCTYPE") || strings.Contains(src, "<!doctype") || strings.Contains(src, "<!ENTITY") || strings.Contains(src, "<!entity") {
		return "", errors.New("DOCTYPE and entities are not allowed")
	}
	dec := xml.NewDecoder(strings.NewReader(src))
	dec.Strict = true
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	depth, roots := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid SVG XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if (t.Name.Space != "" && t.Name.Space != "http://www.w3.org/2000/svg") || !svgElements[t.Name.Local] {
				return "", fmt.Errorf("SVG element %q is not allowed", t.Name.Local)
			}
			if depth == 0 {
				roots++
				if t.Name.Local != "svg" {
					return "", errors.New("SVG root element must be svg")
				}
			}
			for _, a := range t.Attr {
				namespaceDecl := a.Name.Space == "xmlns"
				if (!namespaceDecl && a.Name.Space != "") || (!namespaceDecl && !svgAttributes[a.Name.Local]) || strings.HasPrefix(strings.ToLower(a.Name.Local), "on") {
					return "", fmt.Errorf("SVG attribute %q is not allowed", a.Name.Local)
				}
				v := strings.ToLower(strings.TrimSpace(a.Value))
				if strings.Contains(v, "url(") || strings.Contains(v, "javascript:") {
					return "", fmt.Errorf("SVG attribute %q contains a reference", a.Name.Local)
				}
			}
			if err := enc.EncodeToken(t); err != nil {
				return "", err
			}
			depth++
		case xml.EndElement:
			depth--
			if err := enc.EncodeToken(t); err != nil {
				return "", err
			}
		case xml.CharData:
			if err := enc.EncodeToken(t); err != nil {
				return "", err
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			return "", errors.New("SVG comments, directives, and processing instructions are not allowed")
		}
	}
	if roots != 1 || depth != 0 {
		return "", errors.New("icon must contain one complete SVG root")
	}
	if err := enc.Flush(); err != nil {
		return "", err
	}
	return out.String(), nil
}

type definitionAdminResponse struct {
	Definition            *v1alpha1.AgentDefinition `json:"definition"`
	Origin                string                    `json:"origin"`
	Edited                bool                      `json:"edited"`
	VersionPinned         bool                      `json:"versionPinned"`
	NewerBuiltInAvailable bool                      `json:"newerBuiltInAvailable"`
}

func adminDefinition(d *v1alpha1.AgentDefinition) definitionAdminResponse {
	canonical, _ := agentseeds.CanonicalSeed(d.Name)
	edited, _, _ := agentseeds.ComputeStatus(d, canonical)
	if !agentseeds.IsSeed(d.Name) {
		return definitionAdminResponse{d, "custom", false, false, false}
	}
	return definitionAdminResponse{d, map[bool]string{true: "built-in", false: "custom"}[agentseeds.IsSeed(d.Name)], edited, d.Status.VersionPinnedByAdmin, d.Status.NewerBuiltInAvailable}
}

func updateDefinitionStatus(ctx context.Context, c client.Client, d *v1alpha1.AgentDefinition) error {
	canonical, ok := agentseeds.CanonicalSeed(d.Name)
	if !ok {
		return nil
	}
	// Compute status from the saved spec.
	edited, pinned, newer := agentseeds.ComputeStatus(d, canonical)
	changed := d.Status.Edited != edited || d.Status.VersionPinnedByAdmin != pinned || d.Status.NewerBuiltInAvailable != newer
	// Set the computed values on d so the response is correct regardless
	// of whether the status update succeeds.
	d.Status.Edited = edited
	d.Status.VersionPinnedByAdmin = pinned
	d.Status.NewerBuiltInAvailable = newer
	if !changed {
		return nil
	}
	// First attempt: update without re-reading. The informer cache may not
	// have seen the save yet, so a blind read could return stale data.
	first := true
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if first {
			first = false
			return c.Status().Update(ctx, d)
		}
		// Conflict: re-read into a separate object so d's spec is not overwritten.
		var latest v1alpha1.AgentDefinition
		err := c.Get(ctx, client.ObjectKeyFromObject(d), &latest)
		if apierrors.IsNotFound(err) || (err == nil && latest.Generation < d.Generation) {
			// The cache hasn't seen the save yet. Its old status would look
			// right for its old spec, so wait and read again.
			return apierrors.NewConflict(v1alpha1.GroupVersion.WithResource("agentdefinitions").GroupResource(), d.Name, errors.New("cached definition is older than the saved one"))
		}
		if err != nil {
			return err
		}
		ed, pi, nw := agentseeds.ComputeStatus(&latest, canonical)
		if latest.Status.Edited == ed && latest.Status.VersionPinnedByAdmin == pi && latest.Status.NewerBuiltInAvailable == nw {
			return nil
		}
		latest.Status.Edited = ed
		latest.Status.VersionPinnedByAdmin = pi
		latest.Status.NewerBuiltInAvailable = nw
		return c.Status().Update(ctx, &latest)
	})
}

type adminDefinitionListEntry struct {
	Definition            *v1alpha1.AgentDefinition     `json:"definition"`
	BuiltIn               *v1alpha1.AgentDefinitionSpec `json:"builtIn,omitempty"`
	Origin                string                        `json:"origin"`
	Edited                bool                          `json:"edited"`
	VersionPinned         bool                          `json:"versionPinned"`
	NewerBuiltInAvailable bool                          `json:"newerBuiltInAvailable"`
	Valid                 bool                          `json:"valid"`
	Reason                string                        `json:"reason,omitempty"`
}

func (s *Server) handleListAdminAgentDefinitions(w http.ResponseWriter, r *http.Request) {
	var defs v1alpha1.AgentDefinitionList
	if err := s.definitionClient.List(r.Context(), &defs); err != nil {
		writeError(w, 500, err)
		return
	}
	items := make([]adminDefinitionListEntry, 0, len(defs.Items))
	for i := range defs.Items {
		d := &defs.Items[i]
		condition := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid")
		entry := adminDefinitionListEntry{Definition: d, Origin: adminDefinition(d).Origin, Edited: adminDefinition(d).Edited, VersionPinned: d.Status.VersionPinnedByAdmin, NewerBuiltInAvailable: d.Status.NewerBuiltInAvailable}
		if condition != nil {
			entry.Valid = condition.Status == metav1.ConditionTrue
			if !entry.Valid {
				entry.Reason = condition.Message
				if entry.Reason == "" {
					entry.Reason = condition.Reason
				}
			}
		}
		if agentseeds.IsSeed(d.Name) {
			for _, seed := range agentseeds.Seeds() {
				if seed.ID == d.Name {
					var builtIn v1alpha1.AgentDefinition
					if yaml.Unmarshal([]byte(seed.YAML), &builtIn) == nil {
						entry.BuiltIn = &builtIn.Spec
					}
					break
				}
			}
		}
		items = append(items, entry)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Definition.Name < items[j].Definition.Name })
	writeJSON(w, 200, items)
}

func (s *Server) handleResetAgentDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !agentseeds.IsSeed(id) {
		writeError(w, 404, errors.New("definition is not a built-in"))
		return
	}
	var d v1alpha1.AgentDefinition
	if err := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNamespace(), Name: id}, &d); err != nil {
		writeError(w, 404, err)
		return
	}
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == id {
			var baseline v1alpha1.AgentDefinition
			if err := yaml.Unmarshal([]byte(seed.YAML), &baseline); err != nil {
				writeError(w, 500, err)
				return
			}
			d.Spec = baseline.Spec
			if err := s.definitionClient.Update(r.Context(), &d); err != nil {
				if apierrors.IsConflict(err) {
					writeError(w, 409, errors.New("agent definition was modified concurrently, retry"))
				} else {
					writeError(w, 500, err)
				}
				return
			}
			if err := updateDefinitionStatus(r.Context(), s.definitionClient, &d); err != nil {
				slog.Warn("agent definition status update failed (spec saved)", "id", id, "error", err)
			}
			writeJSON(w, 200, adminDefinition(&d))
			return
		}
	}
}
func (s *Server) definitionNamespace() string {
	if s.definitionNS != "" {
		return s.definitionNS
	}
	return "agenthive"
}
func (s *Server) getDefinition(ctx context.Context, id string) (*v1alpha1.AgentDefinition, error) {
	var d v1alpha1.AgentDefinition
	err := s.definitionClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNamespace(), Name: id}, &d)
	return &d, err
}
func (s *Server) handleGetAgentDefinition(w http.ResponseWriter, r *http.Request) {
	d, e := s.getDefinition(r.Context(), r.PathValue("id"))
	if apierrors.IsNotFound(e) {
		writeError(w, 404, e)
		return
	}
	if e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 200, adminDefinition(d))
}
func (s *Server) handlePutAgentDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in v1alpha1.AgentDefinitionSpec
	if e := decodeJSON(r, &in); e != nil {
		writeError(w, 400, e)
		return
	}
	d := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: s.definitionNamespace()}, Spec: in}
	result := s.validateDefinitionDraft(r.Context(), d)
	if !result.Valid {
		writeJSON(w, 400, result)
		return
	}
	var old v1alpha1.AgentDefinition
	e := s.definitionClient.Get(r.Context(), client.ObjectKeyFromObject(d), &old)
	if e != nil {
		writeError(w, 404, e)
		return
	}
	d.ResourceVersion = old.ResourceVersion
	d.Status = old.Status
	d.Annotations = old.Annotations
	d.Finalizers = appendFinalizer(d.Finalizers, definitionInUseFinalizer)
	if e = s.definitionClient.Update(r.Context(), d); e != nil {
		if apierrors.IsConflict(e) {
			writeError(w, 409, errors.New("agent definition was modified concurrently, retry"))
		} else {
			writeError(w, 400, e)
		}
		return
	}
	if e = updateDefinitionStatus(r.Context(), s.definitionClient, d); e != nil {
		slog.Warn("agent definition status update failed (spec saved)", "id", id, "error", e)
	}
	writeJSON(w, 200, adminDefinition(d))
}
func (s *Server) handlePostAgentDefinition(w http.ResponseWriter, r *http.Request) {
	var in v1alpha1.AgentDefinition
	if e := decodeJSON(r, &in); e != nil {
		writeError(w, 400, e)
		return
	}
	id := in.Name
	if id == "" {
		writeError(w, 400, errors.New("metadata.name is required"))
		return
	}
	in.Namespace = s.definitionNamespace()
	in.Finalizers = append(in.Finalizers, definitionInUseFinalizer)
	result := s.validateDefinitionDraft(r.Context(), &in)
	if !result.Valid {
		writeJSON(w, 400, result)
		return
	}
	if e := s.definitionClient.Create(r.Context(), &in); e != nil {
		writeError(w, 409, e)
		return
	}
	// Create fills in the stored object. Don't read it back: the definition
	// client reads from an informer cache that may not have seen it yet.
	if e := updateDefinitionStatus(r.Context(), s.definitionClient, &in); e != nil {
		slog.Warn("agent definition status update failed (spec saved)", "id", in.Name, "error", e)
	}
	writeJSON(w, 201, adminDefinition(&in))
}
func (s *Server) handleDeleteAgentDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var d v1alpha1.AgentDefinition
	if e := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNamespace(), Name: id}, &d); e != nil {
		if apierrors.IsNotFound(e) {
			writeError(w, 404, e)
		} else {
			writeError(w, 500, e)
		}
		return
	}
	if !containsFinalizer(d.Finalizers, definitionInUseFinalizer) {
		e := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			if err := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNamespace(), Name: id}, &d); err != nil {
				return err
			}
			d.Finalizers = appendFinalizer(d.Finalizers, definitionInUseFinalizer)
			return s.definitionClient.Update(r.Context(), &d)
		})
		if e != nil {
			if apierrors.IsConflict(e) {
				writeError(w, 409, errors.New("agent definition was modified concurrently, retry"))
			} else {
				writeError(w, 500, e)
			}
			return
		}
	}
	var refs v1alpha1.AgentInstanceList
	if e := s.definitionClient.List(r.Context(), &refs); e != nil {
		writeError(w, 500, e)
		return
	}
	agents := []map[string]string{}
	for _, a := range refs.Items {
		if a.Spec.AgentType == id {
			agents = append(agents, map[string]string{"id": a.Spec.ID, "name": a.Spec.Name, "namespace": a.Spec.Namespace})
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i]["id"] < agents[j]["id"] })
	if len(agents) > 0 {
		writeJSON(w, 409, map[string]any{"error": "agent definition is in use", "definition": id, "agents": agents})
		return
	}
	e := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if err := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNamespace(), Name: id}, &d); err != nil {
			return err
		}
		d.Finalizers = removeString(d.Finalizers, definitionInUseFinalizer)
		return s.definitionClient.Update(r.Context(), &d)
	})
	if e != nil {
		if apierrors.IsConflict(e) {
			writeError(w, 409, errors.New("agent definition was modified concurrently, retry"))
		} else {
			writeError(w, 500, e)
		}
		return
	}
	if e := s.definitionClient.Delete(r.Context(), &d); e != nil {
		writeError(w, 500, e)
		return
	}
	w.WriteHeader(204)
}
func removeString(in []string, val string) []string {
	out := in[:0]
	for _, s := range in {
		if s != val {
			out = append(out, s)
		}
	}
	return out
}

func containsFinalizer(in []string, value string) bool {
	for _, item := range in {
		if item == value {
			return true
		}
	}
	return false
}
func appendFinalizer(in []string, value string) []string {
	if containsFinalizer(in, value) {
		return in
	}
	return append(in, value)
}
func (s *Server) handleValidateAgentDefinition(w http.ResponseWriter, r *http.Request) {
	var in v1alpha1.AgentDefinition
	if e := decodeJSON(r, &in); e != nil {
		writeError(w, 400, e)
		return
	}
	if in.Spec.Install.PullCredential != "" {
		if err := s.adminOwnedPullCredential(r.Context(), in.Spec.Install.PullCredential); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	result := s.validateDefinitionDraft(r.Context(), &in)
	writeJSON(w, 200, result)
}

type definitionDiagnostic struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}
type definitionValidation struct {
	Valid    bool                   `json:"valid"`
	Errors   []definitionDiagnostic `json:"errors"`
	Warnings []definitionDiagnostic `json:"warnings"`
}

func validateDefinitionDraft(d *v1alpha1.AgentDefinition) definitionValidation {
	if err := sanitizeAndValidateDefinition(d); err == nil {
		return definitionValidation{Valid: true, Errors: []definitionDiagnostic{}, Warnings: []definitionDiagnostic{}}
	} else {
		path := "spec"
		msg := err.Error()
		if start := strings.Index(msg, "spec.install.extraPath["); start >= 0 {
			if end := strings.Index(msg[start:], " "); end >= 0 {
				path = msg[start : start+end]
			}
		} else {
			for field, prefix := range map[string]string{"displayName": "displayName", "summary": "summary", "icon": "icon", "install": "install", "paths.config": "config path", "files": "file", "task": "task", "adapter": "adapter"} {
				if strings.Contains(strings.ToLower(msg), strings.ToLower(prefix)) {
					path = "spec." + field
					break
				}
			}
		}
		return definitionValidation{Valid: false, Errors: []definitionDiagnostic{{Path: path, Message: msg}}, Warnings: []definitionDiagnostic{}}
	}
}

func (s *Server) validateDefinitionDraft(ctx context.Context, d *v1alpha1.AgentDefinition) definitionValidation {
	result := validateDefinitionDraft(d)
	if result.Valid && d.Spec.Install.PullCredential != "" {
		if err := s.adminOwnedPullCredential(ctx, d.Spec.Install.PullCredential); err != nil {
			result.Valid = false
			result.Errors = append(result.Errors, definitionDiagnostic{Path: "spec.install.pullCredential", Message: err.Error()})
		}
	}
	if !result.Valid || s.provisioner == nil {
		return result
	}
	for _, err := range s.provisioner.ValidateDefinitionRender(ctx, d) {
		message := err.Error()
		path := "render.persistent"
		if strings.HasPrefix(message, "render.task:") {
			path = "render.task"
		}
		result.Errors = append(result.Errors, definitionDiagnostic{Path: path, Message: strings.TrimPrefix(message, path+": ")})
	}
	result.Valid = len(result.Errors) == 0
	return result
}
func sanitizeAndValidateDefinition(d *v1alpha1.AgentDefinition) error {
	if !validDefinitionID(d.Name) {
		return errors.New("metadata.name must be a DNS-1123 label")
	}
	if reservedDefinitionIDs[d.Name] {
		return errors.New("metadata.name is reserved for an API route")
	}
	if d.Spec.Icon != "" {
		icon, e := sanitizeDefinitionSVG(d.Spec.Icon)
		if e != nil {
			return e
		}
		d.Spec.Icon = icon
	}
	if c := agentseeds.ValidateDefinition(d); c.Status != metav1.ConditionTrue {
		return errors.New(c.Message)
	}
	return nil
}

// Keep IDs clear of fixed route segments so they cannot shadow collection routes.
var reservedDefinitionIDs = map[string]bool{"admin": true}

func validDefinitionID(id string) bool {
	if len(id) == 0 || len(id) > 63 {
		return false
	}
	for i, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' && i > 0 && i < len(id)-1) {
			return false
		}
	}
	return true
}

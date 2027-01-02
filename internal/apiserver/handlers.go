package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// mutatingHandlerTimeout bounds how long a mutating operation (Create,
// Update, Delete, Restart) may run before being forcibly cancelled.
// Must be comfortably above the Helm hook timeout (15m) plus any
// restoreConfig time, so that a slow clone hook is not the thing that
// trips the deadline and recreates the race from issue #26
// (RunWithContext returns early, Helm keeps going, rollback runs
// concurrently). 20m gives a wide margin.
const mutatingHandlerTimeout = 20 * time.Minute

// detachedContext creates a context that survives client disconnect.
// r.Context() is cancelled when the HTTP client goes away, which would
// abort mid-flight provisioning and leave orphaned resources.
// context.WithoutCancel strips the cancellation signal while preserving
// any values (trace IDs, etc.), and a timeout prevents runaway operations.
// The caller must call the returned cancel function when done.
func detachedContext(r *http.Request, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
	return ctx, cancel
}

// waitRequested reports whether a mutating instance request asked for
// ?wait=true: answer only once the controller has applied the change
// (issue #147). Without it the change is accepted with 202 and the caller
// follows requestId on the instance.
func waitRequested(r *http.Request) bool { return r.URL.Query().Get("wait") == "true" }

// acceptedOr is the success status: done (wait) or 202 Accepted.
func acceptedOr(r *http.Request, done int) int {
	if waitRequested(r) {
		return done
	}
	return http.StatusAccepted
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			log.Printf("encoding response: %v", err)
		}
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	if (status == http.StatusBadRequest || status >= http.StatusInternalServerError) && isRestoreConflict(err) {
		// A request the agent's restore state refuses (#994) is a conflict
		// whichever handler reports it, not a server failure.
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func isRestoreConflict(err error) bool {
	var needsValue *instances.CredentialNeedsValueError
	return errors.Is(err, instances.ErrRestoreHold) || errors.Is(err, instances.ErrNotDeployed) || errors.As(err, &needsValue)
}

// decodeJSON decodes a JSON request body into v, rejecting unknown fields.
// Unknown-field errors are rewritten to a clean message.
func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		msg := err.Error()
		if strings.HasPrefix(msg, "json: unknown field ") {
			return errors.New(strings.TrimPrefix(msg, "json: ") + " in request body")
		}
		return err
	}
	return nil
}

// decodeInstanceRequest reserves parentId for server managed lineage while
// keeping the request schema strict for every other unknown field.
func decodeInstanceRequest(r *http.Request, v any) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err == nil {
		if _, exists := fields["parentId"]; exists {
			return errors.New("parentId is set by AgentHive")
		}
	}
	return decodeJSON(r, v)
}

func rejectChildPodLabels(w http.ResponseWriter, id Identity, req instances.CreateRequest) bool {
	if id.APIKeyScope != "instance" || len(req.Labels) == 0 {
		return true
	}
	writeError(w, http.StatusBadRequest, errors.New("custom pod labels are not supported when creating child agents through AgentHive access"))
	return false
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Filter by owner for non-admins.
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		children := make([]*instances.Instance, 0)
		for _, inst := range list {
			if inst.Spec.ParentID == id.Instance {
				children = append(children, inst)
			}
		}
		list = children
		role = "user"
	}
	list = s.filterInstances(list, id, role)
	for _, inst := range list {
		s.addSurfaceAuthIssues(r.Context(), inst)
	}
	s.addCredentialRefs(r.Context(), list)
	childCounts := map[string]int{}
	for _, inst := range list {
		if inst.Spec.ParentID != "" {
			childCounts[inst.Spec.ParentID]++
		}
	}
	for _, inst := range list {
		inst.ChildCount = childCounts[inst.Spec.ID]
	}
	parentFilter := r.URL.Query().Get("parent")
	if parentFilter != "" {
		var filtered []*instances.Instance
		for _, inst := range list {
			if inst.Spec.ParentID == parentFilter {
				filtered = append(filtered, inst)
			}
		}
		list = filtered
		if list == nil {
			list = []*instances.Instance{}
		}
	}

	// ?owner= filter: admin only.
	ownerFilter := r.URL.Query().Get("owner")
	if ownerFilter != "" {
		if role != "admin" {
			writeError(w, http.StatusForbidden, errors.New("owner filter requires admin"))
			return
		}
		var filtered []*instances.Instance
		for _, inst := range list {
			if instances.EffectiveOwner(inst.Spec.Owner) == instances.EffectiveOwner(ownerFilter) {
				filtered = append(filtered, inst)
			}
		}
		list = filtered
		if list == nil {
			list = []*instances.Instance{}
		}
	}

	// ?name= filter: find instance(s) with the given name among what the
	// caller may already see (post owner-filter).
	nameFilter := r.URL.Query().Get("name")
	if nameFilter != "" {
		var filtered []*instances.Instance
		for _, inst := range list {
			if inst.Spec.Name == nameFilter {
				filtered = append(filtered, inst)
			}
		}
		list = filtered
		if list == nil {
			list = []*instances.Instance{}
		}
	}
	// Repeated ?tag= filters use OR semantics across user and visible system tags.
	tagFilters := r.URL.Query()["tag"]
	for i := range tagFilters {
		tagFilters[i] = strings.ToLower(strings.TrimSpace(tagFilters[i]))
	}
	if len(tagFilters) > 0 {
		var filtered []*instances.Instance
		for _, inst := range list {
			matched := false
			for _, wanted := range tagFilters {
				for _, tag := range inst.Spec.Tags {
					if tag == wanted {
						matched = true
					}
				}
				for _, tag := range inst.SystemTags {
					if tag == wanted {
						matched = true
					}
				}
			}
			if matched {
				filtered = append(filtered, inst)
			}
		}
		list = filtered
		if list == nil {
			list = []*instances.Instance{}
		}
	}

	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	seconds, err := parseReadWait(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	inst, err := s.provisioner.GetByID(r.Context(), spec.ID)
	if errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if seconds > 0 && inst.Spec.Mode == "task" && inst.TaskStatus != "Succeeded" && inst.TaskStatus != "Failed" && inst.TaskStatus != "Cancelled" {
		release, ok := s.waitIdentity(r)
		if !ok {
			writeError(w, http.StatusTooManyRequests, errWaitLimit)
			return
		}
		defer release()
		changes, unsubscribe := s.instanceWaitHub.subscribe(spec.ID)
		defer unsubscribe()
		waitErr := waitForRead(r.Context(), seconds, changes, func() (bool, error) {
			latest, e := s.provisioner.GetByID(r.Context(), spec.ID)
			if e != nil {
				return false, e
			}
			inst = latest
			return latest.TaskStatus == "Succeeded" || latest.TaskStatus == "Failed" || latest.TaskStatus == "Cancelled", nil
		})
		if waitErr != nil && r.Context().Err() == nil {
			writeError(w, http.StatusInternalServerError, waitErr)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if inst.TaskStatus == "Running" || inst.TaskStatus == "Queued" {
			latest, e := s.provisioner.GetByID(r.Context(), spec.ID)
			if e != nil {
				writeError(w, http.StatusInternalServerError, e)
				return
			}
			inst = latest
		}
	}
	s.addCredentialRefs(r.Context(), []*instances.Instance{inst})
	s.writeInstance(w, r, http.StatusOK, inst)
}

// handleDetails serves the live pod, container, volume and event view
// behind the agent page's Status tab (issue #42). Separate from handleGet
// so the instance list stays cheap; never includes secret values.
func (s *Server) handleDetails(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	d, err := s.provisioner.Details(r.Context(), spec.ID)
	if errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// handleGetInstancePasswords is the one deliberate exception to "this
// dashboard never echoes a password back" -- see
// instances.Provisioner.GetPasswords's doc comment for why that's an
// acceptable exception rather than a regression of it. Not part of
// handleGet's response: fetched on request from its own button, not
// loaded for every row just by viewing the list.
func (s *Server) handleGetInstancePasswords(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	pw, err := s.provisioner.GetPasswords(r.Context(), spec.ID)
	if errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, pw)
}

// handleGetSkillsOutdated returns the applied and library skill content
// for each outdated custom skill on the instance. Returns an empty array
// when nothing is outdated.
func (s *Server) handleGetSkillsOutdated(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	entries := s.provisioner.GetSkillsOutdated(r.Context(), *spec)
	writeJSON(w, http.StatusOK, entries)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// attachedCredentialIDs returns the credential IDs already attached to an
// instance, for resolveCredentialRequestNames on update.
func attachedCredentialIDs(spec *instances.StoredSpec) map[string]bool {
	ids := map[string]bool{}
	if spec.SSHCredentialID != "" {
		ids[spec.SSHCredentialID] = true
	}
	for _, id := range spec.EnvCredentialIDs {
		ids[id] = true
	}
	for _, id := range spec.DockerConfigCredentialIDs {
		ids[id] = true
	}
	for _, id := range spec.FileCredentialIDs {
		ids[id] = true
	}
	return ids
}

// attached holds the credential IDs already on the instance being edited
// (nil on create). Those stay usable on update even when the caller can't
// attach them anew -- e.g. an admin editing alice's instance that carries
// her personal key, or alice after an admin unshared a credential she
// attached (plan v2 section 4). They must still exist.
func resolveCredentialRequestNames(w http.ResponseWriter, r *http.Request, manager *credentials.Manager, attached map[string]bool, sshID *string, sshName *string, envIDs *[]string, envNames *[]string, registryIDs *[]string, registryNames *[]string, fileIDs *[]string, fileNames *[]string) error {
	if fileIDs == nil {
		empty := []string{}
		fileIDs = &empty
	}
	if fileNames == nil {
		empty := []string{}
		fileNames = &empty
	}
	if *sshID == "" && *sshName == "" && len(*envIDs) == 0 && len(*envNames) == 0 && len(*registryIDs) == 0 && len(*registryNames) == 0 && len(*fileIDs) == 0 && len(*fileNames) == 0 {
		return nil
	}
	identity := identityFromContext(r.Context())
	owner := instances.EffectiveOwner(identity.Subject)
	accessible, err := manager.AccessibleCredentialIDs(r.Context(), owner)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return err
	}
	resolveByID := func(id, slot string) (string, error) {
		meta, found, err := manager.CredentialByID(r.Context(), id)
		if err != nil {
			return "", err
		}
		if !found || !attached[meta.ID] && !containsString(accessible, meta.ID) {
			return "", fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", slot, id)
		}
		return meta.Name, nil
	}
	resolveName := func(name, slot string) (string, error) {
		meta, found, err := manager.ResolveCredentialName(r.Context(), name, accessible)
		if errors.Is(err, credentials.ErrNameAmbiguous) {
			return "", err
		}
		if err != nil {
			return "", err
		}
		if !found {
			return "", fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", slot, name)
		}
		return meta.ID, nil
	}
	if *sshID != "" {
		name, err := resolveByID(*sshID, "SSH")
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return err
		}
		*sshName = name
	} else if *sshName != "" {
		resolved, err := resolveName(*sshName, "SSH")
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return err
		}
		*sshID = resolved
		w.Header().Set("Deprecation", "@"+deprecationUnixSeconds)
	}
	resolveList := func(names []string, ids *[]string, slot string) error {
		if len(*ids) > 0 {
			for _, id := range *ids {
				if _, err := resolveByID(id, slot); err != nil {
					return err
				}
			}
			return nil
		}
		if names == nil || len(names) == 0 {
			return nil
		}
		resolved := make([]string, 0, len(names))
		for _, name := range names {
			id, err := resolveName(name, slot)
			if err != nil {
				return err
			}
			resolved = append(resolved, id)
		}
		*ids = resolved
		w.Header().Set("Deprecation", "@"+deprecationUnixSeconds)
		return nil
	}
	if err := resolveList(*envNames, envIDs, "env"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return err
	}
	if err := resolveList(*registryNames, registryIDs, "registry"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return err
	}
	if err := resolveList(*fileNames, fileIDs, "file"); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return err
	}
	for _, id := range *fileIDs {
		meta, found, err := manager.CredentialByID(r.Context(), id)
		if err != nil || !found || meta.Kind != "file" {
			if err == nil {
				err = fmt.Errorf("file credential %q does not exist", id)
			}
			writeError(w, http.StatusBadRequest, err)
			return err
		}
	}
	return nil
}

func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	req, ok := s.decodeCreateRequest(w, r)
	if !ok {
		return
	}
	if !s.validateAndNormalizeChildren(w, r, req.Capabilities, identityFromContext(r.Context()).Subject) {
		return
	}
	if !s.validateAttachedSandboxSets(w, r, req.Capabilities) {
		return
	}
	if !s.checkInstanceKeyTemplateCreate(w, r, req) {
		return
	}
	if !s.validateBuildEgressOverride(w, r, req.Capabilities) {
		return
	}
	if id := identityFromContext(r.Context()); id.APIKeyScope == "instance" {
		if !rejectChildPodLabels(w, id, req) {
			return
		}
		req.ParentID = id.Instance
		if !s.applyChildEgressPolicy(w, r, &req) {
			return
		}
	}
	if resolveCredentialRequestNames(w, r, s.creds, nil, &req.SSHCredentialID, &req.SSHCredentialName, &req.EnvCredentialIDs, &req.EnvCredentialNames, &req.DockerConfigCredentialIDs, &req.DockerConfigCredentialNames, &req.FileCredentialIDs, &req.FileCredentialNames) != nil {
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Create(ctx, req, waitRequested(r))
	switch {
	case errors.Is(err, instances.ErrAgentQuotaRead):
		writeError(w, http.StatusInternalServerError, err)
	case errors.Is(err, instances.ErrAlreadyExists), errors.Is(err, instances.ErrNamespaceTaken), errors.Is(err, instances.ErrSandboxNamespaceExists), errors.Is(err, instances.ErrChildLimit), errors.Is(err, instances.ErrOwnerQuotaLimit), errors.Is(err, instances.ErrDeleting):
		writeError(w, http.StatusConflict, err)
	default:
		var presetErr instances.EgressPresetSelectionError
		if errors.As(err, &presetErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var envProxyErr instances.ProxyEnvironmentConflictError
		if errors.As(err, &envProxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var proxyErr instances.EgressProxyPreferenceError
		if errors.As(err, &proxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var fgErr *instances.FieldGatedError
		if errors.As(err, &fgErr) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "fields": fgErr.Fields})
			return
		}
		if err != nil {
			var pending *instances.CreatePendingError
			if errors.As(err, &pending) {
				status := createPendingStatus(pending)
				stuck := pending.Cause.Error()
				if pending.Stuck != "" {
					stuck = pending.Stuck
				}
				message := fmt.Sprintf("instance was created and the controller is retrying; stuck: %s", stuck)
				writeJSON(w, status, map[string]any{"error": message, "instanceExists": true, "retrying": true, "instance": pending.Instance})
				return
			}
			writeError(w, http.StatusBadRequest, err)
			return
		}
		s.writeInstance(w, r, acceptedOr(r, http.StatusCreated), inst)
	}
}

func createPendingStatus(err *instances.CreatePendingError) int {
	if err != nil && err.Timeout {
		return http.StatusGatewayTimeout
	}
	return http.StatusInternalServerError
}

// handleCheckCreate runs only Create's read-only pre-flight checks (see
// Provisioner.CheckCreateAvailable) -- the create-instance dialog awaits
// this before closing itself, so a fast rejection (name taken, an invalid
// clone plan) shows up with the
// dialog still open and the admin's typed fields intact, rather than only
// surfacing ~10-15s later via the real (backgrounded) Create's own error.
// Same status-code mapping as handleCreate for the errors they share;
// never itself touches the cluster, so no case here needs a 500.
//
// Success returns 200 with a JSON body {"warnings": [...]} (issue #106).
// Warnings (hostname conflicts) are informational and don't block creation.
// An empty warnings array means clean.
func (s *Server) handleCheckCreate(w http.ResponseWriter, r *http.Request) {
	req, ok := s.decodeCreateRequest(w, r)
	if !ok {
		return
	}
	if !s.validateAndNormalizeChildren(w, r, req.Capabilities, identityFromContext(r.Context()).Subject) {
		return
	}
	if !s.checkInstanceKeyTemplateCreate(w, r, req) {
		return
	}
	if !s.validateBuildEgressOverride(w, r, req.Capabilities) {
		return
	}
	if id := identityFromContext(r.Context()); id.APIKeyScope == "instance" {
		if !rejectChildPodLabels(w, id, req) {
			return
		}
		req.ParentID = id.Instance
		if !s.applyChildEgressPolicy(w, r, &req) {
			return
		}
	}
	if resolveCredentialRequestNames(w, r, s.creds, nil, &req.SSHCredentialID, &req.SSHCredentialName, &req.EnvCredentialIDs, &req.EnvCredentialNames, &req.DockerConfigCredentialIDs, &req.DockerConfigCredentialNames, &req.FileCredentialIDs, &req.FileCredentialNames) != nil {
		return
	}

	warnings, err := s.provisioner.CheckCreateAvailable(r.Context(), req)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings.Warnings, "proxyVariables": warnings.ProxyVariables, "proxyPresetWarnings": warnings.ProxyPresetWarnings})
	case errors.Is(err, instances.ErrAlreadyExists), errors.Is(err, instances.ErrNamespaceTaken), errors.Is(err, instances.ErrSandboxNamespaceExists), errors.Is(err, instances.ErrChildLimit), errors.Is(err, instances.ErrOwnerQuotaLimit), errors.Is(err, instances.ErrDeleting):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrAgentQuotaRead):
		writeError(w, http.StatusInternalServerError, err)
	default:
		var presetErr instances.EgressPresetSelectionError
		if errors.As(err, &presetErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var envProxyErr instances.ProxyEnvironmentConflictError
		if errors.As(err, &envProxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var proxyErr instances.EgressProxyPreferenceError
		if errors.As(err, &proxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var fgErr *instances.FieldGatedError
		if errors.As(err, &fgErr) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "fields": fgErr.Fields})
			return
		}
		writeError(w, http.StatusBadRequest, err)
	}
}

// handleCheckUpdate runs only Update's read-only pre-flight checks
// (hostname conflicts only, issue #106). The edit dialog calls this on
// Save before committing the change. Returns 200 with warnings (hostname
// conflicts) that don't block the save but require a second click.
func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req instances.UpdateRequest
	if err := decodeInstanceRequest(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !rejectInstanceKeyProxyUpdate(w, r, req) {
		return
	}
	if req.Capabilities != nil && !s.validateAndNormalizeChildren(w, r, req.Capabilities, spec.Owner) {
		return
	}
	if req.Capabilities != nil && !s.validateAttachedSandboxSets(w, r, req.Capabilities) {
		return
	}
	if !s.validateBuildEgressOverride(w, r, req.Capabilities) {
		return
	}
	sshID, sshName := stringValue(req.SSHCredentialID), stringValue(req.SSHCredentialName)
	if resolveCredentialRequestNames(w, r, s.creds, attachedCredentialIDs(spec), &sshID, &sshName, &req.EnvCredentialIDs, &req.EnvCredentialNames, &req.DockerConfigCredentialIDs, &req.DockerConfigCredentialNames, &req.FileCredentialIDs, &req.FileCredentialNames) != nil {
		return
	}
	if req.SSHCredentialID != nil || req.SSHCredentialName != nil {
		req.SSHCredentialID = &sshID
		req.SSHCredentialName = nil
	}

	warnings, err := s.provisioner.CheckUpdateAvailable(r.Context(), spec.ID, req)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		var envProxyErr instances.ProxyEnvironmentConflictError
		if errors.As(err, &envProxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var proxyErr instances.EgressProxyPreferenceError
		if errors.As(err, &proxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var fgErr *instances.FieldGatedError
		if errors.As(err, &fgErr) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "fields": fgErr.Fields})
			return
		}
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings.Warnings, "proxyVariables": warnings.ProxyVariables, "proxyPresetWarnings": warnings.ProxyPresetWarnings})
	}
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req instances.UpdateRequest
	if err := decodeInstanceRequest(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !rejectInstanceKeyProxyUpdate(w, r, req) {
		return
	}
	if req.Capabilities != nil && !s.validateAndNormalizeChildren(w, r, req.Capabilities, spec.Owner) {
		return
	}
	if !s.validateBuildEgressOverride(w, r, req.Capabilities) {
		return
	}
	sshID, sshName := stringValue(req.SSHCredentialID), stringValue(req.SSHCredentialName)
	if resolveCredentialRequestNames(w, r, s.creds, attachedCredentialIDs(spec), &sshID, &sshName, &req.EnvCredentialIDs, &req.EnvCredentialNames, &req.DockerConfigCredentialIDs, &req.DockerConfigCredentialNames, &req.FileCredentialIDs, &req.FileCredentialNames) != nil {
		return
	}
	if req.SSHCredentialID != nil || req.SSHCredentialName != nil {
		req.SSHCredentialID = &sshID
		req.SSHCredentialName = nil
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Update(ctx, spec.ID, req, waitRequested(r))
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrSandboxNamespaceExists), errors.Is(err, instances.ErrSandboxNamespaceTerminating), errors.Is(err, instances.ErrProvisioning), errors.Is(err, instances.ErrBackupInProgress):
		writeError(w, http.StatusConflict, err)
	default:
		var envProxyErr instances.ProxyEnvironmentConflictError
		if errors.As(err, &envProxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var presetErr instances.EgressPresetSelectionError
		if errors.As(err, &presetErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var proxyErr instances.EgressProxyPreferenceError
		if errors.As(err, &proxyErr) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var fgErr *instances.FieldGatedError
		if errors.As(err, &fgErr) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "fields": fgErr.Fields})
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		s.writeInstance(w, r, acceptedOr(r, http.StatusOK), inst)
	}
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Restart(ctx, spec.ID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrRestartTaskMode), errors.Is(err, instances.ErrProvisioning), errors.Is(err, instances.ErrInstanceStopped):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusOK, inst)
	}
}

func (s *Server) handleResetBuildCache(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if r.URL.Query().Get("confirm") != "true" {
		writeJSON(w, http.StatusOK, map[string]string{"description": "Empties the build cache. Running builds fail. The agent pod is not restarted. A Retain persistent volume is left Released."})
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()
	inst, err := s.provisioner.ResetBuildCache(ctx, spec.ID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrBuildCacheUnavailable), errors.Is(err, instances.ErrBuildCacheResetting), errors.Is(err, instances.ErrRestoreHold), errors.Is(err, instances.ErrNotDeployed):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusAccepted, inst)
	}
}

// handleRestartProcess restarts only the agent web process inside a running
// pod without replacing the pod (#1018). Falls back to 409 when the pod
// has the old entrypoint, is not a web agent, or has a pending restart.
func (s *Server) handleRestartProcess(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.RestartProcess(ctx, spec.ID)
	switch {
	case err == nil:
		s.writeInstance(w, r, http.StatusOK, inst)
	default:
		var prun *instances.ProcessRestartUnavailable
		if errors.As(err, &prun) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": prun.Error(), "code": "processRestartUnavailable", "reason": prun.Reason})
		} else if errors.Is(err, instances.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
	}
}

// handleRerun starts a new run of a finished task-mode instance (issue #194).
func (s *Server) handleRerun(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req instances.RerunRequest
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Rerun(ctx, spec.ID, req)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrRerunNotTask):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, instances.ErrInvalidTaskHandoffRequest):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, instances.ErrProvisioning), errors.Is(err, instances.ErrRerunTaskRunning), errors.Is(err, instances.ErrConflict), errors.Is(err, instances.ErrWorkspaceConflict):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusAccepted, inst)
	}
}

// handleUpdateInstance re-renders the instance with current chart/settings
// without changing the stored spec (#240). Optional ?restart=true runs
// the normal Restart after a successful apply.
func (s *Server) handleUpdateInstance(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	restart := r.URL.Query().Get("restart") == "true"

	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.UpdateInstance(ctx, spec.ID, restart)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrProvisioning):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrFollowedToolboxImageRequirements):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusOK, inst)
	}
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Backup != nil {
		// The backup stops and starts the agent itself (#1076).
		writeError(w, http.StatusConflict, instances.ErrBackupInProgress)
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Stop(ctx, spec.ID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrStopTaskMode), errors.Is(err, instances.ErrStopProvisioning), errors.Is(err, instances.ErrAlreadyStopped):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusAccepted, inst)
	}
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Backup != nil {
		// The backup stops and starts the agent itself (#1076).
		writeError(w, http.StatusConflict, instances.ErrBackupInProgress)
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	inst, err := s.provisioner.Start(ctx, spec.ID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrStopTaskMode), errors.Is(err, instances.ErrStopProvisioning), errors.Is(err, instances.ErrAlreadyRunning):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		s.writeInstance(w, r, http.StatusAccepted, inst)
	}
}

func (s *Server) handleStopPreview(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	preview, err := s.provisioner.StopPreview(r.Context(), *spec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// UpdateAllResponse is the bulk result of POST /api/instances/update-all.
type UpdateAllResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Updated bool   `json:"updated"`
	Skipped bool   `json:"skipped,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Error   string `json:"error,omitempty"`
}

type UpdateAllResponse struct {
	Results []UpdateAllResult `json:"results"`
	Updated int               `json:"updated"`
	Skipped int               `json:"skipped"`
	Errors  int               `json:"errors"`
}

// handleUpdateAll re-renders all outdated instances sequentially,
// continuing past failures (#240). Admins see all; users see their own.
func (s *Server) handleUpdateAll(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	specs, err := s.provisioner.List(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// Filter to authorized + outdated only (updateAvailable or skillsOutdated).
	actor := instances.ActorFrom(ctx)
	role := roleFromContext(ctx)
	var outdated []*instances.StoredSpec
	imageChanges := make(map[string]*instances.AgentImageChange)
	for _, inst := range specs {
		if !isUpdateAllCandidate(inst) {
			continue
		}
		stored, err := s.provisioner.GetStoredSpecByID(ctx, inst.Spec.ID)
		if err != nil {
			continue
		}
		outdated = append(outdated, stored)
		imageChanges[stored.ID] = inst.AgentImageChange
	}
	outdated = filterUpdateAllSpecs(outdated, role, actor)
	skipOpenCodeUpgrade := r.URL.Query().Get("skipOpencodeV1ToV2") == "true"
	response := runUpdateAllWithImageChangeSkip(ctx, outdated, r.URL.Query().Get("restart") == "true", skipOpenCodeUpgrade, imageChanges, s.provisioner.UpdateInstance)
	writeJSON(w, http.StatusOK, response)
}

func isUpdateAllCandidate(inst *instances.Instance) bool {
	return inst != nil && (inst.UpdateAvailable != nil || len(inst.SkillsOutdated) > 0)
}

func filterUpdateAllSpecs(specs []*instances.StoredSpec, role, actor string) []*instances.StoredSpec {
	if role == "admin" {
		return specs
	}
	filtered := make([]*instances.StoredSpec, 0, len(specs))
	for _, spec := range specs {
		if instances.EffectiveOwner(spec.Owner) == instances.EffectiveOwner(actor) {
			filtered = append(filtered, spec)
		}
	}
	return filtered
}

func runUpdateAll(ctx context.Context, specs []*instances.StoredSpec, restart bool, update func(context.Context, string, bool) (*instances.Instance, error)) UpdateAllResponse {
	return runUpdateAllWithImageChangeSkip(ctx, specs, restart, false, nil, update)
}

func runUpdateAllWithImageChangeSkip(ctx context.Context, specs []*instances.StoredSpec, restart, skipOpenCodeUpgrade bool, changes map[string]*instances.AgentImageChange, update func(context.Context, string, bool) (*instances.Instance, error)) UpdateAllResponse {
	response := UpdateAllResponse{Results: make([]UpdateAllResult, 0, len(specs))}
	for _, spec := range specs {
		if skipOpenCodeUpgrade && changes[spec.ID] != nil && changes[spec.ID].Warning != nil && changes[spec.ID].Warning.Code == "opencode-v1-to-v2" {
			response.Skipped++
			response.Results = append(response.Results, UpdateAllResult{ID: spec.ID, Name: spec.Name, Skipped: true, Reason: "OpenCode 1.x to 2.x"})
			continue
		}
		if spec.Mode == "task" || spec.Deleting || spec.Provisioning {
			response.Skipped++
			reason := "task mode"
			if spec.Deleting {
				reason = "deleting"
			} else if spec.Provisioning {
				reason = "provisioning"
			}
			response.Results = append(response.Results, UpdateAllResult{
				ID: spec.ID, Name: spec.Name, Skipped: true, Reason: reason,
			})
			continue
		}
		inst, err := update(ctx, spec.ID, restart)
		if err != nil {
			response.Errors++
			response.Results = append(response.Results, UpdateAllResult{
				ID: spec.ID, Name: spec.Name, Updated: false, Error: err.Error(),
			})
			continue
		}
		response.Updated++
		response.Results = append(response.Results, UpdateAllResult{
			ID: spec.ID, Name: inst.Spec.Name, Updated: true,
		})
	}
	return response
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	// Requires an explicit confirmation query param -- a bare DELETE from a
	// stray client/script shouldn't be enough to drop an instance's PVCs
	// (session history, workspace repos) with no recovery path. The UI's
	// delete button is expected to prompt the admin and only then send
	// ?confirm=true.
	if r.URL.Query().Get("confirm") != "true" {
		writeError(w, http.StatusBadRequest, errors.New("pass ?confirm=true to delete an instance -- this permanently deletes its namespace and all PVCs"))
		return
	}

	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()

	var inst *instances.Instance
	var err error
	if spec.ParentID == "" {
		inst, err = s.provisioner.DeleteParentCascade(ctx, *spec, waitRequested(r), func(child instances.StoredSpec, deleteErr error) {
			if deleteErr == nil && s.metrics != nil {
				s.metrics.DropRecent(child.ID)
			}
			if s.auditLogger == nil {
				return
			}
			status := http.StatusAccepted
			if deleteErr != nil {
				status = http.StatusInternalServerError
				if errors.Is(deleteErr, instances.ErrDeletionProtected) || errors.Is(deleteErr, instances.ErrProtectedChildren) {
					status = http.StatusConflict
				}
			}
			rec := AuditRecord{RequestID: requestIDFromContext(r.Context()), Client: r.RemoteAddr, Action: "delete", Status: status, ParentID: spec.ID}
			rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = "system:cascade", "system", "internal"
			rec.Target.Kind, rec.Target.Name, rec.Target.ID, rec.Target.Owner = "instance", child.Name, child.ID, spec.Owner
			s.auditLogger.Log(rec)
		})
	} else {
		inst, err = s.provisioner.Delete(ctx, *spec, waitRequested(r))
	}
	if err == nil {
		if s.metrics != nil {
			s.metrics.DropRecent(spec.ID)
		}
		// The browser proxy caches a login per instance ID, pointing at
		// that instance's namespace. A later instance re-using the name
		// gets a different (random) namespace, so drop the stale entry.
		s.browserAuthMu.Lock()
		delete(s.browserAuth, spec.ID)
		s.browserAuthMu.Unlock()
	}
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrDeletionProtected):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrProtectedChildren):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	case waitRequested(r) || inst == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		s.writeInstance(w, r, http.StatusAccepted, inst)
	}
}

func (s *Server) handleSetDeletionProtection(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, errors.New("enabled is required"))
		return
	}
	actor := identityFromContext(r.Context()).Subject
	err := s.provisioner.SetDeletionProtection(r.Context(), spec.ID, *req.Enabled, actor)
	if err != nil {
		switch {
		case errors.Is(err, instances.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, instances.ErrDeleting):
			writeError(w, http.StatusConflict, err)
		case apierrors.IsConflict(err), errors.Is(err, instances.ErrConflict):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	log.Printf("audit: deletion protection actor=%q instance=%q enabled=%t", actor, spec.ID, *req.Enabled)
	inst, err := s.provisioner.GetByID(r.Context(), spec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.writeInstance(w, r, http.StatusOK, inst)
}

// handleSaveConfig execs into a running instance and saves its config
// (login + session history) onto AgentHive's own saved-configs PVC --
// see instances.Provisioner.SaveConfig and issue #3. "name" in the
// request body is the saved config's own name, defaulting to the
// instance's name if omitted; it's independent of (and may outlive) the
// instance it was saved from.
func (s *Server) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}

	cfg, err := s.provisioner.SaveConfig(r.Context(), spec.ID, req.Name, identityFromContext(r.Context()).Subject)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrPodNotRunning):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrSavedConfigAlreadyExists):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusCreated, cfg)
	}
}

func (s *Server) handleTransferOwner(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req struct {
		Owner string `json:"owner"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Owner == "" {
		writeError(w, http.StatusBadRequest, errors.New("owner is required"))
		return
	}
	if err := s.validateOwnerSubject(req.Owner); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	inst, err := s.provisioner.TransferOwner(r.Context(), spec.ID, req.Owner)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrAlreadyExists):
		writeError(w, http.StatusConflict, errors.New("the target user already has an instance with this name"))
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		if s.chat != nil {
			_ = s.chat.UpdateAgent(r.Context(), inst.Spec.ID, inst.Spec.Name, inst.Spec.Owner)
		}
		s.writeInstance(w, r, http.StatusOK, inst)
	}
}

func (s *Server) handleListSavedConfigs(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		role = "user"
	}
	list, err := s.provisioner.ListSavedConfigs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if role != "admin" {
		var filtered []instances.SavedConfig
		for _, cfg := range list {
			if instances.EffectiveOwner(cfg.Owner) == instances.EffectiveOwner(id.Subject) {
				filtered = append(filtered, cfg)
			}
		}
		list = filtered
	}
	if list == nil {
		list = []instances.SavedConfig{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleDeleteSavedConfig(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.savedConfigFor(w, r, false)
	if !ok {
		return
	}
	err := s.provisioner.DeleteSavedConfig(r.Context(), cfg.ID)
	switch {
	case errors.Is(err, instances.ErrEditSessionOpen):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// credentialResponse is a library credential plus the instances it's
// attached to, so the Credentials page can show "used by" and disable
// Delete up front (issue #101). Metadata only, never values.
type credentialResponse struct {
	credentials.Credential
	NeedsValue      bool     `json:"needsValue"`
	UsedBy          []string `json:"usedBy"`
	UsedByTemplates []string `json:"usedByTemplates"`
	UsedBySettings  []string `json:"usedBySettings,omitempty"`
}

func (s *Server) handleListCredentials(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	requestContext := r.Context()
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		role = "user"
		requestContext = actor.WithRole(requestContext, "user")
	}
	pullCandidates := r.URL.Query().Get("pullCandidates") == "true"
	attachable := r.URL.Query().Get("attachable") == "true"
	if pullCandidates && attachable {
		writeError(w, http.StatusBadRequest, errors.New("attachable and pullCandidates cannot be combined"))
		return
	}
	if pullCandidates && role != "admin" {
		writeError(w, http.StatusForbidden, errors.New("pull credential candidates require admin"))
		return
	}
	var list []credentials.Credential
	var err error
	if pullCandidates || attachable && id.Via == "api-key" && id.APIKeyScope == "instance" {
		// Attach validation uses the authenticated role from the request. An
		// admin-owned instance key can attach any credential its admin owner
		// can attach, including unowned credentials, so keep this picker list
		// aligned with that validation rule.
		listContext := requestContext
		if attachable && id.Via == "api-key" && id.APIKeyScope == "instance" {
			listContext = r.Context()
		}
		list, err = s.creds.List(listContext)
	} else {
		list, err = s.creds.List(requestContext, instances.EffectiveOwner(id.Subject))
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if attachable {
		accessContext := requestContext
		if id.Via == "api-key" && id.APIKeyScope == "instance" {
			accessContext = r.Context()
		}
		accessible, accessErr := s.creds.AccessibleCredentialIDs(accessContext, instances.EffectiveOwner(id.Subject))
		if accessErr != nil {
			writeError(w, http.StatusInternalServerError, accessErr)
			return
		}
		allowed := make(map[string]bool, len(accessible))
		for _, credentialID := range accessible {
			allowed[credentialID] = true
		}
		filtered := list[:0]
		for _, credential := range list {
			if allowed[credential.ID] {
				filtered = append(filtered, credential)
			}
		}
		list = filtered
	}
	usage, err := s.credentialReferenceUsage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	visibleInstances, err := s.provisioner.ListStoredSpecs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	visibleNames := map[string]bool{}
	for _, inst := range visibleInstances {
		if role == "admin" || instances.EffectiveOwner(inst.Owner) == instances.EffectiveOwner(id.Subject) {
			visibleNames[inst.Name] = true
		}
	}
	out := make([]credentialResponse, 0, len(list))
	for _, c := range list {
		if kind := r.URL.Query().Get("kind"); kind != "" && string(c.Kind) != kind {
			continue
		}
		if pullCandidates {
			if c.Kind != credentials.KindRegistry {
				continue
			}
			if s.adminOwnedPullCredential(r.Context(), c.ID) != nil {
				continue
			}
		}
		usedBy := make([]string, 0, len(usage.Credentials[c.ID]))
		usedBySettings := make([]string, 0)
		if len(usage.Credentials[c.ID]) == 0 {
			usedBy = make([]string, 0, len(usage.Credentials[c.Name]))
			for _, name := range usage.Credentials[c.Name] {
				if visibleNames[name] {
					usedBy = append(usedBy, name)
				}
			}
		} else {
			for _, name := range usage.Credentials[c.ID] {
				if isCredentialSettingReference(name) {
					if role == "admin" {
						usedBySettings = append(usedBySettings, name)
					}
				} else if visibleNames[name] {
					usedBy = append(usedBy, name)
				}
			}
		}

		usedByTemplates := append([]string{}, usage.TemplateCredentials[c.ID]...)
		out = append(out, credentialResponse{Credential: c, NeedsValue: c.NeedsValue, UsedBy: usedBy, UsedByTemplates: usedByTemplates, UsedBySettings: usedBySettings})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateCredential(w http.ResponseWriter, r *http.Request) {
	var req credentials.CreateRequest
	body, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		writeError(w, http.StatusBadRequest, readErr)
		return
	}
	if err := rejectDuplicateEnvKeys(body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Shared && roleFromContext(r.Context()) != "admin" {
		writeError(w, http.StatusForbidden, errors.New("sharing credentials requires admin"))
		return
	}

	cred, err := s.creds.Create(r.Context(), req)
	switch {
	case errors.Is(err, credentials.ErrAlreadyExists):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusCreated, cred)
	}
}

func (s *Server) handleUpdateCredential(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.credentialFor(w, r, true)
	if !ok {
		return
	}
	var req credentials.UpdateRequest
	before, _, _ := s.creds.CredentialByID(r.Context(), cred.ID)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := rejectDuplicateEnvKeys(body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.creds.Update(r.Context(), cred.ID, req)
	switch {
	case errors.Is(err, credentials.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		if updated.Kind == credentials.KindFile {
			rerender := before.EnvVar != updated.EnvVar || before.FileName != updated.FileName
			updated.SyncFailures = s.provisioner.SyncFileCredential(r.Context(), updated.ID, rerender)
			writeJSON(w, http.StatusOK, updated)
		} else if updated.Kind == credentials.KindRegistry {
			updated.SyncFailures = s.provisioner.SyncRegistryPullCredential(r.Context(), updated.ID)
			writeJSON(w, http.StatusOK, updated)
		} else {
			writeJSON(w, http.StatusOK, updated)
		}
	}
}

func rejectDuplicateEnvKeys(body []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil
	}
	raw, ok := top["envValues"]
	if !ok || string(raw) == "null" {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := tok.(string)
		if !ok {
			return errors.New("invalid envValues object")
		}
		if seen[key] {
			return fmt.Errorf("duplicate env key %q", key)
		}
		seen[key] = true
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return err
		}
	}
	_, err := d.Token()
	return err
}

func (s *Server) handleShareCredential(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.credentialFor(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Shared bool `json:"shared"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.creds.SetShared(r.Context(), cred.ID, req.Shared)
	switch {
	case errors.Is(err, credentials.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil && strings.Contains(err.Error(), "only unowned"):
		writeError(w, http.StatusForbidden, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, updated)
	}
}

func (s *Server) handleDeleteCredential(w http.ResponseWriter, r *http.Request) {
	cred, ok := s.credentialFor(w, r, true)
	if !ok {
		return
	}

	// A credential can be attached to any number of instances (that's the
	// whole point of the library) -- deleting it out from under them would
	// only break their *next* Update (applyCredentials would fail to
	// resolve a name that's gone), not anything running right now, but
	// that's still a confusing way to find out. Block the delete and name
	// which instances are in the way instead.
	usage, err := s.credentialReferenceUsage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	inUse := usage.Credentials[cred.ID]
	templates := usage.TemplateCredentials[cred.ID]
	if len(inUse) > 0 || len(templates) > 0 || usage.HiddenTemplateCredentials[cred.ID] > 0 {
		agents, settings := splitCredentialReferences(inUse)
		message := credentialUsageConflictMessage(agents, settings)
		if len(templates) > 0 {
			if message != "" {
				message += "; "
			}
			message += "used by templates: " + strings.Join(templates, ", ")
		}
		if hidden := usage.HiddenTemplateCredentials[cred.ID]; hidden > 0 {
			if message != "" {
				message += "; "
			}
			message += fmt.Sprintf("and %d other template(s)", hidden)
		}
		writeError(w, http.StatusConflict, fmt.Errorf("%s", message))
		return
	}

	err = s.creds.Delete(r.Context(), cred.ID)
	switch {
	case errors.Is(err, credentials.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type CustomSkillResponse struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Body        string   `json:"body"`
	ContentHash string   `json:"contentHash"`
	CreatedAt   string   `json:"createdAt"`
	ShowOnHive  bool     `json:"showOnHive"`
	HiveLabel   string   `json:"hiveLabel"`
	UsedBy      []string `json:"usedBy"`
	OutdatedIn  []string `json:"outdatedIn"`
}

type createCustomSkillRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	instances.SkillHiveDisplay
}

type updateCustomSkillRequest struct {
	Description string `json:"description"`
	Body        string `json:"body"`
	instances.SkillHiveDisplay
}

func (s *Server) handleListCustomSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := s.customSkills.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	responses, err := s.customSkillResponses(r.Context(), skills)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, responses)
}

func (s *Server) handleCreateCustomSkill(w http.ResponseWriter, r *http.Request) {
	var req createCustomSkillRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	skill, err := s.customSkills.Create(r.Context(), req.Name, req.Description, req.Body, req.SkillHiveDisplay)
	switch {
	case errors.Is(err, instances.ErrCustomSkillAlreadyExists):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		response, err := s.customSkillResponse(r.Context(), skill)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusCreated, response)
	}
}

func (s *Server) handleGetCustomSkill(w http.ResponseWriter, r *http.Request) {
	skill, err := s.customSkills.Get(r.Context(), r.PathValue("name"))
	switch {
	case errors.Is(err, instances.ErrCustomSkillNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		response, err := s.customSkillResponse(r.Context(), skill)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func (s *Server) handleUpdateCustomSkill(w http.ResponseWriter, r *http.Request) {
	var req updateCustomSkillRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	skill, err := s.customSkills.Update(r.Context(), r.PathValue("name"), req.Description, req.Body, req.SkillHiveDisplay)
	switch {
	case errors.Is(err, instances.ErrCustomSkillNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		response, err := s.customSkillResponse(r.Context(), skill)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func (s *Server) handleDeleteCustomSkill(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if s.templateClient != nil {
		var templates v1alpha1.AgentTemplateList
		if err := s.templateClient.List(r.Context(), &templates, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		used := []string{}
		for _, tpl := range templates.Items {
			var create instances.CreateRequest
			if json.Unmarshal(tpl.Spec.Instance.Raw, &create) == nil {
				for _, skill := range create.CustomSkills {
					if skill == name {
						used = append(used, tpl.Spec.Name)
						break
					}
				}
			}
		}
		if len(used) > 0 {
			writeError(w, http.StatusConflict, fmt.Errorf("still referenced by template(s): %s", strings.Join(used, ", ")))
			return
		}
	}
	inUse, err := s.provisioner.DeleteCustomSkill(r.Context(), name)
	switch {
	case errors.Is(err, instances.ErrCustomSkillNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	case len(inUse) > 0:
		writeError(w, http.StatusConflict, fmt.Errorf("still attached to instance(s): %v -- detach it from each first", inUse))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) customSkillResponses(ctx context.Context, skills []*instances.CustomSkill) ([]CustomSkillResponse, error) {
	usedByMap, outdatedMap, err := s.provisioner.SkillUsageAll(ctx)
	if err != nil {
		return nil, err
	}
	responses := make([]CustomSkillResponse, 0, len(skills))
	for _, skill := range skills {
		ub := usedByMap[skill.Name]
		if ub == nil {
			ub = []string{}
		}
		oi := outdatedMap[skill.Name]
		if oi == nil {
			oi = []string{}
		}
		responses = append(responses, CustomSkillResponse{
			Name:        skill.Name,
			Description: skill.Description,
			Body:        skill.Body,
			ContentHash: skill.ContentHash,
			CreatedAt:   skill.CreatedAt.Format(time.RFC3339),
			ShowOnHive:  skill.ShowOnHive,
			HiveLabel:   skill.HiveLabel,
			UsedBy:      ub,
			OutdatedIn:  oi,
		})
	}
	return responses, nil
}

func (s *Server) customSkillResponse(ctx context.Context, skill *instances.CustomSkill) (CustomSkillResponse, error) {
	usedBy, outdatedIn, err := s.provisioner.SkillUsage(ctx, skill.Name)
	if err != nil {
		return CustomSkillResponse{}, err
	}
	return CustomSkillResponse{
		Name:        skill.Name,
		Description: skill.Description,
		Body:        skill.Body,
		ContentHash: skill.ContentHash,
		CreatedAt:   skill.CreatedAt.Format(time.RFC3339),
		ShowOnHive:  skill.ShowOnHive,
		HiveLabel:   skill.HiveLabel,
		UsedBy:      usedBy,
		OutdatedIn:  outdatedIn,
	}, nil
}

func (s *Server) handleGetAgentDefaults(w http.ResponseWriter, r *http.Request) {
	defaults, err := s.agentSettings.GetAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, defaults)
}

// handleSetAgentDefaults saves an image-repository/tag override for one or
// more agent types in a single call -- the Settings panel sends back every
// row it showed (DisplayName is accepted but ignored; only Repository/Tag
// are ever written). Each entry is validated and saved independently, so
// one bad agentType in the body doesn't block the others.
func (s *Server) handleSetAgentDefaults(w http.ResponseWriter, r *http.Request) {
	var req []instances.AgentImageDefault
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	for _, entry := range req {
		if err := s.agentSettings.Set(r.Context(), entry.AgentType, entry.Repository, entry.Tag); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s: %w", entry.AgentType, err))
			return
		}
	}

	defaults, err := s.agentSettings.GetAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, defaults)
}

func (s *Server) handleGetAgentResourceDefaults(w http.ResponseWriter, r *http.Request) {
	defaults, err := s.agentSettings.GetAllResourceDefaults(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, defaults)
}

// handleSetAgentResourceDefaults saves a CPU/memory override for one or
// more agent types in a single call -- same convention as
// handleSetAgentDefaults: the Settings panel sends back every row it
// showed, each entry validated and saved independently.
func (s *Server) handleSetAgentResourceDefaults(w http.ResponseWriter, r *http.Request) {
	var req []instances.AgentResourceDefaultRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	for _, entry := range req {
		if err := s.agentSettings.PatchDefinitionResourceDefaults(r.Context(), entry.AgentType, entry); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s: %w", entry.AgentType, err))
			return
		}
	}

	s.handleGetAgentResourceDefaults(w, r)
}

func (s *Server) handleGetAgentImageOverrides(w http.ResponseWriter, r *http.Request) {
	all, err := s.agentSettings.GetAgentDefinitionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := map[string]instances.AgentDefinitionImage{}
	for id, entry := range all {
		if entry.Image != nil {
			out[id] = *entry.Image
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutAgentImageOverride(w http.ResponseWriter, r *http.Request) {
	var image instances.AgentDefinitionImage
	if err := decodeJSON(r, &image); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if image.CredentialID != "" {
		if err := s.adminOwnedPullCredential(r.Context(), image.CredentialID); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	if err := s.agentSettings.SetDefinitionImageOverride(r.Context(), instances.AgentType(r.PathValue("definitionID")), &image); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	log.Printf("audit: agent image override set actor=%q definition=%q build=%q", identityFromContext(r.Context()).Subject, r.PathValue("definitionID"), image.BuildID)
	s.handleGetAgentImageOverrides(w, r)
}

func (s *Server) handleDeleteAgentImageOverride(w http.ResponseWriter, r *http.Request) {
	id := instances.AgentType(r.PathValue("definitionID"))
	if err := s.agentSettings.SetDefinitionImageOverride(r.Context(), id, nil); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	log.Printf("audit: agent image override removed actor=%q definition=%q", identityFromContext(r.Context()).Subject, id)
	s.handleGetAgentImageOverrides(w, r)
}

func (s *Server) handleListHarnessToolImages(w http.ResponseWriter, r *http.Request) {
	images, etag, err := s.agentSettings.GetHarnessToolImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("ETag", etag)
	writeJSON(w, http.StatusOK, images)
}

// handleSetHarnessToolImages replaces the whole catalog in one call -- the
// Harness page always sends back the full list it's showing, same
// convention as handleSetLLMEndpoints. A bad entry (missing name/
// repository/tag, duplicate name, not exactly one default) is a 400, not
// a 500: it's a validation problem with the request, not a cluster-side
// failure. Accepts If-Match for conditional writes (issue #1355);
// returns 412 Precondition Failed when the catalog has changed since
// the client last read it.
func (s *Server) handleSetHarnessToolImages(w http.ResponseWriter, r *http.Request) {
	var req []struct {
		ID             string   `json:"id,omitempty"`
		Name           string   `json:"name"`
		Repository     string   `json:"repository"`
		Tag            string   `json:"tag"`
		PullCredential string   `json:"pullCredential,omitempty"`
		Description    string   `json:"description"`
		IsDefault      bool     `json:"isDefault"`
		SourceBuild    string   `json:"sourceBuild,omitempty"`
		Tools          []string `json:"tools,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ifMatchStr := r.Header.Get("If-Match")
	var ifMatch *string
	if ifMatchStr != "" {
		ifMatch = &ifMatchStr
	}

	existing, currentETag, err := s.agentSettings.GetHarnessToolImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Check If-Match before any other validation so that a stale list
	// gets 412 instead of confusing errors about entries it never saw.
	if ifMatch != nil && !instances.MatchETag(*ifMatch, currentETag) {
		writeError(w, http.StatusPreconditionFailed, fmt.Errorf("toolbox catalog has changed; re-read and retry"))
		return
	}
	oldCredentials := map[string]string{}
	byID := map[string]instances.HarnessToolImage{}
	byName := map[string]instances.HarnessToolImage{}
	for _, image := range existing {
		oldCredentials[image.Name] = image.PullCredential
		byID[image.ID] = image
		byName[image.Name] = image
	}
	seenIDs := map[string]bool{}
	requestIDs := make([]string, len(req))
	for i, image := range req {
		if image.ID == "" {
			continue
		}
		if _, ok := byID[image.ID]; !ok {
			writeError(w, http.StatusBadRequest, fmt.Errorf("unknown toolbox image ID %q", image.ID))
			return
		}
		if seenIDs[image.ID] {
			writeError(w, http.StatusBadRequest, fmt.Errorf("duplicate toolbox image ID %q", image.ID))
			return
		}
		seenIDs[image.ID] = true
		requestIDs[i] = image.ID
	}
	for i, image := range req {
		if requestIDs[i] != "" {
			continue
		}
		if previous, ok := byName[image.Name]; ok && !seenIDs[previous.ID] {
			requestIDs[i] = previous.ID
			seenIDs[previous.ID] = true
		}
	}
	images := make([]instances.HarnessToolImage, len(req))
	for i, image := range req {
		id := requestIDs[i]
		if image.PullCredential != oldCredentials[image.Name] {
			if err := s.adminOwnedPullCredential(r.Context(), image.PullCredential); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		}
		images[i] = instances.HarnessToolImage{ID: id, Name: image.Name, Repository: image.Repository, Tag: image.Tag, PullCredential: image.PullCredential, Description: image.Description, IsDefault: image.IsDefault, SourceBuild: image.SourceBuild, Tools: image.Tools}
	}
	retainedIDs := make(map[string]bool, len(images))
	for _, image := range images {
		retainedIDs[image.ID] = true
	}
	removedIDs := map[string]instances.HarnessToolImage{}
	for _, image := range existing {
		if !retainedIDs[image.ID] {
			removedIDs[image.ID] = image
		}
	}
	if len(removedIDs) > 0 {
		visible, err := s.provisioner.ListStoredSpecs(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		blocked := map[string][]string{}
		for _, spec := range visible {
			if spec.FollowedToolboxImageID == "" {
				continue
			}
			if image, ok := removedIDs[spec.FollowedToolboxImageID]; ok {
				blocked[image.Name] = append(blocked[image.Name], spec.Name)
			}
		}
		if len(blocked) > 0 {
			blockedNames := make([]string, 0, len(blocked))
			count := 0
			for name, agents := range blocked {
				sort.Strings(agents)
				blockedNames = append(blockedNames, fmt.Sprintf("%s (agents: %s)", name, strings.Join(agents, ", ")))
				count += len(agents)
			}
			sort.Strings(blockedNames)
			writeError(w, http.StatusConflict, fmt.Errorf("cannot remove toolbox image(s) %s: %d agents still follow them", strings.Join(blockedNames, "; "), count))
			return
		}
	}
	saved, newETag, err := s.agentSettings.SetHarnessToolImages(r.Context(), images, ifMatch)
	if err != nil {
		if err == instances.ErrCatalogChanged {
			writeError(w, http.StatusPreconditionFailed, fmt.Errorf("toolbox catalog has changed; re-read and retry"))
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("ETag", newETag)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleGetHarnessRuntimeImage(w http.ResponseWriter, r *http.Request) {
	img, err := s.agentSettings.GetRuntimeImage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, img)
}

// handleSetHarnessRuntimeImage saves the fleet-wide minimal agent-runtime
// image (issue #102) -- what fills the agent-tools volume of instances
// whose toolbox is off. Empty fields fall back to the chart default.
func (s *Server) handleSetHarnessRuntimeImage(w http.ResponseWriter, r *http.Request) {
	var req instances.RuntimeImage
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	oldRuntime, err := s.agentSettings.GetRuntimeImage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.PullCredential != oldRuntime.PullCredential {
		if err := s.adminOwnedPullCredential(r.Context(), req.PullCredential); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.agentSettings.SetRuntimeImage(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetHarnessRuntimeImage(w, r)
}

func (s *Server) handleGetHarnessCapabilityImages(w http.ResponseWriter, r *http.Request) {
	images, err := s.agentSettings.GetHarnessCapabilityImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, images)
}

// handleSetHarnessCapabilityImages saves the fleet-wide buildkitd/registry/
// code-server images in one call -- the Harness page always sends back
// every field, same convention as handleSetK8sSandboxSettings.
func (s *Server) handleSetHarnessCapabilityImages(w http.ResponseWriter, r *http.Request) {
	var req instances.HarnessCapabilityImages
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	old, err := s.agentSettings.GetHarnessCapabilityImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, pair := range [][2]string{{req.BuildkitPullCredential, old.BuildkitPullCredential}, {req.RegistryPullCredential, old.RegistryPullCredential}, {req.CodeServerPullCredential, old.CodeServerPullCredential}, {req.BrowserPullCredential, old.BrowserPullCredential}, {req.BrowserHeadlessPullCredential, old.BrowserHeadlessPullCredential}} {
		id, previous := pair[0], pair[1]
		if id == previous {
			continue
		}
		if err := s.adminOwnedPullCredential(r.Context(), id); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.agentSettings.SetHarnessCapabilityImages(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetHarnessCapabilityImages(w, r)
}

func (s *Server) handleGetHarnessCapabilityResources(w http.ResponseWriter, r *http.Request) {
	resources, err := s.agentSettings.GetHarnessCapabilityResources(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, resources)
}

// handleSetHarnessCapabilityResources saves the fleet-wide buildkitd/
// registry/code-server CPU/memory sizing in one call -- same convention
// as handleSetHarnessCapabilityImages.
func (s *Server) handleSetHarnessCapabilityResources(w http.ResponseWriter, r *http.Request) {
	var req instances.HarnessCapabilityResources
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetHarnessCapabilityResources(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetHarnessCapabilityResources(w, r)
}

func (s *Server) handleGetHarnessCapabilityLabels(w http.ResponseWriter, r *http.Request) {
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, labels)
}

// handleSetHarnessCapabilityLabels saves the fleet-wide Hive map hex
// labels in one call -- same convention as handleSetHarnessCapabilityImages.
// A label longer than maxHexLabelLen is a 400, not a 500: it's a
// validation problem with the request, not a cluster-side failure.
func (s *Server) handleSetHarnessCapabilityLabels(w http.ResponseWriter, r *http.Request) {
	var req instances.HarnessCapabilityLabels
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetHarnessCapabilityLabels(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetHarnessCapabilityLabels(w, r)
}

func (s *Server) handleGetHarnessSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := s.agentSettings.GetHarnessSkills(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, skills)
}

// handleSetHarnessSkills saves the admin override for each skill's
// SKILL.md text in one call -- the Harness page's Skills tab always sends
// back every skill it's showing, unchanged ones included. An unknown
// skill name is a 400, not a 500: it's a validation problem with the
// request, not a cluster-side failure.
func (s *Server) handleSetHarnessSkills(w http.ResponseWriter, r *http.Request) {
	var req map[string]string
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetHarnessSkills(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetHarnessSkills(w, r)
}

// storageClassSettings is the Settings panel's combined GET response: the
// cluster's available StorageClasses (for the dropdown) plus whichever one
// is currently saved as the fleet-wide override (possibly "", meaning
// "cluster default"), in one round trip.
type storageClassSettings struct {
	StorageClasses   []instances.StorageClassOption `json:"storageClasses"`
	StorageClassName string                         `json:"storageClassName"`
}

func (s *Server) handleGetStorageClassSettings(w http.ResponseWriter, r *http.Request) {
	classes, err := s.agentSettings.ListStorageClasses(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	name, err := s.agentSettings.GetStorageClassName(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, storageClassSettings{StorageClasses: classes, StorageClassName: name})
}

// handleSetStorageClassSettings saves the fleet-wide StorageClass override.
// Takes effect for every instance created from now on (StoredSpec.
// StorageClassName snapshots this at Create time); existing instances keep
// whatever they were created with, since it ends up on an immutable
// StatefulSet field -- see StoredSpec.StorageClassName's doc comment.
func (s *Server) handleSetStorageClassSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StorageClassName string `json:"storageClassName"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetStorageClassName(r.Context(), req.StorageClassName); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetStorageClassSettings(w, r)
}

func (s *Server) handleGetStorageDefaults(w http.ResponseWriter, r *http.Request) {
	defaults, err := s.agentSettings.GetStorageDefaults(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, defaults)
}

func (s *Server) handleSetStorageDefaults(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StorageConfigSize      string  `json:"storageConfigSize"`
		StorageDataSize        string  `json:"storageDataSize"`
		StorageWorkspaceSize   string  `json:"storageWorkspaceSize"`
		TemporaryWorkspaceSize string  `json:"temporaryWorkspaceSize"`
		StorageHomeSize        *string `json:"storageHomeSize"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	current, err := s.agentSettings.GetStorageDefaults(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	value := instances.StorageDefaults{
		StorageConfigSize: req.StorageConfigSize, StorageDataSize: req.StorageDataSize,
		StorageWorkspaceSize: req.StorageWorkspaceSize, TemporaryWorkspaceSize: req.TemporaryWorkspaceSize,
		StorageHomeSize: current.StorageHomeSize,
	}
	if req.StorageHomeSize != nil {
		value.StorageHomeSize = *req.StorageHomeSize
	}
	if err := instances.ValidateStorageDefaults(value); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetStorageDefaults(r.Context(), value); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetStorageDefaults(w, r)
}

// handleListRuntimeClasses lists the cluster's actual RuntimeClasses (see
// AgentSettingsStore.ListRuntimeClasses) for the create/edit-instance
// form's dropdown -- so an admin picks from what's really configured
// (e.g. "gvisor", "kata-qemu") rather than typing a name from memory.
// Unlike the /api/settings/* handlers above, there's no PUT counterpart:
// this isn't a fleet-wide default, just a per-instance field on
// CreateRequest/UpdateRequest.
func (s *Server) handleListRuntimeClasses(w http.ResponseWriter, r *http.Request) {
	classes, err := s.agentSettings.ListRuntimeClasses(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		RuntimeClasses []instances.RuntimeClassOption `json:"runtimeClasses"`
	}{RuntimeClasses: classes})
}

// domainSettings is the Settings panel's GET response for the fleet-wide
// default domain and exposeByDefault flag -- possibly "", meaning no
// suggestion is made.
type npmRegistrySettings struct {
	Registry string `json:"registry"`
}

// handleGetNPMRegistry returns the fleet-wide npm registry used to install
// agent CLIs (#640); "" means npm's default registry.
func (s *Server) handleGetNPMRegistry(w http.ResponseWriter, r *http.Request) {
	registry, err := s.agentSettings.GetNPMRegistry(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, npmRegistrySettings{Registry: registry})
}

// handleSetNPMRegistry saves the fleet-wide npm registry. Agents use it the
// next time their CLI is installed (a new agent, a restart after a version
// change, every task agent run).
func (s *Server) handleSetNPMRegistry(w http.ResponseWriter, r *http.Request) {
	var req npmRegistrySettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := instances.ValidateNPMRegistry(req.Registry); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetNPMRegistry(r.Context(), req.Registry); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetNPMRegistry(w, r)
}

type domainSettings struct {
	Domain                string `json:"domain"`
	ExposeByDefault       bool   `json:"exposeByDefault"`
	SurfaceAuthDefault    string `json:"surfaceAuthDefault"`
	SurfaceAuthAvailable  bool   `json:"surfaceAuthAvailable"`
	SurfaceAuthReasonCode string `json:"surfaceAuthReasonCode,omitempty"`
	SurfaceAuthReason     string `json:"surfaceAuthReason,omitempty"`
}

func (s *Server) handleGetDomainSettings(w http.ResponseWriter, r *http.Request) {
	domain, err := s.agentSettings.GetDomain(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	exposeByDefault, err := s.agentSettings.GetDomainExposeByDefault(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	surfaceAuthDefault, err := s.agentSettings.GetSurfaceAuthDefault(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	available := s.authMode != AuthModeNone && s.publicURL != ""
	code, reason := "", ""
	if s.authMode == AuthModeNone {
		code = "auth-mode-none"
		reason = "AgentHive sign-in is unavailable because authentication is disabled."
	} else if s.publicURL == "" {
		code = "public-url-missing"
		reason = "AgentHive sign-in is unavailable because the public URL is not configured."
	}
	writeJSON(w, http.StatusOK, domainSettings{Domain: domain, ExposeByDefault: exposeByDefault, SurfaceAuthDefault: surfaceAuthDefault, SurfaceAuthAvailable: available, SurfaceAuthReasonCode: code, SurfaceAuthReason: reason})
}

// handleSetDomainSettings saves the fleet-wide default domain and
// exposeByDefault. Changing these settings does not rewrite hostnames
// already assigned to existing instances. An edit that enables a newly
// exposed surface may use the current domain to generate its hostname.
func (s *Server) handleSetDomainSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain             string  `json:"domain"`
		ExposeByDefault    *bool   `json:"exposeByDefault"`
		SurfaceAuthDefault *string `json:"surfaceAuthDefault"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.SurfaceAuthDefault != nil && *req.SurfaceAuthDefault != "agenthive" && *req.SurfaceAuthDefault != "password" {
		writeError(w, http.StatusBadRequest, errors.New("surface auth default must be agenthive or password"))
		return
	}
	if err := s.agentSettings.SetDomain(r.Context(), req.Domain); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.ExposeByDefault != nil {
		if err := s.agentSettings.SetDomainExposeByDefault(r.Context(), *req.ExposeByDefault); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if req.SurfaceAuthDefault != nil {
		if err := s.agentSettings.SetSurfaceAuthDefault(r.Context(), *req.SurfaceAuthDefault); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	s.handleGetDomainSettings(w, r)
}

type agentEgressSettingsResponse struct {
	AgentEgress                string   `json:"agentEgress"`
	Cilium                     bool     `json:"cilium"`
	DefaultBuildEgressPresets  []string `json:"defaultBuildEgressPresets"`
	OwnersMayChangeBuildEgress bool     `json:"ownersMayChangeBuildEgress"`
	EgressProxyMode            string   `json:"egressProxyMode"`
	EgressProxyInstalled       *bool    `json:"egressProxyInstalled,omitempty"`
	EgressProxyRunning         *bool    `json:"egressProxyRunning,omitempty"`
}

func (s *Server) handleGetAgentEgressSettings(w http.ResponseWriter, r *http.Request) {
	setting, cilium, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	defaults, ownersMayChange, err := s.agentSettings.BuildEgressFleetSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	proxyStatus, err := s.egressProxyStatus(r.Context())
	if err != nil {
		log.Printf("read egress proxy deployment status: %v", err)
	}
	response := agentEgressSettingsResponse{AgentEgress: setting.AgentEgress, Cilium: cilium, DefaultBuildEgressPresets: defaults, OwnersMayChangeBuildEgress: ownersMayChange, EgressProxyMode: setting.EgressProxyMode}
	if err == nil {
		installed, running := proxyStatus.Installed, proxyStatus.Installed && proxyStatus.ReadyPods > 0
		response.EgressProxyInstalled, response.EgressProxyRunning = &installed, &running
	}
	writeJSON(w, http.StatusOK, response)
}

type nodeSchedulingSettings struct {
	AllowNodeScheduling bool `json:"allowNodeScheduling"`
}

func (s *Server) handleGetNodeSchedulingSettings(w http.ResponseWriter, r *http.Request) {
	enabled, err := s.agentSettings.GetAllowNodeScheduling(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, nodeSchedulingSettings{AllowNodeScheduling: enabled})
}

func (s *Server) handleSetNodeSchedulingSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AllowNodeScheduling *bool `json:"allowNodeScheduling"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.AllowNodeScheduling != nil {
		if err := s.agentSettings.SetAllowNodeScheduling(r.Context(), *req.AllowNodeScheduling); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	s.handleGetNodeSchedulingSettings(w, r)
}

type customPodLabelsSettings struct {
	AllowCustomPodLabels bool `json:"allowCustomPodLabels"`
}

func (s *Server) handleGetCustomPodLabelsSettings(w http.ResponseWriter, r *http.Request) {
	enabled, err := s.agentSettings.GetAllowCustomPodLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, customPodLabelsSettings{AllowCustomPodLabels: enabled})
}

func (s *Server) handleSetCustomPodLabelsSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AllowCustomPodLabels *bool `json:"allowCustomPodLabels"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.AllowCustomPodLabels != nil {
		if err := s.agentSettings.SetAllowCustomPodLabels(r.Context(), *req.AllowCustomPodLabels); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	s.handleGetCustomPodLabelsSettings(w, r)
}

// handleGetRoutingSettings returns the fleet-wide Ingress-vs-HTTPRoute
// choice (Settings -> Routing, issue #19) -- the saved one, or
// ProvisionerConfig's defaults with isDefault set if none is saved yet.
func (s *Server) handleGetRoutingSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.provisioner.RoutingSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// handleSetRoutingSettings validates and saves the routing settings. A
// validation failure (HTTPRoute with no parentRefs, a malformed label
// key, ...) is a 400. Existing instances pick the change up on their next
// Update, not immediately.
func (s *Server) handleSetRoutingSettings(w http.ResponseWriter, r *http.Request) {
	var req instances.RoutingSettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.provisioner.SetRoutingSettings(r.Context(), req); err != nil {
		var verr *instances.ValidationError
		if errors.As(err, &verr) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetRoutingSettings(w, r)
}

type networkPolicySettingsResponse struct {
	instances.NetworkPolicySetting
	EffectiveMode              string                     `json:"effectiveMode"`
	CiliumAvailable            bool                       `json:"ciliumAvailable"`
	AuthModeIgnoresRestriction bool                       `json:"authModeIgnoresRestriction"`
	EgressProxy                *egressProxyStatusResponse `json:"egressProxy,omitempty"`
	EgressProxyAgents          egressProxyAgentsResponse  `json:"egressProxyAgents"`
	Applied                    *struct {
		Namespaces int                              `json:"namespaces"`
		Failed     []instances.NetworkPolicyFailure `json:"failed"`
	} `json:"applied,omitempty"`
}

type egressProxyAgentsResponse struct {
	Using   int                       `json:"using"`
	Total   int                       `json:"total"`
	Pending []egressProxyPendingAgent `json:"pending"`
}

type egressProxyPendingAgent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func isEgressProxyValidationError(err error) bool {
	var presetErr instances.EgressPresetSelectionError
	var envErr instances.ProxyEnvironmentConflictError
	var preferenceErr instances.EgressProxyPreferenceError
	var missingErr instances.EgressProxyNotInstalledError
	return errors.As(err, &presetErr) || errors.As(err, &envErr) || errors.As(err, &preferenceErr) || errors.As(err, &missingErr)
}

func writeEgressProxyValidationError(w http.ResponseWriter, err error) bool {
	if !isEgressProxyValidationError(err) {
		return false
	}
	writeError(w, http.StatusUnprocessableEntity, err)
	return true
}

func proxyAgentCountable(spec instances.StoredSpec) bool {
	return !spec.Deleting && (spec.Mode != "task" || !instances.TaskStatusFinished(spec.TaskStatus))
}

func proxyAgentCounts(specs []instances.StoredSpec, mode string) egressProxyAgentsResponse {
	result := egressProxyAgentsResponse{Pending: []egressProxyPendingAgent{}}
	for _, spec := range specs {
		if !proxyAgentCountable(spec) {
			continue
		}
		result.Total++
		if spec.EgressProxyApplied {
			result.Using++
		}
		if instances.EffectiveEgressProxy(mode, spec.EgressProxy) != spec.EgressProxyApplied {
			result.Pending = append(result.Pending, egressProxyPendingAgent{ID: spec.ID, Name: spec.Name})
		}
	}
	return result
}

func (s *Server) egressProxyAgents(ctx context.Context, mode string) (egressProxyAgentsResponse, error) {
	specs, err := s.provisioner.ListStoredSpecs(ctx)
	if err != nil {
		return egressProxyAgentsResponse{}, err
	}
	result := proxyAgentCounts(specs, mode)
	sort.Slice(result.Pending, func(i, j int) bool { return result.Pending[i].ID < result.Pending[j].ID })
	return result, nil
}

type egressProxyStatusResponse struct {
	Installed   bool  `json:"installed"`
	DesiredPods int32 `json:"desiredPods"`
	ReadyPods   int32 `json:"readyPods"`
}

func (s *Server) egressProxyStatus(ctx context.Context) (egressProxyStatusResponse, error) {
	if s.egressProxyClient == nil {
		return egressProxyStatusResponse{}, nil
	}
	deployment, err := s.egressProxyClient.AppsV1().Deployments(s.egressProxyNS).Get(ctx, egressproxyapi.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return egressProxyStatusResponse{}, nil
	}
	if err != nil {
		return egressProxyStatusResponse{}, err
	}
	desired := int32(0)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	return egressProxyStatusResponse{Installed: true, DesiredPods: desired, ReadyPods: deployment.Status.ReadyReplicas}, nil
}

func (s *Server) handleGetNetworkPolicySettings(w http.ResponseWriter, r *http.Request) {
	setting, cilium, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	effective := setting.Mode
	ignored := s.authMode == AuthModeNone && effective != "open"
	if ignored || (effective == "restricted-cilium" && !cilium) {
		effective = "restricted"
	}
	if ignored {
		effective = "open"
	}
	response := networkPolicySettingsResponse{NetworkPolicySetting: setting, EffectiveMode: effective, CiliumAvailable: cilium, AuthModeIgnoresRestriction: ignored}
	if specs, listErr := s.provisioner.ListStoredSpecs(r.Context()); listErr != nil {
		writeError(w, 500, listErr)
		return
	} else {
		response.EgressProxyAgents = proxyAgentCounts(specs, setting.EgressProxyMode)
	}
	proxyStatus, err := s.egressProxyStatus(r.Context())
	if err != nil {
		log.Printf("read egress proxy deployment status: %v", err)
	} else if s.egressProxyClient != nil {
		response.EgressProxy = &proxyStatus
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleSetNetworkPolicySettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode            *string                        `json:"mode"`
		IngressFrom     *[]instances.NetworkPolicyPeer `json:"ingressFrom"`
		AgentEgress     *string                        `json:"agentEgress"`
		EgressProxyMode *string                        `json:"egressProxyMode"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if body.Mode == nil || body.IngressFrom == nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("mode and ingressFrom are required"))
		return
	}
	agentEgress := "open"
	egressProxyMode := "off"
	if body.AgentEgress != nil {
		agentEgress = *body.AgentEgress
	}
	if body.AgentEgress == nil || body.EgressProxyMode == nil {
		current, _, err := s.provisioner.NetworkPolicySettings(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if body.AgentEgress == nil {
			agentEgress = current.AgentEgress
		}
		egressProxyMode = current.EgressProxyMode
	}
	if body.EgressProxyMode != nil {
		egressProxyMode = *body.EgressProxyMode
	}
	req := instances.NetworkPolicySetting{Mode: *body.Mode, IngressFrom: *body.IngressFrom, AgentEgress: agentEgress, EgressProxyMode: egressProxyMode}
	count, failed, err := s.provisioner.SetNetworkPolicySettings(r.Context(), req)
	if err != nil {
		var proxyNotInstalled instances.EgressProxyNotInstalledError
		if errors.As(err, &proxyNotInstalled) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var validation instances.NetworkPolicyValidationError
		if errors.As(err, &validation) {
			writeError(w, http.StatusBadRequest, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	setting, cilium, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	effective := setting.Mode
	ignored := s.authMode == AuthModeNone && effective != "open"
	if ignored {
		effective = "open"
	} else if effective == "restricted-cilium" && !cilium {
		effective = "restricted"
	}
	proxyStatus, err := s.egressProxyStatus(r.Context())
	if err != nil {
		log.Printf("read egress proxy deployment status: %v", err)
	}
	specs, listErr := s.provisioner.ListStoredSpecs(r.Context())
	if listErr != nil {
		writeError(w, 500, listErr)
		return
	}
	response := networkPolicySettingsResponse{NetworkPolicySetting: setting, EffectiveMode: effective, CiliumAvailable: cilium, AuthModeIgnoresRestriction: ignored, EgressProxyAgents: proxyAgentCounts(specs, setting.EgressProxyMode), Applied: &struct {
		Namespaces int                              `json:"namespaces"`
		Failed     []instances.NetworkPolicyFailure `json:"failed"`
	}{Namespaces: count, Failed: failed}}
	if err == nil && s.egressProxyClient != nil {
		response.EgressProxy = &proxyStatus
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleGetK8sSandboxSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.agentSettings.GetK8sSandboxSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// handleSetK8sSandboxSettings saves the fleet-wide k8s-sandbox quota and
// auto-delete setting. The quota takes effect on every sandbox namespace
// going forward, including already-enabled ones on their instance's next
// Update (see Provisioner.Update's k8sSandbox branch) -- ResourceQuota
// objects aren't immutable the way volumeClaimTemplates are, so unlike
// StorageClassName this one isn't a permanent snapshot.
func (s *Server) handleSetK8sSandboxSettings(w http.ResponseWriter, r *http.Request) {
	var req instances.K8sSandboxSettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Validate podSecurityLevel: only "restricted" or "baseline" allowed.
	psa := req.PodSecurityLevel
	if psa == "" {
		psa = "restricted"
	}
	if psa != "restricted" && psa != "baseline" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("podSecurityLevel must be \"restricted\" or \"baseline\", got %q", psa))
		return
	}
	if err := s.agentSettings.SetK8sSandboxSettings(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// PSA change no longer relabels existing namespaces immediately.
	// Instead, affected sandbox agents show "Update available" and are
	// re-rendered on their next Update (fleet setting hash change).
	s.handleGetK8sSandboxSettings(w, r)
}

func (s *Server) handleGetCapabilityNamespaceDefaults(w http.ResponseWriter, r *http.Request) {
	settings, err := s.agentSettings.GetCapabilityNamespaceDefaults(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleSetCapabilityNamespaceDefaults(w http.ResponseWriter, r *http.Request) {
	var req instances.CapabilityNamespaceDefaults
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetCapabilityNamespaceDefaults(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetCapabilityNamespaceDefaults(w, r)
}

func (s *Server) handleGetBuildkitIsolationSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.agentSettings.GetBuildkitIsolationSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleSetBuildkitIsolationSettings(w http.ResponseWriter, r *http.Request) {
	var req instances.BuildkitIsolationSettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	isolation := req.Isolation
	if isolation == "" {
		isolation = "rootless"
	}
	if isolation != "rootless" && isolation != "kata" && isolation != "privileged" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("isolation must be \"rootless\", \"kata\", or \"privileged\", got %q", isolation))
		return
	}
	if isolation == "kata" && req.RuntimeClassName == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("kata isolation requires runtimeClassName"))
		return
	}
	if isolation == "kata" && req.RuntimeClassName != "" {
		classes, err := s.agentSettings.ListRuntimeClasses(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("listing RuntimeClasses: %w", err))
			return
		}
		found := false
		for _, c := range classes {
			if c.Name == req.RuntimeClassName {
				found = true
				break
			}
		}
		if !found {
			writeError(w, http.StatusBadRequest, fmt.Errorf("RuntimeClass %q does not exist", req.RuntimeClassName))
			return
		}
	}
	req.Isolation = isolation
	if err := s.agentSettings.SetBuildkitIsolationSettings(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetBuildkitIsolationSettings(w, r)
}

func (s *Server) handleGetLLMEndpoints(w http.ResponseWriter, r *http.Request) {
	endpoints, err := s.agentSettings.GetLLMEndpoints(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoints)
}

// handleSetLLMEndpoints replaces the whole configured set in one call
// -- the Settings panel always sends back the full list it's showing, same
// convention as handleSetK8sSandboxSettings. A bad entry (missing name/
// base URL, duplicate name) is a 400, not a 500: it's a validation
// problem with the request, not a cluster-side failure.
func (s *Server) handleSetLLMEndpoints(w http.ResponseWriter, r *http.Request) {
	var req []instances.LLMEndpoint
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetLLMEndpoints(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetLLMEndpoints(w, r)
}

func (s *Server) handleGetUserFieldGatingSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.agentSettings.GetUserFieldGatingSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleSetUserFieldGatingSettings(w http.ResponseWriter, r *http.Request) {
	var req instances.UserFieldGatingSettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetUserFieldGatingSettings(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetUserFieldGatingSettings(w, r)
}

// Saved repositories (Repositories page, issue #22). Fleet-wide, no
// secrets -- see instances.SavedRepository.
// repositoryResponse adds the instances created with this repo (matched
// by URL -- instances keep their own copy of it, so deleting a saved
// repository never affects them; issue #101).
type repositoryResponse struct {
	instances.SavedRepository
	UsedBy []string `json:"usedBy"`
}

func (s *Server) handleListRepositories(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		role = "user"
	}
	var repos []instances.SavedRepository
	var err error
	if role == "admin" {
		repos, err = s.agentSettings.ListRepositories(r.Context())
	} else {
		repos, err = s.agentSettings.ListRepositoriesForOwner(r.Context(), instances.EffectiveOwner(id.Subject))
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	usage, err := s.provisioner.ReferenceUsage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	visibleInstances, err := s.provisioner.ListStoredSpecs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	visibleNames := map[string]bool{}
	visibleIDs := map[string]bool{}
	visibleNamesForID := map[string]string{}
	for _, inst := range visibleInstances {
		if role == "admin" || instances.EffectiveOwner(inst.Owner) == instances.EffectiveOwner(id.Subject) {
			visibleNames[inst.Name] = true
			visibleIDs[inst.ID] = true
			visibleNamesForID[inst.ID] = inst.Name
		}
	}
	out := make([]repositoryResponse, 0, len(repos))
	for _, repo := range repos {
		usedBy := make([]string, 0, len(usage.RepoURLs[instances.RepoURLKey(repo.URL)]))
		for _, target := range usage.RepoURLs[instances.RepoURLKey(repo.URL)] {
			if visibleIDs[target] {
				usedBy = append(usedBy, visibleNamesForID[target])
			} else if visibleNames[target] {
				usedBy = append(usedBy, target)
			}
		}
		out = append(out, repositoryResponse{SavedRepository: repo, UsedBy: usedBy})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleShareRepository(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.repositoryFor(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Shared bool `json:"shared"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.agentSettings.ShareRepository(r.Context(), repo.ID, req.Shared)
	switch {
	case errors.Is(err, instances.ErrRepositoryNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrRepositoryNotOwner):
		writeError(w, http.StatusForbidden, err)
	case err != nil && strings.Contains(err.Error(), "already in the list"):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, updated)
	}
}

func (s *Server) handleCreateRepository(w http.ResponseWriter, r *http.Request) {
	var req instances.SavedRepository
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	repo, err := s.agentSettings.CreateRepository(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, repo)
}

func (s *Server) handleUpdateRepository(w http.ResponseWriter, r *http.Request) {
	repoTarget, ok := s.repositoryFor(w, r, true)
	if !ok {
		return
	}
	var req instances.SavedRepository
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	repo, err := s.agentSettings.UpdateRepository(r.Context(), repoTarget.ID, req)
	switch {
	case errors.Is(err, instances.ErrRepositoryNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, repo)
	}
}

func (s *Server) handleDeleteRepository(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.repositoryFor(w, r, true)
	if !ok {
		return
	}
	err := s.agentSettings.DeleteRepository(r.Context(), repo.ID)
	switch {
	case errors.Is(err, instances.ErrRepositoryNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleListCapabilities returns the capability catalog in the defined
// order. Each entry includes schema, defaults, and availability computed
// for the current caller. List response omits description and skill content.
func (s *Server) handleListCapabilities(w http.ResponseWriter, r *http.Request) {
	isAdmin := roleFromContext(r.Context()) == "admin"
	gating, err := s.agentSettings.GetUserFieldGatingSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	gating.AuthMode = string(s.authMode)
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	skills, err := s.agentSettings.GetHarnessSkills(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	entries := make([]instances.CapabilityInfo, 0, len(instances.AllCatalogCapabilities()))
	for _, c := range instances.AllCatalogCapabilities() {
		info := c.DescribeForCatalog(isAdmin, gating, labels, skills)
		s.applyCapabilityAvailability(&info, gating)
		s.applyToolsDeliveryDefault(&info)
		if err := s.applyAgentHiveAccessSchema(r.Context(), &info); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		// List endpoint: strip description and skill content.
		info.Description = ""
		if info.Skill != nil {
			info.Skill.Content = ""
			info.Skill.Default = ""
		}
		entries = append(entries, info)
	}

	// Extension entries from AgentCapability CRs (issue #325).
	// Only valid seeded built-ins are included; registry/code-server stay hard-coded
	// until their seed and generic-surface implementation (#326 / #325 PR 2).
	if s.capabilityClient != nil {
		extensionEntries, err := instances.ExtensionCatalogEntries(r.Context(), s.capabilityClient, s.agentSettings.Namespace(), isAdmin, gating, labels, nil)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		// Deduplicate: skip entries whose ID already exists in the hard-coded list.
		seen := make(map[string]bool, len(entries))
		for _, e := range entries {
			seen[e.ID] = true
		}
		// For admin callers, populate definitionStatus from the live CRs.
		var crMap map[string]*v1alpha1.AgentCapability
		if isAdmin {
			var all v1alpha1.AgentCapabilityList
			_ = s.capabilityClient.List(r.Context(), &all, client.InNamespace(s.agentSettings.Namespace()))
			crMap = make(map[string]*v1alpha1.AgentCapability, len(all.Items))
			for i := range all.Items {
				crMap[all.Items[i].Name] = &all.Items[i]
			}
		}
		for _, e := range extensionEntries {
			if seen[e.ID] {
				continue
			}
			// List endpoint: strip description and skill content.
			e.Description = ""
			if e.Skill != nil {
				e.Skill.Content = ""
			}
			entries = append(entries, e)
		}
		// Populate definitionStatus for admins on every entry backed by an
		// AgentCapability CR, including extensions that are still also in
		// the hard-coded list (e.g. k8s-sandbox), which the dedup above keeps
		// as the hard-coded entry.
		if isAdmin {
			for i := range entries {
				cr := crMap[entries[i].ID]
				if cr == nil || entries[i].Tier != "extension" {
					continue
				}
				if ds := capabilityseeds.ListDefinitionStatus(cr); ds != nil {
					entries[i].DefinitionStatus = &instances.DefinitionStatus{
						Valid:                 ds.Valid,
						Modified:              ds.Modified,
						NewerBuiltInAvailable: ds.NewerBuiltInAvailable,
						Message:               ds.Message,
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, entries)
}

type agentDefinitionCatalogEntry struct {
	Name                  string                       `json:"name"`
	AgentType             string                       `json:"agentType"`
	DisplayName           string                       `json:"displayName"`
	HiveLabel             string                       `json:"hiveLabel"`
	Summary               string                       `json:"summary"`
	Hint                  string                       `json:"hint,omitempty"`
	Icon                  *string                      `json:"icon"`
	Modes                 []string                     `json:"modes"`
	Install               agentDefinitionInstall       `json:"install"`
	Resources             corev1.ResourceRequirements  `json:"resources"`
	Adapter               string                       `json:"adapter"`
	Interactive           agentDefinitionInteractive   `json:"interactive"`
	SaveConfig            v1alpha1.AgentSaveConfigSpec `json:"saveConfig"`
	Paths                 v1alpha1.AgentPathsSpec      `json:"paths"`
	LLM                   agentDefinitionLLM           `json:"llm"`
	Valid                 bool                         `json:"valid"`
	Origin                string                       `json:"origin"`
	Edited                bool                         `json:"edited"`
	VersionPinned         bool                         `json:"versionPinned"`
	NewerBuiltInAvailable bool                         `json:"newerBuiltInAvailable"`
	CanContinue           bool                         `json:"canContinue"`
}

type agentDefinitionInteractive struct {
	Terminal bool `json:"terminal"`
	Web      bool `json:"web"`
}
type agentDefinitionLLM struct {
	KeyEnv string `json:"keyEnv,omitempty"`
}

type agentDefinitionInstall struct {
	Image          string                     `json:"image,omitempty"`
	PullCredential string                     `json:"pullCredential,omitempty"`
	NPM            *agentDefinitionNPMInstall `json:"npm,omitempty"`
}
type agentDefinitionNPMInstall struct {
	Package string `json:"package"`
	Version string `json:"version"`
}

func (s *Server) handleListAgentDefinitions(w http.ResponseWriter, r *http.Request) {
	if s.definitionClient == nil {
		writeJSON(w, http.StatusOK, []agentDefinitionCatalogEntry{})
		return
	}
	var defs v1alpha1.AgentDefinitionList
	if err := s.definitionClient.List(r.Context(), &defs); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	entries := make([]agentDefinitionCatalogEntry, 0, len(defs.Items))
	for _, d := range defs.Items {
		condition := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid")
		if condition == nil || condition.Status != metav1.ConditionTrue {
			continue
		}
		var icon *string
		if d.Spec.Icon != "" {
			value := d.Spec.Icon
			icon = &value
		}
		install := agentDefinitionInstall{Image: d.Spec.Install.Image, PullCredential: d.Spec.Install.PullCredential}
		if d.Spec.Install.NPM != nil {
			install.NPM = &agentDefinitionNPMInstall{Package: d.Spec.Install.NPM.Package, Version: d.Spec.Install.NPM.Version}
		}
		status := adminDefinition(&d)
		interactive := agentDefinitionInteractive{}
		if d.Spec.Interactive != nil {
			interactive.Terminal = d.Spec.Interactive.Terminal != nil
			interactive.Web = d.Spec.Interactive.Web != nil
		}
		llm := agentDefinitionLLM{}
		if d.Spec.LLM != nil {
			llm.KeyEnv = d.Spec.LLM.KeyEnv
		}
		entries = append(entries, agentDefinitionCatalogEntry{Name: d.Name, AgentType: d.Name, DisplayName: d.Spec.DisplayName, HiveLabel: d.Spec.HiveLabel, Summary: d.Spec.Summary, Hint: d.Spec.Hint, Icon: icon, Modes: append([]string(nil), d.Spec.Modes...), Install: install, Resources: d.Spec.Resources, Adapter: d.Spec.Adapter, Interactive: interactive, SaveConfig: d.Spec.SaveConfig, Paths: d.Spec.Paths, LLM: llm, Valid: true, Origin: status.Origin, Edited: status.Edited, VersionPinned: status.VersionPinned, NewerBuiltInAvailable: status.NewerBuiltInAvailable, CanContinue: d.Spec.Task != nil && d.Spec.Task.Session != nil})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	writeJSON(w, http.StatusOK, entries)
}

// handleGetCapability returns the full catalog entry for one capability,
// including description and skill content. Returns 404 if id not found.
func (s *Server) handleGetCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	isAdmin := roleFromContext(r.Context()) == "admin"
	gating, err := s.agentSettings.GetUserFieldGatingSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	gating.AuthMode = string(s.authMode)
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	skills, err := s.agentSettings.GetHarnessSkills(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	c := instances.FindCatalogCapability(id)
	if c == nil {
		// Check extension entries from AgentCapability CRs.
		if s.capabilityClient != nil {
			extensionEntries, err := instances.ExtensionCatalogEntries(r.Context(), s.capabilityClient, s.agentSettings.Namespace(), isAdmin, gating, labels, skills)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			for _, e := range extensionEntries {
				if e.ID == id {
					writeJSON(w, http.StatusOK, e)
					return
				}
			}
		}
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	info := c.DescribeForCatalog(isAdmin, gating, labels, skills)
	s.applyCapabilityAvailability(&info, gating)
	s.applyToolsDeliveryDefault(&info)
	if err := s.applyAgentHiveAccessSchema(r.Context(), &info); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// applyCapabilityAvailability adds what only the server knows to the catalog's
// own availability: whether this install runs the chat service.
func (s *Server) applyCapabilityAvailability(info *instances.CapabilityInfo, gating instances.UserFieldGatingSettings) {
	if info.ID != "chat" {
		return
	}
	switch {
	case !s.chatEnabled:
		reason := "Chat is off on this install. An administrator turns it on with chat.enabled."
		info.Available, info.UnavailableReason = false, &reason
	case gating.AuthMode == "none":
		reason := "requires authentication (auth.mode local, proxy or oidc)"
		info.Available, info.UnavailableReason = false, &reason
	}
}

func (s *Server) applyToolsDeliveryDefault(info *instances.CapabilityInfo) {
	if info.ID != "toolbox" || s.provisioner == nil {
		return
	}
	for i := range info.Settings {
		if info.Settings[i].Key == "delivery" {
			value, _ := json.Marshal(s.provisioner.DefaultToolsDeliveryMode())
			info.Settings[i].Default = value
			return
		}
	}
}

func (s *Server) applyAgentHiveAccessSchema(ctx context.Context, info *instances.CapabilityInfo) error {
	if info.ID != "agenthive-access" {
		return nil
	}
	settings, err := s.agentSettings.GetExtensionFleetSettings(ctx, info.ID)
	if err != nil {
		return err
	}
	defaultCount, limit := 3, 10
	if n, err := strconv.Atoi(settings["defaultMaxChildren"]); err == nil {
		defaultCount = n
	}
	if n, err := strconv.Atoi(settings["maxChildrenLimit"]); err == nil {
		limit = n
	}
	for i := range info.Settings {
		if info.Settings[i].Key == "maxChildren" {
			info.Settings[i].Default = json.RawMessage(strconv.Itoa(defaultCount))
			info.Settings[i].Max = &limit
		}
	}
	return nil
}

// handleUpdateCapability updates a built-in AgentCapability definition.
// Only seeded built-in capabilities can be updated (until #192).
// Admin-only. Validates the definition before saving.
func (s *Server) handleUpdateCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	cap := s.lookupCapability(r.Context(), id)
	if cap == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	var req instances.CapabilityUpdateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if err := s.validateAndPatchCapability(r.Context(), cap, req); err != nil {
		var validationErr *instances.CapabilityValidationError
		if errors.As(err, &validationErr) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	s.handleGetCapability(w, r)
}

// handleValidateCapability runs a dry-run validation against a sample
// instance. Checks schema, template rendering, and podadditions.
// Admin-only.
func (s *Server) handleValidateCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	cap := s.lookupCapability(r.Context(), id)
	if cap == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	var req instances.CapabilityValidateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	result, err := s.validateCapabilityDryRun(r.Context(), cap, req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSetCapabilitySkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c := instances.FindCatalogCapability(id)
	if c == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("built-in capability %q not found", id))
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	info := c.DescribeForCatalog(true, instances.UserFieldGatingSettings{}, labels, nil)
	if info.Skill == nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("capability %q has no built-in skill", id))
		return
	}
	if err := s.agentSettings.SetHarnessSkill(r.Context(), info.Skill.Name, req.Content); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetCapability(w, r)
}

func (s *Server) handleDeleteCapabilitySkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c := instances.FindCatalogCapability(id)
	if c == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("built-in capability %q not found", id))
		return
	}
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	info := c.DescribeForCatalog(true, instances.UserFieldGatingSettings{}, labels, nil)
	if info.Skill == nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("capability %q has no built-in skill", id))
		return
	}
	if err := s.agentSettings.RemoveHarnessSkillOverride(r.Context(), info.Skill.Name); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetCapability(w, r)
}

// handleGetCapabilityFleetSettings returns the fleet settings schema and
// current values for one capability. Admin-only read.
func (s *Server) handleGetCapabilityFleetSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	c := instances.FindCatalogCapability(id)
	if c == nil {
		// An extension: schema from its definition, values from
		// capability.<id>.<key>.
		if cap := s.lookupCapability(r.Context(), id); cap != nil {
			resp, err := s.extensionFleetSettingsResponse(r.Context(), cap)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	ctx := r.Context()
	values, err := s.buildCapabilityFleetValues(ctx, c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	storedKeys, err := s.agentSettings.GetCapabilityFleetSettingKeys(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	rawOverrides := make(map[string]string, len(storedKeys))
	for _, key := range storedKeys {
		rawOverrides[key] = ""
	}
	overridden := make([]string, 0)
	for key, rule := range capabilityFleetRules[id] {
		collectOverriddenFleetKeys(rule, key, rawOverrides, &overridden)
	}
	sort.Strings(overridden)

	resp := instances.FleetSettingsResponse{
		Schema:     c.FleetSettingsSchema(),
		Values:     values,
		Overridden: overridden,
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSetCapabilityFleetSettings updates fleet settings for one capability.
// Only the keys present in the request are merged; omitted keys are unchanged.
// Admin-only write.
func (s *Server) handleSetCapabilityFleetSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	var req instances.FleetSettingsPutRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	c := instances.FindCatalogCapability(id)
	if c == nil {
		cap := s.lookupCapability(r.Context(), id)
		if cap == nil {
			writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
			return
		}
		if err := s.setExtensionFleetValues(r.Context(), cap, req.Values); err != nil {
			var validationErr *capabilityFleetValidationError
			if errors.As(err, &validationErr) {
				status := http.StatusBadRequest
				if validationErr.unprocessable {
					status = http.StatusUnprocessableEntity
				}
				writeError(w, status, err)
				return
			}
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		s.handleGetCapabilityFleetSettings(w, r)
		return
	}

	if err := s.applyCapabilityFleetSettings(r.Context(), c, req.Values); err != nil {
		var validationErr *capabilityFleetValidationError
		if errors.As(err, &validationErr) {
			status := http.StatusBadRequest
			if validationErr.unprocessable {
				status = http.StatusUnprocessableEntity
			}
			writeError(w, status, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	s.handleGetCapabilityFleetSettings(w, r)
}

// buildCapabilityFleetValues returns the current effective fleet setting
// values for the given capability.
func (s *Server) buildCapabilityFleetValues(ctx context.Context, c *instances.CatalogCapability) (map[string]interface{}, error) {
	values := make(map[string]interface{})
	id := c.ID()

	labels, err := s.agentSettings.GetHarnessCapabilityLabels(ctx)
	if err != nil {
		return nil, err
	}
	images, err := s.agentSettings.GetHarnessCapabilityImages(ctx)
	if err != nil {
		return nil, err
	}
	resources, err := s.agentSettings.GetHarnessCapabilityResources(ctx)
	if err != nil {
		return nil, err
	}

	switch id {
	case "toolbox":
		values["label"] = labels.ToolboxLabel

	case "terminal":
		values["label"] = labels.TerminalLabel

	case "browser":
		values["image"] = map[string]string{"repository": images.BrowserRepository, "tag": images.BrowserTag}
		values["resources"] = map[string]interface{}{
			"requests": map[string]string{"cpu": resources.BrowserRequestsCPU, "memory": resources.BrowserRequestsMemory},
			"limits":   map[string]string{"memory": resources.BrowserLimitsMemory},
		}
		values["label"] = labels.BrowserLabel

	case "buildkit":
		buildDefaults, ownersMayChange, err := s.agentSettings.BuildEgressFleetSettings(ctx)
		if err != nil {
			return nil, err
		}
		isolation, err := s.agentSettings.GetBuildkitIsolationSettings(ctx)
		if err != nil {
			return nil, err
		}
		values["image"] = map[string]string{"repository": images.BuildkitRepository, "tag": images.BuildkitTag}
		values["resources"] = map[string]interface{}{
			"requests": map[string]string{"cpu": resources.BuildkitRequestsCPU, "memory": resources.BuildkitRequestsMemory},
			"limits":   map[string]string{"cpu": resources.BuildkitLimitsCPU, "memory": resources.BuildkitLimitsMemory},
		}
		values["isolation"] = isolation.Isolation
		values["userNamespace"] = isolation.UserNamespace
		values["runtimeClassName"] = isolation.RuntimeClassName
		values["defaultBuildEgressPresets"] = buildDefaults
		values["ownersMayChangeBuildEgress"] = ownersMayChange
		values["label"] = labels.BuildkitLabel

	case "registry":
		values["image"] = map[string]string{"repository": images.RegistryRepository, "tag": images.RegistryTag}
		values["resources"] = map[string]interface{}{
			"requests": map[string]string{"cpu": resources.RegistryRequestsCPU, "memory": resources.RegistryRequestsMemory},
			"limits":   map[string]string{"memory": resources.RegistryLimitsMemory},
		}
		values["label"] = labels.RegistryLabel

	case "code-server":
		values["image"] = map[string]string{"repository": images.CodeServerRepository, "tag": images.CodeServerTag}
		values["resources"] = map[string]interface{}{
			"requests": map[string]string{"cpu": resources.CodeServerRequestsCPU, "memory": resources.CodeServerRequestsMemory},
			"limits":   map[string]string{"memory": resources.CodeServerLimitsMemory},
		}
		values["label"] = labels.CodeServerLabel

	case "k8s-sandbox":
		sandbox, err := s.agentSettings.GetK8sSandboxSettings(ctx)
		if err != nil {
			return nil, err
		}
		values["quota"] = map[string]string{
			"pods":             sandbox.QuotaMaxPods,
			"requests.cpu":     sandbox.QuotaCPURequests,
			"requests.memory":  sandbox.QuotaMemoryRequests,
			"limits.memory":    sandbox.QuotaMemoryLimits,
			"requests.storage": sandbox.QuotaStorageRequests,
			"pvcs":             sandbox.QuotaMaxPVCs,
		}
		values["deletePolicy"] = map[bool]string{true: "delete", false: "retain"}[sandbox.AutoDeleteNamespace]
		values["podSecurity"] = sandbox.PodSecurityLevel
		values["label"] = labels.K8sSandboxLabel

	case "agenthive-access":
		values["defaultMaxChildren"] = 3
		values["maxChildrenLimit"] = 10
		values["finishedChildTTL"] = "24h"
		values["apiURL"] = ""
		overrides, err := s.agentSettings.GetExtensionFleetSettings(ctx, id)
		if err != nil {
			return nil, err
		}
		for key, raw := range overrides {
			switch key {
			case "defaultMaxChildren", "maxChildrenLimit":
				if n, err := strconv.Atoi(raw); err == nil {
					values[key] = n
				}
			case "finishedChildTTL", "apiURL":
				values[key] = raw
			}
		}
	}

	return values, nil
}

// validateOwnerSubject accepts only mode-prefixed subjects: "none:" (unowned),
// "local:<user>", "jwt:<iss>#<sub>" or "header:<user>". In local mode the
// user must exist in the users Secret; proxy mode has no user directory.
func (s *Server) validateOwnerSubject(owner string) error {
	if err := validateSubjectFormat(owner); err != nil {
		return err
	}
	if rest, ok := strings.CutPrefix(owner, "local:"); ok && s.localAuth != nil {
		if _, known := s.localAuth.RoleForSubject(owner); !known {
			return fmt.Errorf("no local user %q", rest)
		}
	}
	return nil
}

// validateSubjectFormat checks only the shape of a subject, not that
// anyone can sign in as it -- for the "from" side of a re-key, which is
// usually a subject that no longer can.
func validateSubjectFormat(owner string) error {
	if owner == "none:" {
		return nil
	}
	prefix, rest, ok := strings.Cut(owner, ":")
	if !ok || rest == "" {
		return errors.New(`owner must be a subject: "none:", "local:<user>", "jwt:<issuer>#<sub>" or "header:<user>"`)
	}
	switch prefix {
	case "local":
	case "jwt":
		if !strings.Contains(rest, "#") {
			return errors.New(`a jwt subject is "jwt:<issuer>#<sub>"`)
		}
	case "header":
	default:
		return fmt.Errorf("unknown subject prefix %q", prefix+":")
	}
	return nil
}

func (s *Server) lookupCapability(ctx context.Context, id string) *v1alpha1.AgentCapability {
	if s.capabilityClient == nil {
		return nil
	}
	ns := s.agentSettings.Namespace()
	var cap v1alpha1.AgentCapability
	if err := s.capabilityClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: id}, &cap); err != nil {
		return nil
	}
	return &cap
}

func (s *Server) validateAndPatchCapability(ctx context.Context, cap *v1alpha1.AgentCapability, req instances.CapabilityUpdateRequest) error {
	if req.Spec != nil {
		cap.Spec = *req.Spec
	}
	var all v1alpha1.AgentCapabilityList
	if err := s.capabilityClient.List(ctx, &all, client.InNamespace(cap.Namespace)); err != nil {
		return err
	}
	condition := capabilityseeds.ValidateCapability(cap, all.Items)
	if condition.Status == metav1.ConditionFalse {
		return &instances.CapabilityValidationError{Reason: condition.Reason, Message: condition.Message}
	}
	return s.capabilityClient.Update(ctx, cap)
}

func (s *Server) validateCapabilityDryRun(ctx context.Context, cap *v1alpha1.AgentCapability, req instances.CapabilityValidateRequest) (*instances.CapabilityValidateResult, error) {
	var all v1alpha1.AgentCapabilityList
	if err := s.capabilityClient.List(ctx, &all, client.InNamespace(cap.Namespace)); err != nil {
		return nil, err
	}
	// If a spec is provided in the request, validate that instead of the current CR.
	if req.Spec != nil {
		dryCap := cap.DeepCopy()
		dryCap.Spec = *req.Spec
		cap = dryCap
	}
	condition := capabilityseeds.ValidateCapability(cap, all.Items)
	result := &instances.CapabilityValidateResult{Valid: condition.Status == metav1.ConditionTrue}
	if !result.Valid {
		result.Errors = append(result.Errors, fmt.Sprintf("%s: %s", condition.Reason, condition.Message))
	}
	return result, nil
}

func (s *Server) handleGetTaskHandoffSettings(w http.ResponseWriter, r *http.Request) {
	max, err := s.agentSettings.GetTaskHandoffMaxBytes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"maxBytes": max})
}
func (s *Server) handleSetTaskHandoffSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MaxBytes int `json:"maxBytes"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetTaskHandoffMaxBytes(r.Context(), req.MaxBytes); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetTaskHandoffSettings(w, r)
}

type networkSavePart struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// handleSetNetworkSettings saves attach modes first, then the network settings
// and performs one reconciliation through SetNetworkPolicySettings.
func (s *Server) handleSetNetworkSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode            *string                        `json:"mode"`
		IngressFrom     *[]instances.NetworkPolicyPeer `json:"ingressFrom"`
		AgentEgress     *string                        `json:"agentEgress"`
		EgressProxyMode *string                        `json:"egressProxyMode"`
		Attach          map[string]string              `json:"attach"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	if req.Mode == nil || req.IngressFrom == nil || req.AgentEgress == nil {
		writeError(w, 400, fmt.Errorf("mode, ingressFrom, and agentEgress are required"))
		return
	}
	egressProxyMode := "off"
	if req.EgressProxyMode == nil {
		current, _, err := s.provisioner.NetworkPolicySettings(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		egressProxyMode = current.EgressProxyMode
	}
	if req.EgressProxyMode != nil {
		egressProxyMode = *req.EgressProxyMode
	}
	setting := instances.NetworkPolicySetting{Mode: *req.Mode, IngressFrom: *req.IngressFrom, AgentEgress: *req.AgentEgress, EgressProxyMode: egressProxyMode}
	if err := s.provisioner.ValidateNetworkPolicySetting(r.Context(), setting); err != nil {
		var proxyNotInstalled instances.EgressProxyNotInstalledError
		if errors.As(err, &proxyNotInstalled) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		var validation instances.NetworkPolicyValidationError
		if errors.As(err, &validation) {
			writeError(w, http.StatusBadRequest, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	presetNames := make([]string, 0, len(req.Attach))
	for name := range req.Attach {
		presetNames = append(presetNames, name)
	}
	sort.Strings(presetNames)
	presets := make([]v1alpha1.EgressPreset, 0, len(presetNames))
	originalAttach := map[string]string{}
	if len(presetNames) > 0 && s.definitionClient == nil {
		writeError(w, 400, fmt.Errorf("egress preset storage is unavailable"))
		return
	}
	for _, name := range presetNames {
		mode := req.Attach[name]
		if mode != "required" && mode != "default" && mode != "optional" {
			writeError(w, 400, fmt.Errorf("attach[%q] must be required, default, or optional", name))
			return
		}
		var preset v1alpha1.EgressPreset
		if err := s.definitionClient.Get(r.Context(), client.ObjectKey{Namespace: s.definitionNS, Name: name}, &preset); err != nil {
			if apierrors.IsNotFound(err) {
				writeError(w, 400, fmt.Errorf("unknown egress preset %q", name))
			} else {
				writeError(w, 500, err)
			}
			return
		}
		originalAttach[name] = preset.Spec.Attach
		preset.Spec.Attach = mode
		presets = append(presets, preset)
	}
	parts := map[string]networkSavePart{"network": {Status: "notAttempted"}}
	for i := range presets {
		key := "attach:" + presets[i].Name
		if originalAttach[presets[i].Name] == presets[i].Spec.Attach {
			parts[key] = networkSavePart{Status: "saved"}
			continue
		}
		if err := s.definitionClient.Update(r.Context(), &presets[i]); err != nil {
			parts[key] = networkSavePart{Status: "failed", Error: err.Error()}
			for j := i + 1; j < len(presets); j++ {
				parts["attach:"+presets[j].Name] = networkSavePart{Status: "notAttempted"}
			}
			writeJSON(w, 200, map[string]any{"parts": parts})
			return
		}
		parts[key] = networkSavePart{Status: "saved"}
	}
	_, failures, err := s.provisioner.SetNetworkPolicySettingsWithAttach(r.Context(), setting, req.Attach)
	if err != nil {
		var proxyNotInstalled instances.EgressProxyNotInstalledError
		if errors.As(err, &proxyNotInstalled) {
			writeError(w, http.StatusUnprocessableEntity, err)
			return
		}
		parts["network"] = networkSavePart{Status: "failed", Error: err.Error()}
		writeJSON(w, 200, map[string]any{"parts": parts})
		return
	}
	parts["network"] = networkSavePart{Status: "saved"}
	log.Printf("audit: network settings actor=%q mode=%q agentEgress=%q attachCount=%d", identityFromContext(r.Context()).Subject, setting.Mode, setting.AgentEgress, len(req.Attach))
	specs, listErr := s.provisioner.ListStoredSpecs(r.Context())
	if listErr != nil {
		writeError(w, 500, listErr)
		return
	}
	writeJSON(w, 200, map[string]any{"parts": parts, "appliedFailures": failures, "egressProxyMode": setting.EgressProxyMode, "egressProxyAgents": proxyAgentCounts(specs, setting.EgressProxyMode)})
}

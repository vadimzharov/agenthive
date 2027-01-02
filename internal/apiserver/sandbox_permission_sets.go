package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/sandboxpermissions"
	"k8s.io/client-go/discovery"
)

func (s *Server) validateAttachedSandboxSets(w http.ResponseWriter, r *http.Request, capabilities map[string]json.RawMessage) bool {
	raw := capabilities["k8s-sandbox"]
	if len(raw) == 0 {
		return true
	}
	var value struct {
		PermissionSets []string `json:"permissionSets"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	if len(value.PermissionSets) == 0 {
		return true
	}
	sets, err := s.sandboxPermissionStore().List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	known := map[string]bool{}
	for _, set := range sets {
		known[set.Name] = true
	}
	missing := []string{}
	for _, name := range value.PermissionSets {
		if !known[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown sandbox permission sets: %s", strings.Join(missing, ", ")))
		return false
	}
	return true
}

func (s *Server) sandboxPermissionStore() sandboxpermissions.Store {
	return sandboxpermissions.Store{Client: s.provisioner.KubernetesClient(), Namespace: s.definitionNS}
}

func (s *Server) handleSandboxPermissionSets(w http.ResponseWriter, r *http.Request) {
	store := s.sandboxPermissionStore()
	switch r.Method {
	case http.MethodGet:
		sets, err := store.List(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, sets)
	case http.MethodPost, http.MethodPut:
		var set sandboxpermissions.Set
		if err := decodeJSON(r, &set); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		var dc discovery.DiscoveryInterface
		if config, err := s.provisioner.RESTConfig(); err == nil {
			if client, err := discovery.NewDiscoveryClientForConfig(config); err == nil {
				dc = client
			}
		}
		warnings, err := sandboxpermissions.Validate(set, dc)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		// Refuse Cilium/Calico network policy write access on create/update.
		// Saved sets keep working; the admission policy covers them at runtime.
		if ruleIdx, _ := sandboxpermissions.RefuseNetworkPolicyWrite(set); ruleIdx > 0 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("rule %d cannot change Cilium or Calico resources, because they can open outbound traffic. Use a NetworkPolicy instead.", ruleIdx))
			return
		}
		sets, err := store.List(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		found := false
		for i := range sets {
			if sets[i].Name == set.Name {
				found = true
				if r.Method == http.MethodPost {
					writeError(w, http.StatusConflict, fmt.Errorf("permission set %q already exists", set.Name))
					return
				}
				sets[i] = set
			}
		}
		if !found {
			if r.Method == http.MethodPut {
				http.NotFound(w, r)
				return
			}
			sets = append(sets, set)
		}
		if err := store.Put(r.Context(), sets); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		affected, err := s.provisioner.ReconcileSandboxPermissionSet(r.Context(), set.Name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"set": set, "warnings": warnings, "affectedAgents": affected})
	case http.MethodDelete:
		name := r.PathValue("name")
		users, err := s.provisioner.SandboxPermissionSetUsers(r.Context(), name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if len(users) > 0 {
			writeError(w, http.StatusConflict, fmt.Errorf("permission set is attached to agents: %s", strings.Join(users, ", ")))
			return
		}
		sets, err := store.List(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		out := sets[:0]
		found := false
		for _, set := range sets {
			if set.Name == name {
				found = true
			} else {
				out = append(out, set)
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		if err := store.Put(r.Context(), out); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

package apiserver

import (
	"fmt"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/sandboxpermissions"
	"k8s.io/client-go/discovery"
)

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
		writeJSON(w, http.StatusOK, map[string]any{"set": set, "warnings": warnings})
	case http.MethodDelete:
		name := r.PathValue("name")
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

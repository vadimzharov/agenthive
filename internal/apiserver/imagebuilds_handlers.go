package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func (s *Server) handleListImageRecipes(w http.ResponseWriter, r *http.Request) {
	recipes, err := s.imageRecipes.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, recipes)
}

func (s *Server) handleCreateImageRecipe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string                  `json:"name"`
		Description string                  `json:"description"`
		Repository  string                  `json:"repository"`
		Dockerfile  string                  `json:"dockerfile"`
		BaseToolbox imagebuilds.BaseToolbox `json:"baseToolbox"`
		Seed        string                  `json:"seed,omitempty"`
		CopyOf      string                  `json:"copyOf,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	recipe := imagebuilds.Recipe{
		Name:        body.Name,
		Description: body.Description,
		Repository:  body.Repository,
		Dockerfile:  body.Dockerfile,
		BaseToolbox: body.BaseToolbox,
	}

	if body.Seed != "" {
		seed, ok := imagebuilds.SeedByName(body.Seed)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Errorf("unknown seed %q", body.Seed))
			return
		}
		if recipe.Name == "" {
			recipe.Name = seed.Name
		}
		if recipe.Description == "" {
			recipe.Description = seed.Description
		}
		if recipe.Repository == "" {
			recipe.Repository = seed.Repository
		}
		if recipe.Dockerfile == "" {
			recipe.Dockerfile = seed.Dockerfile
		}
		if recipe.BaseToolbox.Source == "" {
			recipe.BaseToolbox = seed.BaseToolbox
		}
	} else if body.CopyOf != "" {
		src, err := s.imageRecipes.Get(r.Context(), body.CopyOf)
		if err != nil {
			if errors.Is(err, imagebuilds.ErrNotFound) {
				writeError(w, http.StatusNotFound, err)
			} else {
				writeError(w, http.StatusInternalServerError, err)
			}
			return
		}
		if recipe.Name == "" {
			recipe.Name = src.Name + "-copy"
		}
		if recipe.Description == "" {
			recipe.Description = src.Description
		}
		if recipe.Repository == "" {
			recipe.Repository = src.Repository
		}
		if recipe.Dockerfile == "" {
			recipe.Dockerfile = src.Dockerfile
		}
		if recipe.BaseToolbox.Source == "" {
			recipe.BaseToolbox = src.BaseToolbox
		}
	}

	if err := s.imageRecipes.Create(r.Context(), recipe); err != nil {
		if errors.Is(err, imagebuilds.ErrAlreadyExists) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result, err := s.imageRecipes.Get(r.Context(), recipe.Name); err != nil {
		writeError(w, http.StatusInternalServerError, err)
	} else {
		writeJSON(w, http.StatusCreated, result)
	}
}

func (s *Server) handleGetImageRecipe(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	recipe, err := s.imageRecipes.Get(r.Context(), name)
	if err != nil {
		if errors.Is(err, imagebuilds.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, recipe)
}

func (s *Server) handleUpdateImageRecipe(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body imagebuilds.Recipe
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	body.Name = name
	if err := s.imageRecipes.Update(r.Context(), body); err != nil {
		if errors.Is(err, imagebuilds.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result, err := s.imageRecipes.Get(r.Context(), name); err != nil {
		writeError(w, http.StatusInternalServerError, err)
	} else {
		writeJSON(w, http.StatusOK, result)
	}
}

func (s *Server) handleDeleteImageRecipe(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.imageRecipes.Delete(r.Context(), name); err != nil {
		if errors.Is(err, imagebuilds.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handleResetImageRecipe(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.imageRecipes.Reset(r.Context(), name); err != nil {
		if errors.Is(err, imagebuilds.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if result, err := s.imageRecipes.Get(r.Context(), name); err != nil {
		writeError(w, http.StatusInternalServerError, err)
	} else {
		writeJSON(w, http.StatusOK, result)
	}
}

func (s *Server) handleGetImageBuildTarget(w http.ResponseWriter, r *http.Request) {
	target, err := s.agentSettings.GetImageBuildTarget(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleSetImageBuildTarget(w http.ResponseWriter, r *http.Request) {
	var req instances.ImageBuildTarget
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.Registry) == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("registry is required"))
		return
	}
	if req.Credential != "" {
		if err := validateBuildTargetCredential(r.Context(), s.creds, req.Credential); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.agentSettings.SetImageBuildTarget(r.Context(), req); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleGetImageBuildTarget(w, r)
}

func (s *Server) handleCheckImageBuildTarget(w http.ResponseWriter, r *http.Request) {
	target, err := s.agentSettings.GetImageBuildTarget(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if target.Registry == "" || target.Credential == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("registry and credential must be configured before checking"))
		return
	}
	result := s.checkImageBuildTarget(r.Context(), target)
	writeJSON(w, http.StatusOK, result)
}

func validateBuildTargetCredential(ctx context.Context, creds *credentials.Manager, credentialID string) error {
	meta, found, err := creds.CredentialByID(ctx, credentialID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("credential %q not found", credentialID)
	}
	if meta.Kind != "registry" {
		return fmt.Errorf("credential %q is not a registry credential", credentialID)
	}
	if meta.Owner != "none:" {
		return fmt.Errorf("credential %q must be admin-owned (unowned or the current admin's) to be used as a build target credential", credentialID)
	}
	return nil
}

func (s *Server) checkImageBuildTarget(ctx context.Context, target instances.ImageBuildTarget) map[string]interface{} {
	cred, err := s.creds.MergedDockerConfigJSON(ctx, []string{target.Credential})
	if err != nil {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("reading credential: %v", err)}
	}
	// Parse the docker config to extract server, username, password
	var dockerCfg struct {
		Auths map[string]struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"auths"`
	}
	if err := json.Unmarshal([]byte(cred), &dockerCfg); err != nil {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("parsing credential: %v", err)}
	}

	var server, username, password string
	for srv, auth := range dockerCfg.Auths {
		server = srv
		username = auth.Username
		password = auth.Password
	}
	if server == "" {
		return map[string]interface{}{"ok": false, "error": "credential does not cover the configured registry"}
	}

	// Use a plain registry v2 token-auth HTTP check
	result := checkRegistryPushAccess(server, target.Registry, username, password)
	return result
}

func checkRegistryPushAccess(server, registry, username, password string) map[string]interface{} {
	// Ping /v2/ first
	pingURL := server + "/v2/"
	resp, err := http.Get(pingURL)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("pinging registry: %v", err)}
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusUnauthorized {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("registry ping returned %d", resp.StatusCode)}
	}

	// Token auth for push
	repo := strings.TrimPrefix(registry, server+"/")
	tokenURL := strings.TrimSuffix(server, "/v2/") + "/token"
	tokenReq := fmt.Sprintf("%s?service=%s&scope=repository:%s:push,pull", tokenURL, server, repo)
	tokenResp, err := http.Get(tokenReq)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("token request: %v", err)}
	}
	defer tokenResp.Body.Close()

	if tokenResp.StatusCode != http.StatusOK {
		return map[string]interface{}{"ok": false, "error": fmt.Sprintf("token request returned %d — check registry, credential, and permissions", tokenResp.StatusCode)}
	}

	return map[string]interface{}{"ok": true, "message": "push access confirmed"}
}

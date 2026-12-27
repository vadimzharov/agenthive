package apiserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func buildBasePullCredential(base imagebuilds.BaseToolbox, entries []instances.HarnessToolImage) string {
	switch base.Source {
	case imagebuilds.BaseToolboxBuiltin:
		for _, entry := range entries {
			if entry.IsDefault {
				return entry.PullCredential
			}
		}
	case imagebuilds.BaseToolboxCatalog:
		for _, entry := range entries {
			if entry.Name == base.CatalogEntry {
				return entry.PullCredential
			}
		}
	}
	return base.PullCredential
}

func (s *Server) handleStartImageBuild(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag string `json:"tag,omitempty"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	recipe, err := s.imageRecipes.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		if errors.Is(err, imagebuilds.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	target, err := s.agentSettings.GetImageBuildTarget(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if target.Registry == "" || target.Credential == "" {
		writeError(w, http.StatusBadRequest, errors.New("image build target is not configured"))
		return
	}
	now := time.Now().UTC()
	tag := body.Tag
	if tag == "" {
		tag = imagebuilds.DefaultBuildTag(recipe.Name, now)
	}
	if err = imagebuilds.ValidateBuildTag(tag); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	builtinRepo, builtinTag, err := s.agentSettings.GetToolsImage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	builtin := builtinRepo + ":" + builtinTag
	catalogEntries, _, err := s.agentSettings.GetHarnessToolImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	catalog := map[string]string{}
	for _, entry := range catalogEntries {
		catalog[entry.Name] = entry.Repository + ":" + entry.Tag
	}
	base, err := imagebuilds.ResolveBaseToolbox(recipe.BaseToolbox, builtin, catalog)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// For agent recipes, resolve build args from the live AgentDefinition
	buildArgs := map[string]string{}
	var buildDefID, buildCLIVersion string
	if recipe.DefinitionID != "" {
		def, defErr := s.getDefinition(r.Context(), recipe.DefinitionID)
		if defErr != nil {
			if apierrors.IsNotFound(defErr) {
				writeError(w, http.StatusUnprocessableEntity, fmt.Errorf("AgentDefinition %q not found", recipe.DefinitionID))
			} else {
				writeError(w, http.StatusInternalServerError, defErr)
			}
			return
		}
		if def.Spec.Install.NPM == nil {
			writeError(w, http.StatusUnprocessableEntity, fmt.Errorf("AgentDefinition %q does not use install.npm", recipe.DefinitionID))
			return
		}
		npm := def.Spec.Install.NPM
		buildArgs["AGENT_BASE_IMAGE"] = def.Spec.Install.BaseImage
		buildArgs["AGENT_PACKAGE"] = npm.Package
		buildArgs["AGENT_VERSION"] = npm.Version
		if npm.Integrity != "" {
			buildArgs["AGENT_INTEGRITY"] = npm.Integrity
		}
		buildArgs["AGENT_IGNORE_SCRIPTS"] = fmt.Sprintf("%v", npm.IgnoreScripts)
		if npm.Bin != "" {
			buildArgs["AGENT_BIN"] = npm.Bin
		}
		buildDefID = recipe.DefinitionID
		buildCLIVersion = npm.Version
	}
	pullID := buildBasePullCredential(recipe.BaseToolbox, catalogEntries)
	dockerConfig, err := imagebuilds.MergeBuildCredentials(r.Context(), s.creds, target.Credential, pullID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	images, err := s.agentSettings.GetHarnessCapabilityImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	buildkitIsolation, err := s.agentSettings.GetBuildkitIsolationSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	buildkitTag := images.BuildkitTag
	if buildkitTag == "" {
		buildkitTag = "latest"
	}
	record, err := s.imageBuilds.Start(r.Context(), imagebuilds.JobInput{Recipe: recipe, BuildTarget: target.Registry, BaseImage: base, DockerConfigJSON: dockerConfig, BuildKitImage: images.BuildkitRepository + ":" + buildkitTag, UserNamespace: &buildkitIsolation.UserNamespace, BuildArgs: buildArgs, Build: imagebuilds.BuildRecord{Tag: tag, DefinitionID: buildDefID, CLIVersion: buildCLIVersion}}, actor.From(r.Context()))
	if err != nil {
		status := http.StatusInternalServerError
		if err.Error() == "build target is not configured" {
			status = http.StatusBadRequest
		} else if errors.Is(err, imagebuilds.ErrBuildActive) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusAccepted, record)
}

func (s *Server) handleListImageBuilds(w http.ResponseWriter, r *http.Request) {
	items, err := s.imageBuilds.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *Server) handleGetImageBuild(w http.ResponseWriter, r *http.Request) {
	item, err := s.imageBuilds.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, imagebuilds.ErrBuildNotFound) {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, item)
}
func (s *Server) handleCancelImageBuild(w http.ResponseWriter, r *http.Request) {
	item, err := s.imageBuilds.Cancel(r.Context(), r.PathValue("id"), actor.From(r.Context()))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, imagebuilds.ErrBuildNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, imagebuilds.ErrBuildFinished) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
func (s *Server) handleImageBuildLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	item, err := s.imageBuilds.History().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	job, err := s.provisioner.KubernetesClient().BatchV1().Jobs(imagebuilds.BuildNamespace).Get(r.Context(), item.JobName, metav1.GetOptions{})
	if err != nil || job == nil {
		if buildLogsNotStarted(item.Status) {
			writeBuildLogsNotStarted(w)
			return
		}
		writeError(w, http.StatusNotFound, errors.New("build logs expire with the Job"))
		return
	}
	pods, err := s.provisioner.KubernetesClient().CoreV1().Pods(imagebuilds.BuildNamespace).List(r.Context(), metav1.ListOptions{LabelSelector: imagebuilds.BuildIDLabel + "=" + item.ID})
	if err != nil || len(pods.Items) == 0 {
		if buildLogsNotStarted(item.Status) {
			writeBuildLogsNotStarted(w)
			return
		}
		writeError(w, http.StatusNotFound, errors.New("build logs expire with the Job"))
		return
	}
	follow := r.URL.Query().Get("follow") != "false"
	stream, err := s.provisioner.KubernetesClient().CoreV1().Pods(imagebuilds.BuildNamespace).GetLogs(pods.Items[0].Name, &corev1.PodLogOptions{Container: "buildkit", Follow: follow}).Stream(r.Context())
	if err != nil {
		if buildLogsNotStarted(item.Status) {
			writeBuildLogsNotStarted(w)
			return
		}
		writeError(w, http.StatusNotFound, errors.New("build logs expire with the Job"))
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	copyFlushing(w, stream)
}

func buildLogsNotStarted(status string) bool {
	return status == imagebuilds.BuildPending || status == imagebuilds.BuildRunning
}

func writeBuildLogsNotStarted(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_, _ = io.WriteString(w, `{"error":"build logs are not available yet","code":"build_not_started"}`+"\n")
}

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
	target.Architecture = runtime.GOARCH
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleSetImageBuildTarget(w http.ResponseWriter, r *http.Request) {
	var req instances.ImageBuildTarget
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.Registry) == "" {
		if err := s.agentSettings.SetImageBuildTarget(r.Context(), instances.ImageBuildTarget{}); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, instances.ImageBuildTarget{})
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

func (s *Server) checkImageBuildTarget(ctx context.Context, target instances.ImageBuildTarget) registryCheckResult {
	cred, err := s.creds.MergedDockerConfigJSON(ctx, []string{target.Credential})
	if err != nil {
		return registryCheckResult{Error: fmt.Sprintf("reading credential: %v", err)}
	}
	// Parse the docker config to extract server, username, password
	var dockerCfg struct {
		Auths map[string]struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"auths"`
	}
	if err := json.Unmarshal([]byte(cred), &dockerCfg); err != nil {
		return registryCheckResult{Error: fmt.Sprintf("parsing credential: %v", err)}
	}

	var server, username, password string
	for srv, auth := range dockerCfg.Auths {
		server = srv
		username = auth.Username
		password = auth.Password
	}
	if server == "" {
		return registryCheckResult{Error: "credential does not cover the configured registry"}
	}

	// Use a plain registry v2 token-auth HTTP check
	result := checkRegistryPushAccess(server, target.Registry, username, password)
	return result
}

type registryCheckResult struct {
	OK          bool   `json:"ok"`
	PushGranted bool   `json:"pushGranted"`
	Error       string `json:"error,omitempty"`
}

func checkRegistryPushAccess(server, registry, username, password string) registryCheckResult {
	server = normalizeRegistryServer(server)
	base, err := url.Parse(server)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return registryCheckResult{Error: "invalid registry server"}
	}
	base.Path = strings.TrimSuffix(base.Path, "/") + "/v2/"
	base.RawQuery = ""
	client := &http.Client{Timeout: 10 * time.Second}
	ping, err := http.NewRequest(http.MethodGet, base.String(), nil)
	if err != nil {
		return registryCheckResult{Error: fmt.Sprintf("building registry request: %v", err)}
	}
	resp, err := client.Do(ping)
	if err != nil {
		return registryCheckResult{Error: fmt.Sprintf("pinging registry: %v", err)}
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	status := resp.StatusCode
	resp.Body.Close()
	if status == http.StatusOK {
		return registryCheckResult{OK: true}
	}
	if status != http.StatusUnauthorized {
		return registryCheckResult{Error: fmt.Sprintf("registry ping returned %d", status)}
	}

	if strings.HasPrefix(strings.ToLower(challenge), "basic ") {
		ping, _ = http.NewRequest(http.MethodGet, base.String(), nil)
		ping.SetBasicAuth(username, password)
		resp, err = client.Do(ping)
		if err != nil {
			return registryCheckResult{Error: fmt.Sprintf("checking registry credentials: %v", err)}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return registryCheckResult{Error: fmt.Sprintf("registry rejected credentials (status %d)", resp.StatusCode)}
		}
		return registryCheckResult{OK: true}
	}
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return registryCheckResult{Error: "registry returned an unsupported authentication challenge"}
	}
	params, err := parseAuthChallenge(challenge[len("Bearer "):])
	if err != nil || params["realm"] == "" {
		return registryCheckResult{Error: "registry returned an invalid bearer challenge"}
	}
	// Probe a repository below the configured prefix. The prefix can name a
	// registry project (for example, a Harbor project), not a repository.
	// Strip scheme from registry so it matches base.Host.
	registryPath := registry
	if idx := strings.Index(registry, "://"); idx >= 0 {
		registryPath = registry[idx+3:]
	}
	repository := strings.Trim(strings.TrimPrefix(registryPath, base.Host+"/"), "/") + "/agenthive-build-probe"
	tokenURL, err := url.Parse(params["realm"])
	if err != nil {
		return registryCheckResult{Error: "registry returned an invalid token realm"}
	}
	tokenURL = base.ResolveReference(tokenURL)
	query := tokenURL.Query()
	if service := params["service"]; service != "" {
		query.Set("service", service)
	}
	query.Set("scope", "repository:"+repository+":push,pull")
	tokenURL.RawQuery = query.Encode()
	tokenReq, err := http.NewRequest(http.MethodGet, tokenURL.String(), nil)
	if err != nil {
		return registryCheckResult{Error: "invalid token request"}
	}
	tokenReq.SetBasicAuth(username, password)
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		return registryCheckResult{Error: fmt.Sprintf("requesting registry token: %v", err)}
	}
	defer tokenResp.Body.Close()
	if tokenResp.StatusCode != http.StatusOK {
		return registryCheckResult{Error: fmt.Sprintf("registry rejected credentials (status %d)", tokenResp.StatusCode)}
	}
	var tokenBody struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(tokenResp.Body, 1<<20)).Decode(&tokenBody); err != nil {
		return registryCheckResult{Error: "registry returned an invalid token response"}
	}
	token := tokenBody.Token
	if token == "" {
		token = tokenBody.AccessToken
	}
	granted, err := tokenGrantsPush(token, repository)
	if err != nil {
		return registryCheckResult{Error: "registry returned an unreadable access token"}
	}
	if !granted {
		return registryCheckResult{OK: true, Error: "registry credential does not grant push access"}
	}
	return registryCheckResult{OK: true, PushGranted: true}
}

func normalizeRegistryServer(server string) string {
	if !strings.Contains(server, "://") {
		return "https://" + server
	}
	return server
}

func parseAuthChallenge(raw string) (map[string]string, error) {
	params := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return nil, fmt.Errorf("invalid challenge parameter")
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		params[strings.ToLower(key)] = value
	}
	return params, nil
}

func tokenGrantsPush(token, repository string) (bool, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false, fmt.Errorf("not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false, err
	}
	var claims struct {
		Access []struct {
			Type    string   `json:"type"`
			Name    string   `json:"name"`
			Actions []string `json:"actions"`
		} `json:"access"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return false, err
	}
	for _, access := range claims.Access {
		if access.Type != "repository" || access.Name != repository {
			continue
		}
		for _, action := range access.Actions {
			if action == "push" {
				return true, nil
			}
		}
	}
	return false, nil
}

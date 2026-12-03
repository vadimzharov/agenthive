package apiserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

var maxUploadBytes int64 = 50 << 20

// SetMaxUploadBytes configures the shared terminal and Files tab upload cap.
func SetMaxUploadBytes(n int64) {
	if n > 0 {
		maxUploadBytes = n
	}
}

type instanceFileUploader interface {
	UploadFile(context.Context, instances.ShellTarget, string, int64, io.Reader) (string, error)
}

type destinationFileUploader interface {
	UploadFileTo(context.Context, instances.ShellTarget, string, string, string, bool, int64, io.Reader) (string, error)
}

type uploadCounter struct {
	reader   io.Reader
	n        int64
	tooLarge bool
}

func (c *uploadCounter) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.n += int64(n)
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		c.tooLarge = true
	}
	return n, err
}

func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("query parameter name is required"))
		return
	}
	if spec.Mode == "task" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("file uploads are not available for task instances"))
		return
	}
	dest := r.URL.Query().Get("dest")
	if dest == "" {
		dest = "uploads"
	}
	subpath := r.URL.Query().Get("subpath")
	overwrite := r.URL.Query().Get("overwrite") == "true"
	if raw := r.URL.Query().Get("overwrite"); raw != "" && raw != "true" && raw != "false" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("overwrite must be true or false"))
		return
	}
	root := ""
	switch dest {
	case "uploads":
		root = "/uploads"
	case "workspace":
		root = "/workspace"
	case "tmp":
		root = "/tmp"
	case "config":
		root = instances.ConfigHomePathFor(instances.AgentType(spec.AgentType))
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown destination"))
		return
	}
	cleanSub := path.Clean(subpath)
	if subpath != "" && (dest == "uploads" || strings.HasPrefix(cleanSub, "/") || cleanSub == ".." || strings.HasPrefix(cleanSub, "../") || len(subpath) > 200 || len(strings.Split(cleanSub, "/")) > 10) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid subpath"))
		return
	}
	for _, part := range strings.Split(cleanSub, "/") {
		if strings.HasPrefix(part, ".git") {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid subpath"))
			return
		}
	}
	if cleanSub == "." {
		cleanSub = ""
	}
	if r.ContentLength > maxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("File too large: the limit is 50 MiB, or less if this AgentHive's ingress sets a lower body-size limit."))
		return
	}
	if r.ContentLength < 0 {
		writeError(w, http.StatusLengthRequired, fmt.Errorf("Content-Length is required"))
		return
	}
	counter := &uploadCounter{reader: http.MaxBytesReader(w, r.Body, maxUploadBytes)}
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		switch {
		case errors.Is(err, instances.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, instances.ErrPodNotRunning):
			writeError(w, http.StatusBadRequest, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	uploader := s.uploadFile
	if uploader == nil {
		uploader = s.provisioner
	}
	finalName := instances.SanitizeUploadName(name)
	var resultPath string
	if dest == "uploads" {
		resultPath, err = uploader.UploadFile(r.Context(), target, name, r.ContentLength, counter)
	} else if advanced, ok := uploader.(destinationFileUploader); ok {
		resultPath, err = advanced.UploadFileTo(r.Context(), target, root, cleanSub, finalName, overwrite, r.ContentLength, counter)
	} else {
		err = fmt.Errorf("destination uploads are unavailable")
	}
	if err == nil && counter.n != r.ContentLength {
		err = instances.ErrUploadInterrupted
	}
	if err == nil && counter.tooLarge {
		err = &http.MaxBytesError{Limit: maxUploadBytes}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case counter.tooLarge || errors.As(err, &maxErr):
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("file exceeds 50 MiB upload limit"))
		case errors.Is(err, instances.ErrUploadsUnavailable):
			writeError(w, http.StatusConflict, err)
		case errors.Is(err, instances.ErrUploadDataFull):
			writeError(w, http.StatusInsufficientStorage, fmt.Errorf("%s volume full", map[string]string{"uploads": "Data", "workspace": "Workspace", "config": "Config", "tmp": "Data"}[dest]))
		case errors.Is(err, instances.ErrUploadExists):
			writeJSON(w, http.StatusConflict, map[string]interface{}{"error": "file already exists", "exists": true, "path": path.Join(root, cleanSub, finalName)})
		case errors.Is(err, instances.ErrUploadReadOnly):
			writeError(w, http.StatusBadRequest, fmt.Errorf("location is read-only"))
		case errors.Is(err, instances.ErrUploadInterrupted):
			writeError(w, http.StatusBadRequest, fmt.Errorf("upload interrupted"))
		default:
			log.Printf("upload to instance %s failed: %v", spec.ID, err)
			writeError(w, http.StatusInternalServerError, fmt.Errorf("upload failed"))
		}
		return
	}
	log.Printf("uploaded file to instance %s: dest=%s path=%s size=%d", spec.ID, dest, resultPath, counter.n)
	writeJSON(w, http.StatusCreated, map[string]interface{}{"path": resultPath, "name": finalName, "size": counter.n})
}

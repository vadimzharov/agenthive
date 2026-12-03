package apiserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const maxUploadBytes int64 = 50 << 20

type instanceFileUploader interface {
	UploadFile(context.Context, instances.ShellTarget, string, int64, io.Reader) (string, error)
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
	path, err := uploader.UploadFile(r.Context(), target, name, r.ContentLength, counter)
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
			writeError(w, http.StatusInsufficientStorage, err)
		case errors.Is(err, instances.ErrUploadInterrupted):
			writeError(w, http.StatusBadRequest, fmt.Errorf("upload interrupted"))
		default:
			log.Printf("upload to instance %s failed: %v", spec.ID, err)
			writeError(w, http.StatusInternalServerError, fmt.Errorf("upload failed"))
		}
		return
	}
	cleanName := instances.SanitizeUploadName(name)
	log.Printf("uploaded file to instance %s: %s (%d bytes)", spec.ID, instances.SanitizeUploadName(name), counter.n)
	writeJSON(w, http.StatusCreated, map[string]interface{}{"path": path, "name": cleanName, "size": counter.n})
}

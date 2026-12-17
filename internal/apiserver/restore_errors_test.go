package apiserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// A request refused because of a restore (#994) is a conflict, whichever
// status the handler picked for unexpected errors.
func TestWriteErrorRestoreConflicts(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		want   int
	}{
		{instances.ErrRestoreHold, http.StatusInternalServerError, http.StatusConflict},
		{fmt.Errorf("wrapped: %w", instances.ErrNotDeployed), http.StatusBadRequest, http.StatusConflict},
		{&instances.CredentialNeedsValueError{Names: []string{"gh"}}, http.StatusBadRequest, http.StatusConflict},
		{instances.ErrNotDeployed, http.StatusNotFound, http.StatusNotFound},
		{errors.New("other"), http.StatusInternalServerError, http.StatusInternalServerError},
	} {
		rec := httptest.NewRecorder()
		writeError(rec, tc.status, tc.err)
		if rec.Code != tc.want {
			t.Errorf("%v with %d: got %d, want %d", tc.err, tc.status, rec.Code, tc.want)
		}
	}
}

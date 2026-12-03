package apiserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type fakeInstanceUploader struct {
	path       string
	err        error
	name, body string
	root, sub  string
	overwrite  bool
}

func (f *fakeInstanceUploader) UploadFile(_ context.Context, _ instances.ShellTarget, name string, _ int64, r io.Reader) (string, error) {
	f.name = name
	b, _ := io.ReadAll(r)
	f.body = string(b)
	return f.path, f.err
}

func (f *fakeInstanceUploader) UploadFileTo(_ context.Context, _ instances.ShellTarget, root, sub, name string, overwrite bool, _ int64, r io.Reader) (string, error) {
	f.root, f.sub, f.name, f.overwrite = root, sub, name, overwrite
	b, _ := io.ReadAll(r)
	f.body = string(b)
	return f.path, f.err
}

func uploadTestInstance(t *testing.T, s *testServer, mode string) instances.StoredSpec {
	t.Helper()
	spec := instances.StoredSpec{Name: "upload-test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode, WorkloadName: "opencode-01", Mode: mode}
	if err := s.store.Reserve(context.Background(), spec, "upload-request"); err != nil {
		t.Fatal(err)
	}
	if mode != "task" {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "opencode-01-0", Namespace: spec.Namespace}, Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", Ready: true}}}}
		if _, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return spec
}

func uploadRequest(spec instances.StoredSpec, subject, body string) *http.Request {
	ctx := actor.With(context.Background(), subject)
	ctx = withIdentity(ctx, Identity{Subject: subject}, "user")
	r := httptest.NewRequest(http.MethodPost, "/api/instances/"+spec.ID+"/files?name=screen.png", strings.NewReader(body)).WithContext(ctx)
	r.SetPathValue("id", spec.ID)
	return r
}

func TestHandleUploadFileSuccessAndErrors(t *testing.T) {
	t.Run("success streams body and returns shape", func(t *testing.T) {
		s := newTestServer(t)
		spec := uploadTestInstance(t, s, "persistent")
		fake := &fakeInstanceUploader{path: "/home/claude/.cache/agenthive-uploads/20261202-153012-a1b2-screen.png"}
		s.uploadFile = fake
		rec := httptest.NewRecorder()
		s.handleUploadFile(rec, uploadRequest(spec, "local:alice", "bytes"))
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var got struct {
			Path string `json:"path"`
			Name string `json:"name"`
			Size int64  `json:"size"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Path != fake.path || got.Name != "screen.png" || got.Size != 5 || fake.name != "screen.png" || fake.body != "bytes" {
			t.Fatalf("response=%+v uploader=%+v", got, fake)
		}
	})
	t.Run("missing name", func(t *testing.T) {
		s := newTestServer(t)
		spec := uploadTestInstance(t, s, "persistent")
		r := uploadRequest(spec, "local:alice", "bytes")
		r.URL.RawQuery = ""
		rec := httptest.NewRecorder()
		s.handleUploadFile(rec, r)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
	tests := []struct {
		name          string
		subject       string
		mode          string
		contentLength int64
		uploadErr     error
		want          int
	}{
		{name: "not owner", subject: "local:bob", mode: "persistent", want: http.StatusNotFound},
		{name: "task instance", subject: "local:alice", mode: "task", want: http.StatusBadRequest},
		{name: "oversize", subject: "local:alice", mode: "persistent", contentLength: maxUploadBytes + 1, want: http.StatusRequestEntityTooLarge},
		{name: "interrupted body", subject: "local:alice", mode: "persistent", contentLength: 5, want: http.StatusBadRequest},
		{name: "old instance", subject: "local:alice", mode: "persistent", uploadErr: instances.ErrUploadsUnavailable, want: http.StatusConflict},
		{name: "data full", subject: "local:alice", mode: "persistent", uploadErr: instances.ErrUploadDataFull, want: http.StatusInsufficientStorage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			spec := uploadTestInstance(t, s, tc.mode)
			s.uploadFile = &fakeInstanceUploader{err: tc.uploadErr}
			r := uploadRequest(spec, tc.subject, "x")
			if tc.contentLength != 0 {
				r.ContentLength = tc.contentLength
			}
			rec := httptest.NewRecorder()
			s.handleUploadFile(rec, r)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	t.Run("requires content length", func(t *testing.T) {
		s := newTestServer(t)
		spec := uploadTestInstance(t, s, "persistent")
		r := uploadRequest(spec, "local:alice", "x")
		r.ContentLength = -1
		rec := httptest.NewRecorder()
		s.handleUploadFile(rec, r)
		if rec.Code != http.StatusLengthRequired {
			t.Fatalf("status=%d want=411 body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestHandleUploadDestinationErrorsAndOverwrite(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		uploadErr   error
		want        int
		overwrite   bool
	}{
		{"exists", "dest=workspace&subpath=repo&name=a.txt", instances.ErrUploadExists, http.StatusConflict, false},
		{"read only", "dest=config&name=a.txt", instances.ErrUploadReadOnly, http.StatusBadRequest, false},
		{"overwrite reaches uploader", "dest=workspace&overwrite=true&name=a.txt", nil, http.StatusCreated, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			spec := uploadTestInstance(t, s, "persistent")
			fake := &fakeInstanceUploader{path: "/workspace/repo/a.txt", err: tc.uploadErr}
			s.uploadFile = fake
			r := uploadRequest(spec, "local:alice", "bytes")
			r.URL.RawQuery = tc.query
			rec := httptest.NewRecorder()
			s.handleUploadFile(rec, r)
			if rec.Code != tc.want {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if tc.want == http.StatusConflict && (!strings.Contains(rec.Body.String(), `"exists":true`) || !strings.Contains(rec.Body.String(), `"path":"/workspace/repo/a.txt"`)) {
				t.Fatalf("bad conflict shape: %s", rec.Body.String())
			}
			if tc.name == "overwrite reaches uploader" && (!fake.overwrite || fake.root != "/workspace" || fake.name != "a.txt") {
				t.Fatalf("uploader args: %+v", fake)
			}
		})
	}
}

func TestUploadRouteContentTypeThroughMiddleware(t *testing.T) {
	s := newAuthTestServer()
	hit := false
	s.routeRaw("POST /api/instances/{id}/files", public, func(w http.ResponseWriter, _ *http.Request) { hit = true; w.WriteHeader(http.StatusCreated) })
	for _, tc := range []struct {
		ct   string
		want int
	}{
		{"application/octet-stream", http.StatusCreated},
		{"image/png", http.StatusUnsupportedMediaType},
		{"text/plain", http.StatusUnsupportedMediaType},
		{"multipart/form-data; boundary=x", http.StatusUnsupportedMediaType},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/instances/x/files", strings.NewReader("x"))
		req.Header.Set("Content-Type", tc.ct)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("Content-Type %q: status=%d want=%d", tc.ct, rec.Code, tc.want)
		}
		if (tc.want == http.StatusCreated) != hit {
			t.Errorf("Content-Type %q: handler hit=%v", tc.ct, hit)
		}
		hit = false
	}
	// A different mutating route retains the JSON-only CSRF requirement.
	s.route("POST /api/instances/check", public, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	req := httptest.NewRequest(http.MethodPost, "/api/instances/check", strings.NewReader("x"))
	req.Header.Set("Content-Type", "application/octet-stream")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("other route status=%d want 415", rec.Code)
	}
}

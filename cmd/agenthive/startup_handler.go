package main

import (
	"net/http"
	"sync/atomic"
)

// startupHandler serves /healthz with 200 and everything else with 503
// while AgentHive is starting up. Once the real handler is installed via
// SetHandler, it delegates to that instead.
//
// This lets the liveness probe see the pod as alive during startup,
// while the readiness probe (and all other requests) correctly see it
// as not ready. The same listener is reused for both startup and normal
// operation, so there is no gap in which a probe is refused.
type startupHandler struct {
	handler atomic.Value // stores http.Handler, nil until SetHandler
}

func (h *startupHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if stored := h.handler.Load(); stored != nil {
		stored.(http.Handler).ServeHTTP(w, r)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}

// SetHandler swaps the startup handler for the real one.
func (h *startupHandler) SetHandler(handler http.Handler) {
	h.handler.Store(handler)
}

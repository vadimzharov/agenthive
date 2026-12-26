package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"
)

const passwordCheckHeader = "X-AgentHive-Password-Check"

func main() {
	password := os.Getenv("PASSWORD")
	socket := os.Getenv("AGENTHIVE_CODE_SERVER_SOCKET")
	handler, err := newPasswordHandler(password, socket)
	if err != nil {
		log.Fatal(err)
	}
	if err := http.ListenAndServe("0.0.0.0:8080", handler); err != nil {
		log.Fatal("password gate stopped")
	}
}

func newPasswordHandler(password, socket string) (http.Handler, error) {
	if password == "" {
		return nil, errors.New("PASSWORD must be set")
	}
	if socket == "" {
		return nil, errors.New("AGENTHIVE_CODE_SERVER_SOCKET must be set")
	}
	target, _ := url.Parse("http://code-server")
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Director = nil
	proxy.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		},
	}
	proxy.FlushInterval = -1
	proxy.Rewrite = func(request *httputil.ProxyRequest) {
		request.Out.Host = request.In.Host
		request.Out.Header.Del("Authorization")
	}
	want := sha256.Sum256([]byte(password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(passwordCheckHeader, "1")
		_, supplied, ok := r.BasicAuth()
		got := sha256.Sum256([]byte(supplied))
		if !ok || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="code-server"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	}), nil
}

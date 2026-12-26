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
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const passwordCheckHeader = "X-AgentHive-Password-Check"

func main() {
	code, err := runCodeServer("code-server", os.Args[1:], os.Environ())
	if err != nil {
		log.Print(err)
	}
	os.Exit(code)
}

func runCodeServer(program string, args, environ []string) (int, error) {
	password := envValue(environ, "PASSWORD")
	if password == "" {
		return 1, errors.New("PASSWORD must be set")
	}
	socketDir, err := os.MkdirTemp("", "agenthive-code-server-")
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(socketDir)
	socket := filepath.Join(socketDir, "code-server.sock")
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	child := exec.Command(program, childArgs(args, socket)...)
	child.Env = childEnvironment(environ)
	if err := child.Start(); err != nil {
		return 1, err
	}
	wait := make(chan error, 1)
	go func() { wait <- child.Wait() }()
	ready, childErr, startupSignal := waitForSocket(socket, wait, signals)
	if !ready {
		if startupSignal != nil {
			_ = forwardSignal(child.Process, startupSignal)
			childErr = <-wait
			return processCode(childErr), childErr
		}
		if childErr == nil {
			_ = child.Process.Kill()
			childErr = <-wait
			return processCode(childErr), errors.New("code-server socket did not become ready")
		}
		return processCode(childErr), childErr
	}
	handler, err := newPasswordHandler(password, socket)
	if err != nil {
		_ = child.Process.Kill()
		return processCode(<-wait), err
	}
	listener, err := net.Listen("tcp", "0.0.0.0:8080")
	if err != nil {
		_ = child.Process.Kill()
		return processCode(<-wait), err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	select {
	case sig := <-signals:
		_ = forwardSignal(child.Process, sig)
		err := <-wait
		_ = server.Close()
		<-serveDone
		return processCode(err), err
	case err := <-wait:
		_ = server.Close()
		<-serveDone
		return processCode(err), err
	case err := <-serveDone:
		_ = child.Process.Kill()
		childErr := <-wait
		if err == http.ErrServerClosed {
			return processCode(childErr), childErr
		}
		return 1, err
	}
}

func forwardSignal(process *os.Process, sig os.Signal) error {
	signal, ok := sig.(syscall.Signal)
	if !ok {
		return errors.New("unsupported termination signal")
	}
	return process.Signal(signal)
}

func envValue(environ []string, key string) string {
	prefix := key + "="
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

func childEnvironment(environ []string) []string {
	result := make([]string, 0, len(environ))
	for _, entry := range environ {
		if strings.HasPrefix(entry, "PASSWORD=") || strings.HasPrefix(entry, "HASHED_PASSWORD=") || strings.HasPrefix(entry, "AGENTHIVE_CODE_SERVER_SOCKET=") {
			continue
		}
		result = append(result, entry)
	}
	return result
}

func childArgs(args []string, socket string) []string {
	filtered := make([]string, 0, len(args)+6)
	for i := 0; i < len(args); i++ {
		if args[i] == "--bind-addr" {
			i++
			continue
		}
		if strings.HasPrefix(args[i], "--bind-addr=") {
			continue
		}
		filtered = append(filtered, args[i])
	}
	return append(filtered, "--auth", "none", "--socket", socket, "--socket-mode", "600")
}

func waitForSocket(socket string, childDone <-chan error, signals <-chan os.Signal) (bool, error, os.Signal) {
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		conn, err := net.DialTimeout("unix", socket, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true, nil, nil
		}
		select {
		case err := <-childDone:
			return false, err, nil
		case sig := <-signals:
			return false, nil, sig
		case <-deadline.C:
			return false, nil, nil
		case <-ticker.C:
		}
	}
}

func processCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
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
	proxy.ModifyResponse = func(response *http.Response) error {
		response.Header.Del(passwordCheckHeader)
		response.Header.Set(passwordCheckHeader, "1")
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		w.Header().Set(passwordCheckHeader, "1")
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
	}
	proxy.Rewrite = func(request *httputil.ProxyRequest) {
		request.Out.URL.Scheme = target.Scheme
		request.Out.URL.Host = target.Host
		request.Out.Host = request.In.Host
		for name, values := range request.In.Header {
			if strings.EqualFold(name, "Forwarded") || strings.HasPrefix(strings.ToLower(name), "x-forwarded-") {
				request.Out.Header[name] = append([]string(nil), values...)
			}
		}
		request.Out.Header.Del("Authorization")
	}
	want := sha256.Sum256([]byte(password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, supplied, ok := r.BasicAuth()
		got := sha256.Sum256([]byte(supplied))
		if !ok || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			w.Header().Set(passwordCheckHeader, "1")
			w.Header().Set("WWW-Authenticate", `Basic realm="code-server"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	}), nil
}

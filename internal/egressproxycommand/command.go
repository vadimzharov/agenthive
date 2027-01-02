// Package egressproxycommand runs the standalone forward proxy process.
package egressproxycommand

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxy"
)

// RunCommand starts the HTTP proxy and its TLS control server.
func RunCommand(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("agenthive egress-proxy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", ":3128", "HTTP proxy listen address")
	controlListen := fs.String("control-listen", ":8444", "HTTPS control listen address")
	cert := fs.String("cert-file", "/var/run/agenthive-egress-proxy/tls.crt", "control TLS certificate")
	key := fs.String("key-file", "/var/run/agenthive-egress-proxy/tls.key", "control TLS key")
	secret := fs.String("secret-file", "/var/run/agenthive-egress-proxy/secret", "control bearer secret")
	blockedRaw := fs.String("blocked-cidrs", "", "comma-separated cluster address ranges to refuse")
	domain := fs.String("cluster-domain", "cluster.local", "cluster DNS domain")
	drain := fs.Duration("drain", 10*time.Minute, "maximum time to drain open tunnels")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: agenthive egress-proxy [flags]")
	}
	if *drain < 0 {
		return errors.New("--drain must not be negative")
	}
	blocked, err := parsePrefixes(*blockedRaw)
	if err != nil {
		return err
	}
	if _, err := os.ReadFile(*secret); err != nil {
		return fmt.Errorf("read proxy secret: %w", err)
	}
	registry := egressproxy.NewRegistry()
	proxy, err := egressproxy.NewProxy(egressproxy.Dialer{Blocked: blocked}, *domain, registry, nil)
	if err != nil {
		return err
	}
	quietLog := log.New(io.Discard, "", 0)
	proxyServer := &http.Server{Addr: *listen, Handler: proxy.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10, ErrorLog: quietLog}
	controlServer := &http.Server{Addr: *controlListen, Handler: &egressproxy.Control{Registry: registry, SecretFile: *secret}, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10, TLSConfig: egressproxy.TLSConfig(*cert, *key), ErrorLog: quietLog}
	proxyLn, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	proxyLn = egressproxy.NewSourceLimitListener(proxyLn, 1100)
	controlLn, err := net.Listen("tcp", *controlListen)
	if err != nil {
		_ = proxyLn.Close()
		return err
	}
	errCh := make(chan error, 2)
	go func() { errCh <- proxyServer.Serve(proxyLn) }()
	go func() { errCh <- controlServer.ServeTLS(controlLn, "", "") }()
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	return drainServers(ctx, proxyServer, controlServer, registry, 5*time.Second, *drain, proxy.WaitTunnels)
}

func drainServers(_ context.Context, proxyServer, controlServer *http.Server, registry *egressproxy.Registry, grace, limit time.Duration, waitTunnels func(context.Context)) error {
	registry.Drain()
	time.Sleep(grace)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if err := proxyServer.Shutdown(shutdownCtx); err != nil {
		_ = proxyServer.Close()
	}
	if waitTunnels != nil {
		waitTunnels(shutdownCtx)
	}
	if controlServer != nil {
		_ = controlServer.Shutdown(context.Background())
	}
	return nil
}

func parsePrefixes(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(item))
		if err != nil {
			return nil, fmt.Errorf("invalid blocked CIDR %q", strings.TrimSpace(item))
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

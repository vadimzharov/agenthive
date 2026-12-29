// Package chatcommand runs the standalone chat service process.
package chatcommand

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatserver"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

// RunCommand starts the chat HTTPS API using mounted credential files.
func RunCommand(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("agenthive chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	data := fs.String("data-dir", "/var/lib/agenthive-chat", "database directory")
	cert := fs.String("cert-file", "/var/run/agenthive-chat/tls.crt", "TLS certificate file")
	key := fs.String("key-file", "/var/run/agenthive-chat/tls.key", "TLS key file")
	secret := fs.String("secret-file", "/var/run/agenthive-chat/secret", "bearer secret file")
	telegramToken := fs.String("telegram-token-file", "/var/run/telegram/token", "optional Telegram token file")
	telegramBase := fs.String("telegram-api-base", "", "Telegram API base URL (tests only)")
	addr := fs.String("listen", ":8443", "HTTPS listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: agenthive chat [flags]")
	}
	if err := os.MkdirAll(*data, 0700); err != nil {
		return fmt.Errorf("create chat data directory: %w", err)
	}
	store, err := chatstore.Open(filepath.Join(*data, "chat.db"), nil)
	if err != nil {
		return err
	}
	defer store.Shutdown()
	if _, err := os.ReadFile(*secret); err != nil {
		return fmt.Errorf("read chat secret: %w", err)
	}
	srv := &http.Server{Addr: *addr, Handler: &chatserver.Server{Service: store, SecretFile: *secret}, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	// GetCertificate reloads projected Secret files, which Kubernetes rotates atomically.
	srv.TLSConfig.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		pair, err := tls.LoadX509KeyPair(*cert, *key)
		if err != nil {
			return nil, err
		}
		return &pair, nil
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errch := make(chan error, 1)
	go func() { errch <- srv.ListenAndServeTLS("", "") }()
	go watchTelegram(ctx, *telegramToken, *telegramBase, store, stderr)
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := store.CleanHistory(ctx); err != nil {
					fmt.Fprintf(stderr, "chat history cleanup failed: %v\n", err)
				}
			}
		}
	}()
	select {
	case err := <-errch:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

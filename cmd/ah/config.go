package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// config holds the resolved connection parameters.
type config struct {
	url string
	key string
	ca  string
}

// resolveConfig looks up URL, API key and CA bundle from flags then environment.
// Key is tried from: --key-file flag value, in-pod key file, AGENTHIVE_API_KEY env.
// URL is tried from: --url flag, AGENTHIVE_URL env.
// CA is tried from: --ca-file flag, AGENTHIVE_CA_FILE env.
func resolveConfig(urlFlag, keyFileFlag, caFlag string) (*config, error) {
	url := urlFlag
	if url == "" {
		url = os.Getenv("AGENTHIVE_URL")
	}

	key := ""
	if keyFileFlag != "" {
		b, err := os.ReadFile(filepath.Clean(keyFileFlag))
		if err != nil {
			return nil, fmt.Errorf("read key file: %w", err)
		}
		key = strings.TrimSpace(string(b))
	}
	if key == "" {
		if b, err := os.ReadFile("/etc/agenthive/access/api-key"); err == nil {
			key = strings.TrimSpace(string(b))
		}
	}
	if key == "" {
		key = os.Getenv("AGENTHIVE_API_KEY")
	}

	ca := caFlag
	if ca == "" {
		ca = os.Getenv("AGENTHIVE_CA_FILE")
	}

	if url == "" {
		return nil, errors.New("--url or AGENTHIVE_URL is required")
	}
	if key == "" {
		return nil, errors.New("API key is required (set --key-file, AGENTHIVE_API_KEY, or run inside an agent pod)")
	}

	return &config{
		url: strings.TrimRight(url, "/"),
		key: key,
		ca:  ca,
	}, nil
}

// newHTTPClient creates an http.Client with the CA bundle if configured.
func newHTTPClient(caFile string) (*http.Client, error) {
	if caFile == "" {
		return &http.Client{}, nil
	}
	b, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(b) {
		return nil, errors.New("CA file contains no certificates")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	return &http.Client{Transport: tr}, nil
}

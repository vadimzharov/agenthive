package apiserver

import (
	"context"
	"net/netip"
	"testing"
)

func TestCheckProxyReachability(t *testing.T) {
	lookup := func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "public.example." {
			t.Fatalf("lookup host = %q", host)
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	for _, tc := range []struct{ url, want string }{
		{"https://8.8.8.8/model", "ok"},
		{"https://public.example/model", "ok"},
		{"https://localhost/model", "refused"},
		{"https://192.168.1.2/model", "refused"},
		{"https://mail.example:25/model", "refused"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			if got := checkProxyReachability(context.Background(), tc.url, nil, lookup); got.Result != tc.want {
				t.Fatalf("result = %q, want %q", got.Result, tc.want)
			}
		})
	}
	unknown := checkProxyReachability(context.Background(), "https://missing.example/", nil, func(context.Context, string) ([]netip.Addr, error) {
		return nil, context.DeadlineExceeded
	})
	if unknown.Result != "unknown" {
		t.Fatalf("lookup failure result = %q", unknown.Result)
	}
	blocked := checkProxyReachability(context.Background(), "https://public.example/", []netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")}, lookup)
	if blocked.Result != "refused" {
		t.Fatalf("blocked result = %q", blocked.Result)
	}
}

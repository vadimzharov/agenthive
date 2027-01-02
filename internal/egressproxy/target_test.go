package egressproxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func TestParseTarget(t *testing.T) {
	for _, raw := range []string{"github.com:443", "GitHub.com:443", "github.com.:443", "8.8.8.8:443", "[2001:4860:4860::8888]:443"} {
		if _, err := ParseTarget(raw, "cluster.local"); err != nil {
			t.Errorf("ParseTarget(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{"github.com:25", "github.com:0", "github.com:65536", "localhost:443", "single:443", "thing.svc:443", "x.local:443", "x.internal:443", "x.cluster.local:443", "bad host:443", "github.com..:443"} {
		if _, err := ParseTarget(raw, "cluster.local"); err == nil {
			t.Errorf("ParseTarget(%q) accepted", raw)
		}
	}
}

type fakeResolver struct {
	answers []netip.Addr
	calls   int
	fail    error
}

func (r *fakeResolver) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	r.calls++
	if network != "ip" || host != "example.com." {
		return nil, errors.New("lookup was not absolute")
	}
	if r.fail != nil {
		return nil, r.fail
	}
	if r.calls > 1 {
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	}
	return r.answers, nil
}

func TestDialerRejectsPrivateAndLooksUpOnce(t *testing.T) {
	r := &fakeResolver{answers: []netip.Addr{netip.MustParseAddr("10.0.0.1")}}
	target, _ := ParseTarget("example.com:443", "cluster.local")
	_, _, err := (Dialer{Resolver: r}).Connect(context.Background(), target)
	if err == nil || !IsAddressError(err) {
		t.Fatalf("Connect error = %v", err)
	}
	if r.calls != 1 {
		t.Fatalf("lookup calls = %d", r.calls)
	}
}

func TestDialerMixedAddressesUsesPublicOnly(t *testing.T) {
	r := &fakeResolver{answers: []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("8.8.8.8")}}
	target, _ := ParseTarget("example.com:443", "cluster.local")
	var attempted []netip.Addr
	wantErr := errors.New("stop after address capture")
	_, _, err := (Dialer{Resolver: r, dialIP: func(_ context.Context, addr netip.Addr, _ uint16) (net.Conn, error) {
		attempted = append(attempted, addr)
		return nil, wantErr
	}}).Connect(context.Background(), target)
	if !errors.Is(err, wantErr) || r.calls != 1 {
		t.Fatalf("Connect err=%v lookup calls=%d", err, r.calls)
	}
	if len(attempted) != 1 || attempted[0] != netip.MustParseAddr("8.8.8.8") {
		t.Fatalf("dial attempts = %v", attempted)
	}
}

func TestDialerTriesAtMostEightAnswers(t *testing.T) {
	answers := make([]netip.Addr, 10)
	for i := range answers {
		answers[i] = netip.MustParseAddr("8.8.8.8")
	}
	r := &fakeResolver{answers: answers}
	target, _ := ParseTarget("example.com:443", "cluster.local")
	attempts := 0
	_, _, _ = (Dialer{Resolver: r, dialIP: func(context.Context, netip.Addr, uint16) (net.Conn, error) {
		attempts++
		return nil, errors.New("dead")
	}}).Connect(context.Background(), target)
	if attempts != 8 {
		t.Fatalf("attempts=%d", attempts)
	}
}

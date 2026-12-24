package apiserver

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitorProxyAccessClosesWhenAccessIsLost(t *testing.T) {
	client, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, func(context.Context) (bool, error) {
			return false, nil
		})
	}()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remained open after access was lost")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop after closing connection")
	}
}

func TestMonitorProxyAccessToleratesTemporaryErrors(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, func(context.Context) (bool, error) {
			if calls.Add(1) <= 2 {
				return false, errors.New("temporary lookup failure")
			}
			return true, nil
		})
	}()
	deadline := time.After(time.Second)
	for calls.Load() < 3 {
		select {
		case <-deadline:
			t.Fatal("access checks did not recover from temporary errors")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor leaked after connection context ended")
	}
}

func TestMonitorProxyAccessClosesAfterRepeatedTemporaryErrors(t *testing.T) {
	client, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, func(context.Context) (bool, error) {
			return false, errors.New("temporary lookup failure")
		})
	}()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remained open after repeated temporary failures")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop after closing connection")
	}
}

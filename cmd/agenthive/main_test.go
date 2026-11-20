package main

import (
	"bytes"
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const testNS = "agenthive"

func TestEnsureProxyTokenKeyCreatesWhenAbsent(t *testing.T) {
	cs := fake.NewSimpleClientset()
	key, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 {
		t.Fatalf("key length = %d, want 32", len(key))
	}
	sec, err := cs.CoreV1().Secrets(testNS).Get(context.Background(), "agenthive-proxy-token-key", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Stored as Data (raw bytes), byte-identical to the key in use.
	if !bytes.Equal(sec.Data["key"], key) {
		t.Fatalf("stored key differs from returned key")
	}
	if len(sec.StringData) != 0 {
		t.Fatalf("StringData must not be used for the raw key")
	}
	// A second start reuses it.
	again, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, key) {
		t.Fatalf("second start got a different key")
	}
}

func TestEnsureProxyTokenKeyRejectsWrongLength(t *testing.T) {
	cs := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agenthive-proxy-token-key", Namespace: testNS},
		Data:       map[string][]byte{"key": []byte("short")},
	})
	if _, err := ensureProxyTokenKey(context.Background(), cs, testNS); err == nil {
		t.Fatal("expected an error for a 5-byte key")
	}
}

func TestEnsureProxyTokenKeyAlreadyExistsRace(t *testing.T) {
	winner := bytes.Repeat([]byte{7}, 32)
	cs := fake.NewSimpleClientset()
	// Simulate another replica creating the Secret between our Get and Create.
	cs.PrependReactor("create", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		_ = cs.Tracker().Add(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "agenthive-proxy-token-key", Namespace: testNS},
			Data:       map[string][]byte{"key": winner},
		})
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "secrets"}, "agenthive-proxy-token-key")
	})
	key, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(key, winner) {
		t.Fatalf("race path must return the winner's key")
	}
}

package agenthivetls

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const ChatSecretName = "agenthive-chat"

// EnsureChatSecret creates chat credentials once and renews the leaf before
// expiry. A valid Secret and its bearer secret are preserved across restarts.
func EnsureChatSecret(ctx context.Context, client kubernetes.Interface, namespace, service, clusterDomain string, now time.Time) (*corev1.Secret, error) {
	secrets := client.CoreV1().Secrets(namespace)
	sec, err := secrets.Get(ctx, ChatSecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec, err = Generate(service, namespace, clusterDomain, now)
		if err != nil {
			return nil, err
		}
		sec.Name = ChatSecretName
		sec.Namespace = namespace
		sec.Type = corev1.SecretTypeOpaque
		sec.Data["secret"] = make([]byte, 32)
		if _, err = rand.Read(sec.Data["secret"]); err != nil {
			return nil, err
		}
		sec.Data["secret"] = []byte(base64.RawURLEncoding.EncodeToString(sec.Data["secret"]))
		sec.Data["ca.crt"] = append([]byte(nil), sec.Data["ca.crt"]...)
		return secrets.Create(ctx, sec, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("read chat credentials: %w", err)
	}
	if len(sec.Data["secret"]) == 0 || len(sec.Data["ca.crt"]) == 0 {
		return nil, fmt.Errorf("chat credentials Secret is incomplete")
	}
	if LeafNeedsRenewal(sec, now) {
		if err = RenewLeaf(sec, service, namespace, clusterDomain, now); err != nil {
			return nil, err
		}
		sec, err = secrets.Update(ctx, sec, metav1.UpdateOptions{})
		if err != nil {
			return nil, fmt.Errorf("renew chat certificate: %w", err)
		}
	}
	return sec, nil
}

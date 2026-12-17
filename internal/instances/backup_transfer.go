package instances

import (
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// BackupTransfer is a one-use direct upload from the helper pod, registered
// by the API before the pod exists (#1076). The token never leaves the
// transfer, the helper pod's Secret and the API's constant-time compare.
type BackupTransfer interface {
	ID() string
	Token() string
	// Connected is closed when the helper pod's upload has been accepted.
	Connected() <-chan struct{}
	// Reader is the upload's body: a tar with one top-level directory per
	// volume role. It ends with the upload's error, or io.EOF.
	Reader() io.Reader
	// Invalidate refuses the upload from now on and ends Reader.
	Invalidate()
}

// How a backup's volumes are copied.
const (
	TransferDirect = "direct" // the helper pod uploads to AgentHive's in-cluster HTTPS port
	TransferExec   = "exec"   // through the Kubernetes API
)

const (
	// backupConnectWait is how long the helper pod has to connect before
	// the backup falls back to the Kubernetes API.
	backupConnectWait = 30 * time.Second

	backupTransferPolicy = "agenthive-backup-transfer"
	backupTransferSecret = "agenthive.io/backup-transfer"
	transferTokenDir     = "/transfer-token"
	transferStateDir     = "/transfer-state"
	transferCADir        = "/agenthive-ca"
	transferPath         = "/internal/transfers/"
)

// transferScript uploads every volume as one tar, then waits so that the
// Kubernetes API fallback can still use the pod. Its arguments are the URL
// and the roles; tar's exit status is kept for AgentHive to check, because
// curl can't report a tar that failed after the upload started.
//
// The tools image keeps curl in an alternate apk root with its own
// libraries (agents/agent-tools/Dockerfile), not on PATH. Without curl the
// script uploads nothing, and AgentHive falls back.
const transferScript = `url="$1"; shift
state=` + transferStateDir + `
apkroot=/opt/agent-tools-root
curl=$(command -v curl) libs=
if [ -z "$curl" ] && [ -x "$apkroot/usr/bin/curl" ]; then
  curl="$apkroot/usr/bin/curl" libs="$apkroot/usr/lib:$apkroot/lib"
fi
if [ -n "$curl" ]; then
  (tar -c -f - -C /backup "$@"; echo $? > "$state/tar-rc") |
    LD_LIBRARY_PATH="$libs" "$curl" -sS --fail --connect-timeout 20 --cacert ` + transferCADir + `/ca.crt -H @` + transferTokenDir + `/header -T - "$url"
  echo $? > "$state/curl-rc"
else
  echo "no curl in the tools image" > "$state/curl-rc"
fi
exec sleep 86400`

// transferURL is the in-cluster HTTPS address for transfer id, and false
// when in-cluster HTTPS is turned off.
func (p *Provisioner) transferURL(id string) (string, bool) {
	tls := p.internalTLS
	if tls == nil || !tls.Enabled || tls.Service == "" || tls.Namespace == "" {
		return "", false
	}
	return "https://" + tls.Service + "." + tls.Namespace + ".svc" + transferPath + id, true
}

// useDirectTransfer turns a helper pod into the uploading kind.
func useDirectTransfer(pod *corev1.Pod, url string, volumes []BackupVolume) {
	container := &pod.Spec.Containers[0]
	args := []string{"-c", transferScript, "sh", url}
	for _, volume := range volumes {
		args = append(args, volume.Role)
	}
	container.Command = append([]string{"sh"}, args...)
	optional := true
	readOnlyMode := int32(0o440)
	pod.Spec.Volumes = append(pod.Spec.Volumes,
		corev1.Volume{Name: "transfer-token", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: transferSecretName(pod.Name), DefaultMode: &readOnlyMode,
		}}},
		// Optional: a namespace without the CA only makes the upload fail,
		// and the backup falls back.
		corev1.Volume{Name: "agenthive-ca", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: agenthivetls.CAConfigMapName}, Optional: &optional,
		}}},
		corev1.Volume{Name: "transfer-state", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	)
	container.VolumeMounts = append(container.VolumeMounts,
		corev1.VolumeMount{Name: "transfer-token", MountPath: transferTokenDir, ReadOnly: true},
		corev1.VolumeMount{Name: "agenthive-ca", MountPath: transferCADir, ReadOnly: true},
		corev1.VolumeMount{Name: "transfer-state", MountPath: transferStateDir},
	)
}

func transferSecretName(pod string) string { return pod + "-transfer" }

// createTransferSecret stores the upload's Authorization header for the
// helper pod, owned by the pod so that it goes when the pod does.
func (p *Provisioner) createTransferSecret(ctx context.Context, pod *corev1.Pod, token string) error {
	controller := false
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      transferSecretName(pod.Name),
			Namespace: pod.Namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, backupTransferSecret: "true"},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID, Controller: &controller,
			}},
		},
		Type:       corev1.SecretTypeOpaque,
		StringData: map[string]string{"header": "Authorization: Bearer " + token},
	}
	_, err := p.k8s.CoreV1().Secrets(pod.Namespace).Create(ctx, secret, metav1.CreateOptions{})
	return err
}

// ensureTransferPolicy lets helper pods reach AgentHive's in-cluster HTTPS
// port, and DNS. It selects only helper pods, which then can't reach
// anything else. Kubernetes and Cilium both add allow rules together, so
// this also opens the way under the egress presets' Cilium policies.
func (p *Provisioner) ensureTransferPolicy(ctx context.Context, namespace string) error {
	tcp, udp := corev1.ProtocolTCP, corev1.ProtocolUDP
	https, dns := intstr.FromInt32(8443), intstr.FromInt32(53)
	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: backupTransferPolicy, Namespace: namespace,
			Labels: map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{transferLabel: "true"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{
					To: []networkingv1.NetworkPolicyPeer{{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": p.transferNamespace()}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agenthive"}},
					}},
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &https}},
				},
				{Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dns}, {Protocol: &tcp, Port: &dns}}},
			},
		},
	}
	_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
	}
	return err
}

func (p *Provisioner) transferNamespace() string {
	if p.internalTLS != nil && p.internalTLS.Namespace != "" {
		return p.internalTLS.Namespace
	}
	return p.cfg.AgentHiveNamespace
}

// deleteTransferObjects removes the transfer policy and token Secrets. The
// Secrets also go with their pod; this doesn't wait for that.
func (p *Provisioner) deleteTransferObjects(ctx context.Context, namespace string) {
	err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Delete(ctx, backupTransferPolicy, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		log.Printf("backup: deleting the transfer policy in %s: %v", namespace, err)
	}
	secrets, err := p.k8s.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{LabelSelector: backupTransferSecret + "=true"})
	if err != nil {
		log.Printf("backup: listing transfer Secrets in %s: %v", namespace, err)
		return
	}
	for _, secret := range secrets.Items {
		err := p.k8s.CoreV1().Secrets(namespace).Delete(ctx, secret.Name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			log.Printf("backup: deleting transfer Secret %s/%s: %v", namespace, secret.Name, err)
		}
	}
}

// waitForUpload waits until the helper pod's upload is accepted, or until
// the connect wait has passed since the pod started.
func waitForUpload(ctx context.Context, transfer BackupTransfer, deadline time.Time) (bool, error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-transfer.Connected():
		return true, nil
	case <-timer.C:
		return false, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// receiveDirect copies the helper pod's upload into the archive, reads it
// to the end and checks that tar in the pod succeeded.
func receiveDirect(ctx context.Context, ops backupOps, out *archive.Writer, transfer BackupTransfer, namespace, pod string, volumes []BackupVolume) error {
	if err := copyBackupTransfer(ctx, transfer, out, volumes); err != nil {
		return err
	}
	// What follows tar's end blocks is padding; the upload's error, if
	// any, comes at the end of the body.
	if _, err := io.Copy(io.Discard, transfer.Reader()); err != nil {
		return fmt.Errorf("receiving the upload: %w", err)
	}
	status, err := ops.exec(ctx, namespace, pod, []string{"cat", transferStateDir + "/tar-rc"})
	if err != nil {
		return fmt.Errorf("checking the helper pod's tar: %w", err)
	}
	defer status.Close()
	raw, err := io.ReadAll(io.LimitReader(status, 64))
	if err != nil {
		return fmt.Errorf("checking the helper pod's tar: %w", err)
	}
	if code := strings.TrimSpace(string(raw)); code != "0" {
		return fmt.Errorf("tar in the helper pod failed (exit status %q)", code)
	}
	return nil
}

func copyBackupTransfer(ctx context.Context, transfer BackupTransfer, out *archive.Writer, volumes []BackupVolume) error {
	allowed := make(map[string]bool, len(volumes))
	for _, volume := range volumes {
		allowed[volume.Role] = true
	}
	return copyBackupTransferTar(ctx, out, transfer.Reader(), allowed)
}

package egresspresetseeds

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func Builtins(namespace string) []*v1alpha1.EgressPreset {
	return []*v1alpha1.EgressPreset{builtin(namespace, "internet-only"), builtin(namespace, "unrestricted")}
}

func builtin(namespace, name string) *v1alpha1.EgressPreset {
	var cidrs []string
	switch name {
	case "internet-only":
		cidrs = []string{"0.0.0.0/0", "::/0"}
	case "unrestricted":
		cidrs = []string{"0.0.0.0/0", "::/0"}
	}
	rules := make([]networkingv1.NetworkPolicyEgressRule, 0, 2)
	for i, cidr := range cidrs {
		var except []string
		if name == "internet-only" && i == 0 {
			except = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}
		}
		if name == "internet-only" && i == 1 {
			except = []string{"fc00::/7", "fe80::/10"}
		}
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr, Except: except}}}})
	}
	display := map[string]string{"internet-only": "Internet only", "unrestricted": "Unrestricted"}[name]
	return &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Spec: v1alpha1.EgressPresetSpec{DisplayName: display, Attach: "optional", Egress: rules}}
}

func Seed(ctx context.Context, c client.Client, namespace string) error {
	for _, desired := range Builtins(namespace) {
		if err := seedOne(ctx, c, desired); err != nil {
			return fmt.Errorf("seeding egress preset %s: %w", desired.Name, err)
		}
	}
	return nil
}

func seedOne(ctx context.Context, c client.Client, desired *v1alpha1.EgressPreset) error {
	return crdseed.SeedOne(ctx, c, desired, hash(desired.Spec), crdseed.Accessors[*v1alpha1.EgressPreset]{
		SpecHash:                   func(p *v1alpha1.EgressPreset) (string, error) { return hash(p.Spec), nil },
		SpecValue:                  func(p *v1alpha1.EgressPreset) any { return p.Spec },
		SetSpec:                    func(dst, src *v1alpha1.EgressPreset) { dst.Spec = src.Spec },
		SeedHash:                   func(p *v1alpha1.EgressPreset) string { return p.Status.SeededHash },
		SetSeedHash:                func(p *v1alpha1.EgressPreset, v string) { p.Status.SeededHash = v },
		Newer:                      func(p *v1alpha1.EgressPreset) bool { return p.Status.NewerBuiltInAvailable },
		SetNewer:                   func(p *v1alpha1.EgressPreset, v bool) { p.Status.NewerBuiltInAvailable = v },
		IncrementBuiltInGeneration: func(*v1alpha1.EgressPreset) {},
	})
}

// Reset restores one built-in preset to the embedded version and reconciles
// its seed tracking metadata and status.
func Reset(ctx context.Context, c client.Client, namespace, name string) error {
	var desired *v1alpha1.EgressPreset
	for _, item := range Builtins(namespace) {
		if item.Name == name {
			desired = item
			break
		}
	}
	if desired == nil {
		return fmt.Errorf("unknown built-in egress preset %q", name)
	}
	var live v1alpha1.EgressPreset
	key := types.NamespacedName{Namespace: namespace, Name: name}
	if err := c.Get(ctx, key, &live); err != nil {
		return err
	}
	live.Spec = desired.Spec
	if err := c.Update(ctx, &live); err != nil {
		return err
	}
	return Seed(ctx, c, namespace)
}

func hash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

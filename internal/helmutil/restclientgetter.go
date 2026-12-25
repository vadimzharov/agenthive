package helmutil

import (
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	memcached "k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// restClientGetter adapts a *rest.Config (ours comes from in-cluster config
// or a kubeconfig -- see internal/k8sutil) into the
// genericclioptions.RESTClientGetter interface action.Configuration.Init
// requires. The stock genericclioptions.ConfigFlags implementation is built
// for CLI flag parsing against a real kubeconfig file/context; AgentHive
// usually has neither (in-cluster, bearer-token auth), so this is a small
// direct implementation instead.
//
// One of these is built per Helm action (fresh per Install/Upgrade/
// Uninstall call) with the target instance's namespace baked in, since
// that's what ToRawKubeConfigLoader().Namespace() defaults to for actions
// that ask for "the current namespace".
type restClientGetter struct {
	cfg       *rest.Config
	namespace string
}

// ToRESTConfig returns a copy: Helm's client factory sets GroupVersion and
// APIPath on it for every resource. With a shared config, two actions running
// at the same time can send each other's requests to the wrong API group
// ("persistentvolumeclaims.apps ... is forbidden").
func (g *restClientGetter) ToRESTConfig() (*rest.Config, error) {
	return rest.CopyConfig(g.cfg), nil
}

func (g *restClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	dc, err := discovery.NewDiscoveryClientForConfig(g.cfg)
	if err != nil {
		return nil, err
	}
	// In-memory cache only (no disk cache dir to manage) -- each
	// AgentHive action is short-lived, there's no long-running `helm`
	// process here to amortize a disk cache across.
	return memcached.NewMemCacheClient(dc), nil
}

func (g *restClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	dc, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	return restmapper.NewDeferredDiscoveryRESTMapper(dc), nil
}

// ToRawKubeConfigLoader synthesizes a minimal single-cluster/single-context
// kubeconfig in memory from the rest.Config AgentHive already has.
// Helm's kube.Factory calls this mainly to default an action's namespace
// when the caller didn't set one explicitly -- we always set Namespace
// explicitly on every action, but implement this properly anyway rather
// than returning a nil/panicking stub, since that's a latent crash waiting
// for the first Helm internal that doesn't take the easy path.
func (g *restClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	const contextName = "agenthive"

	apiCfg := clientcmdapi.NewConfig()

	cluster := clientcmdapi.NewCluster()
	cluster.Server = g.cfg.Host
	cluster.CertificateAuthorityData = g.cfg.CAData
	cluster.InsecureSkipTLSVerify = g.cfg.Insecure
	apiCfg.Clusters[contextName] = cluster

	authInfo := clientcmdapi.NewAuthInfo()
	authInfo.Token = g.cfg.BearerToken
	authInfo.TokenFile = g.cfg.BearerTokenFile
	authInfo.ClientCertificateData = g.cfg.CertData
	authInfo.ClientKeyData = g.cfg.KeyData
	apiCfg.AuthInfos[contextName] = authInfo

	kctx := clientcmdapi.NewContext()
	kctx.Cluster = contextName
	kctx.AuthInfo = contextName
	kctx.Namespace = g.namespace
	apiCfg.Contexts[contextName] = kctx
	apiCfg.CurrentContext = contextName

	return clientcmd.NewDefaultClientConfig(*apiCfg, &clientcmd.ConfigOverrides{})
}

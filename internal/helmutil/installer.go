// Package helmutil drives the agenthive-instance Helm chart as a library
// (the official helm.sh/helm/v3 SDK), one release per managed instance,
// release name == target namespace. Deliberately not shelling out to the
// `helm` CLI binary: in-process means no temp values files to clean up, no
// subprocess output to parse for errors, and no `helm` binary to bake into
// the AgentHive image.
package helmutil

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/client-go/rest"

	"github.com/vadimzharov/agenthive/charts"
)

// hookTimeout bounds how long Helm will wait for the chart's pre-install
// hook (templates/clone-job.yaml's one-time git-clone Job, when
// cloneRepo.enabled) to reach Completed before giving up and failing the
// whole Install/Upgrade call. Hooks are waited-for synchronously by Helm
// regardless of install.Wait/upgrade.Wait (that flag only covers the
// *main* release resources, not hooks) -- before this feature existed,
// Timeout: 0 was harmless since nothing blocking was ever in play; a
// stuck git clone (bad URL, hung auth prompt, unreachable host) now would
// hang this call, and the HTTP request behind it, forever without this.
const hookTimeout = 5 * time.Minute

// Installer installs/upgrades/uninstalls the agenthive-instance chart
// against arbitrary target namespaces.
type Installer struct {
	restConfig *rest.Config
	chartDir   string // real filesystem path the embedded chart was written out to; see materializeChart
}

// New extracts the embedded agenthive-instance chart to a temp directory
// once at startup and returns an Installer ready to use. Helm's chart
// loader (loader.LoadDir) wants a real directory on disk, not an fs.FS, so
// this trades a bit of startup-time disk I/O for keeping the chart baked
// into the single AgentHive binary (see charts/embed.go) rather than
// needing a second artifact (a ConfigMap, an extra COPY layer at a path the
// Deployment has to agree with) kept in sync with it.
func New(restConfig *rest.Config) (*Installer, error) {
	dir, err := materializeChart()
	if err != nil {
		return nil, fmt.Errorf("extracting embedded agenthive-instance chart: %w", err)
	}
	return &Installer{restConfig: restConfig, chartDir: dir}, nil
}

func materializeChart() (string, error) {
	dir, err := os.MkdirTemp("", "agenthive-instance-chart-")
	if err != nil {
		return "", err
	}
	err = os.CopyFS(dir, charts.AgentHiveInstanceFS)
	if err != nil {
		return "", err
	}
	// embed.FS roots everything under the directory named in the //go:embed
	// pattern (see charts/embed.go: "all:agenthive-instance"), so the chart's
	// actual Chart.yaml ends up at <dir>/agenthive-instance/Chart.yaml.
	return dir + "/agenthive-instance", nil
}

func (in *Installer) loadChart() (*chart.Chart, error) {
	return loader.LoadDir(in.chartDir)
}

func (in *Installer) newConfiguration(namespace string) (*action.Configuration, error) {
	cfg := new(action.Configuration)
	getter := &restClientGetter{cfg: in.restConfig, namespace: namespace}
	// helmDriver "" -> Secrets, same as the `helm` CLI's own default: each
	// release's rendered-manifest history lives in Secrets inside the
	// target namespace itself, so `kubectl delete namespace` during
	// instance deletion also cleans up Helm's own release record -- no
	// separate "helm uninstall" bookkeeping can be left dangling in a
	// namespace that otherwise got deleted out from under it.
	if err := cfg.Init(getter, namespace, "", debugLogf); err != nil {
		return nil, err
	}
	return cfg, nil
}

func debugLogf(format string, v ...interface{}) {
	log.Printf("[helm] "+format, v...)
}

// HasReleaseHistory reports whether Helm already has *any* release record
// for `name` in `namespace` -- including a failed one from a previous,
// incomplete Install. instances.Provisioner.Create checks this before ever
// attempting an install, specifically to catch the case a plain
// driver.ErrReleaseNotFound check inside InstallOrUpgrade can't: if a
// first Create's Install failed partway (e.g. a pre-install hook Job
// erroring out), Helm still leaves a "failed" revision behind. A second
// Create with the same name would otherwise sail right past
// InstallOrUpgrade's err == driver.ErrReleaseNotFound check (history
// found something, even though it's a failure) and fall through to its
// upgrade branch instead -- which, for a release whose pre-install hook
// never fires on upgrades, silently skips the hook rather than erroring.
// Confirmed the hard way against a real cluster: a failed clone-repo hook
// followed by a same-name retry produced a "Running" instance with a
// completely empty, never-cloned workspace -- no error anywhere to catch
// it.
func (in *Installer) HasReleaseHistory(ctx context.Context, namespace, name string) (bool, error) {
	cfg, err := in.newConfiguration(namespace)
	if err != nil {
		return false, fmt.Errorf("initializing helm: %w", err)
	}
	hist := action.NewHistory(cfg)
	hist.Max = 1
	_, err = hist.Run(name)
	if err == driver.ErrReleaseNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// InstallOrUpgrade installs the chart as release `name` into `namespace` if
// no such release exists yet, or upgrades it in place otherwise ("edit
// instance" in the UI maps to this same call with a changed values map).
// The namespace itself, and any Secrets the chart's values reference by
// name (sshSecretName, envSecretName), must already exist -- see
// instances.Provisioner, which creates those before calling this.
func (in *Installer) InstallOrUpgrade(ctx context.Context, namespace, name string, values map[string]interface{}) (*release.Release, error) {
	chrt, err := in.loadChart()
	if err != nil {
		return nil, fmt.Errorf("loading chart: %w", err)
	}

	cfg, err := in.newConfiguration(namespace)
	if err != nil {
		return nil, fmt.Errorf("initializing helm: %w", err)
	}

	hist := action.NewHistory(cfg)
	hist.Max = 1
	_, err = hist.Run(name)
	switch {
	case err == driver.ErrReleaseNotFound:
		install := action.NewInstall(cfg)
		install.Namespace = namespace
		install.ReleaseName = name
		// CreateNamespace is intentionally false: instances.Provisioner
		// creates the namespace itself first, with the labels/
		// ResourceQuota/NetworkPolicy AgentHive wants on every managed
		// namespace -- letting Helm create a bare one here would skip all
		// of that.
		install.CreateNamespace = false
		install.Wait = false
		install.Timeout = hookTimeout
		return install.RunWithContext(ctx, chrt, values)
	case err != nil:
		return nil, fmt.Errorf("checking existing release: %w", err)
	default:
		upgrade := action.NewUpgrade(cfg)
		upgrade.Namespace = namespace
		upgrade.Install = true
		upgrade.Wait = false
		upgrade.Timeout = hookTimeout
		return upgrade.RunWithContext(ctx, name, chrt, values)
	}
}

// Uninstall removes the Helm release. It does not touch the namespace or
// any Secrets AgentHive created outside the chart (sshSecretName/
// envSecretName) -- instances.Provisioner.Delete handles those, typically
// by deleting the whole namespace right after this returns, which takes
// everything in it with it.
func (in *Installer) Uninstall(ctx context.Context, namespace, name string) error {
	cfg, err := in.newConfiguration(namespace)
	if err != nil {
		return fmt.Errorf("initializing helm: %w", err)
	}
	uninstall := action.NewUninstall(cfg)
	uninstall.IgnoreNotFound = true
	_, err = uninstall.Run(name)
	return err
}

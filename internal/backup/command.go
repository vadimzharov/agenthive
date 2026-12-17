package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/version"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// RunCommand executes the offline backup command. It does not start the API
// server and never writes credential values to output or logs.
func RunCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "inspect" {
		return runInspect(args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet("agenthive backup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	passphraseFile := flags.String("passphrase-file", "", "file containing the backup passphrase")
	outputPath := flags.String("output", "-", "output file, or - for standard output")
	namespace := flags.String("namespace", defaultNamespace(), "AgentHive namespace")
	includeSecrets := flags.Bool("include-secret-values", false, "include encrypted Kubernetes Secret values")
	includeSaved := flags.Bool("include-saved-configs", false, "include saved configuration files")
	savedDir := flags.String("saved-configs-dir", os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), "saved configuration directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *passphraseFile == "" {
		return errors.New("--passphrase-file is required")
	}
	if *includeSaved && *savedDir == "" {
		return errors.New("--saved-configs-dir is required with --include-saved-configs")
	}
	if *namespace == "" {
		*namespace = "agenthive"
	}
	passphrase, err := readPassphrase(*passphraseFile)
	if err != nil {
		return err
	}
	defer clear(passphrase)
	config, err := clusterConfig()
	if err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Kubernetes client: %w", err)
	}
	dyn, err := dynamic.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create dynamic Kubernetes client: %w", err)
	}
	metadataClient, err := metadata.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Kubernetes metadata client: %w", err)
	}
	chartSecrets, err := ChartSecretNames(ctx, kube, *namespace, "agenthive")
	if err != nil {
		return err
	}
	authMode, err := ChartAuthMode(ctx, kube, *namespace, "agenthive")
	if err != nil {
		return err
	}
	localUsersSecret, err := ChartLocalUsersSecret(ctx, kube, *namespace, "agenthive")
	if err != nil {
		return err
	}
	collection, err := Collect(ctx, kube, dyn, KubernetesSecretMetadataLister{Client: metadataClient}, CollectOptions{Namespace: *namespace, IncludeSecretValues: *includeSecrets, ChartSecretNames: chartSecrets, LocalUsersSecret: localUsersSecret})
	if err != nil {
		return err
	}
	var output io.Writer = stdout
	var file *os.File
	if *outputPath != "-" {
		file, err = os.OpenFile(*outputPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return fmt.Errorf("open backup output: %w", err)
		}
		defer file.Close()
		if err := file.Chmod(0o600); err != nil {
			return fmt.Errorf("protect backup output: %w", err)
		}
		output = file
	}
	manifest := archive.Manifest{Kind: archive.KindControlPlane, AgentHiveVersion: version.Version, Namespace: *namespace, Service: "agenthive", AuthMode: authMode, LocalUsersSecret: localUsersSecret, Includes: &archive.Includes{SecretValues: *includeSecrets, SavedConfigs: *includeSaved}, Counts: collection.Counts, Warnings: collection.Warnings}
	writer, err := archive.NewWriter(output, string(passphrase), manifest)
	if err != nil {
		return err
	}
	for _, obj := range collection.Objects {
		kind := obj.GetKind()
		if err := writer.AddJSON("objects/"+kind+"/"+obj.GetName()+".json", obj.Object); err != nil {
			return err
		}
	}
	if *includeSaved {
		if err := AddSavedConfigs(writer, *savedDir); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if file != nil {
		if err := file.Close(); err != nil {
			return fmt.Errorf("close backup output: %w", err)
		}
	}
	return nil
}

func runInspect(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("agenthive backup inspect", flag.ContinueOnError)
	flags.SetOutput(stderr)
	passphraseFile := flags.String("passphrase-file", "", "file containing the backup passphrase")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *passphraseFile == "" || flags.NArg() != 1 {
		return errors.New("usage: agenthive backup inspect --passphrase-file FILE BACKUP")
	}
	passphrase, err := readPassphrase(*passphraseFile)
	if err != nil {
		return err
	}
	defer clear(passphrase)
	file, err := os.Open(flags.Arg(0))
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer file.Close()
	reader, err := archive.NewReader(file, string(passphrase))
	if err != nil {
		return err
	}
	return writeInspection(reader, stdout)
}

func writeInspection(reader *archive.Reader, stdout io.Writer) error {
	for {
		_, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return err
		}
	}
	manifest := reader.Manifest()
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(stdout, string(encoded)); err != nil {
		return err
	}
	return nil
}

func readPassphrase(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read passphrase file: %w", err)
	}
	data = []byte(strings.TrimRight(string(data), "\r\n"))
	if err := archive.CheckPassphrase(string(data)); err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

func clusterConfig() (*rest.Config, error) {
	if config, err := rest.InClusterConfig(); err == nil {
		return config, nil
	}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{}).ClientConfig()
}

func defaultNamespace() string {
	if namespace := os.Getenv("AGENTHIVE_NAMESPACE"); namespace != "" {
		return namespace
	}
	if data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
		if namespace := strings.TrimSpace(string(data)); namespace != "" {
			return namespace
		}
	}
	return "agenthive"
}

// AddSavedConfigs adds the saved-config store's files to a control-plane
// archive: <id>.tar.gz and <id>.json at the top of root. Anything else,
// such as restore uploads in .restores/ or a filesystem's lost+found, is
// AgentHive's own or the filesystem's and stays out.
func AddSavedConfigs(writer *archive.Writer, root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !SavedConfigName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		file, err := os.Open(filepath.Join(root, entry.Name()))
		if err != nil {
			return err
		}
		header := &tar.Header{Name: "files/saved-configs/" + entry.Name(), Size: info.Size(), Mode: int64(info.Mode().Perm()), Typeflag: tar.TypeReg, ModTime: info.ModTime()}
		addErr := writer.AddFile(header, file)
		closeErr := file.Close()
		if addErr != nil {
			return addErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// SavedConfigName reports whether name is a file the saved-config store
// writes (internal/instances/savedconfigs.go): <id>.tar.gz or <id>.json,
// or the legacy <name>.tar.gz and <name>.json, at the top of its directory.
func SavedConfigName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\") {
		return false
	}
	return strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".json")
}

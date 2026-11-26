package builtincharts

import (
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
)

//go:embed all:registry
var chartFS embed.FS

func ParseRef(ref string) (string, error) {
	parsed, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid chart reference %q: %w", ref, err)
	}
	if parsed.Scheme != "builtin" {
		return "", fmt.Errorf("chart reference scheme %q is unsupported: only builtin:// charts are supported until #192", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("invalid builtin chart reference %q: expected builtin://<name>", ref)
	}
	return parsed.Host, nil
}

func Load(name string) (*chart.Chart, error) {
	if name != "registry" {
		return nil, fmt.Errorf("unknown built-in chart %q", name)
	}
	var files []*loader.BufferedFile
	err := fs.WalkDir(chartFS, name, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		contents, err := chartFS.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, &loader.BufferedFile{Name: strings.TrimPrefix(path, name+"/"), Data: contents})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading built-in chart %q: %w", name, err)
	}
	loaded, err := loader.LoadFiles(files)
	if err != nil {
		return nil, fmt.Errorf("loading built-in chart %q: %w", name, err)
	}
	return loaded, nil
}

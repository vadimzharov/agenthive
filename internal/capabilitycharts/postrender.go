package capabilitycharts

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"

	"helm.sh/helm/v3/pkg/postrender"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

type PostRenderer struct {
	Namespace string
}

var _ postrender.PostRenderer = PostRenderer{}

func (p PostRenderer) Run(manifests []byte) ([]byte, error) {
	if err := ValidateManifests(p.Namespace, manifests, nil); err != nil {
		return nil, err
	}
	var rendered bytes.Buffer
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifests)))
	for {
		doc, err := reader.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("reading rendered chart: %w", err)
		}
		if len(bytes.TrimSpace(doc)) == 0 {
			continue
		}
		obj, err := parseDocument(doc)
		if err != nil {
			return nil, err
		}
		if obj == nil {
			continue
		}
		if obj.GetKind() == "PersistentVolumeClaim" {
			annotations := obj.GetAnnotations()
			if annotations == nil {
				annotations = make(map[string]string)
			}
			annotations["helm.sh/resource-policy"] = "keep"
			obj.SetAnnotations(annotations)
		}
		encoded, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("encoding rendered %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		rendered.WriteString("---\n")
		rendered.Write(bytes.TrimSpace(encoded))
		rendered.WriteString("\n")
	}
	return rendered.Bytes(), nil
}

func isPersistentVolumeClaim(obj *unstructured.Unstructured) bool {
	return obj.GetKind() == "PersistentVolumeClaim"
}

func normalizeManifestDocument(doc []byte) bool {
	return strings.TrimSpace(string(doc)) != ""
}

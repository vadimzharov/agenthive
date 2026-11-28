package capabilitycharts

import (
	"bufio"
	"bytes"
	"fmt"
	"io"

	"helm.sh/helm/v3/pkg/postrender"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const instanceIDLabel = "agenthive.io/instance-id"

type PostRenderer struct {
	Namespace  string
	InstanceID string
	Stopped    bool
}

var _ postrender.PostRenderer = PostRenderer{}

func (p PostRenderer) Run(manifests *bytes.Buffer) (*bytes.Buffer, error) {
	// Helm does not pass hooks through the post-renderer; the client-side dry run validates them separately.
	if err := ValidateManifests(p.Namespace, manifests.Bytes(), nil); err != nil {
		return nil, err
	}
	var rendered bytes.Buffer
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifests.Bytes())))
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
		if obj.GetKind() == "Deployment" || obj.GetKind() == "StatefulSet" {
			if p.InstanceID != "" {
				labels := obj.GetLabels()
				if labels == nil {
					labels = make(map[string]string)
				}
				if labels[instanceIDLabel] == "" {
					labels[instanceIDLabel] = p.InstanceID
					obj.SetLabels(labels)
				}
			}
			if p.Stopped {
				if err := setReplicasToZero(obj); err != nil {
					return nil, err
				}
			}
		}
		encoded, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("encoding rendered %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		rendered.WriteString("---\n")
		rendered.Write(bytes.TrimSpace(encoded))
		rendered.WriteString("\n")
	}
	return &rendered, nil
}

// setReplicasToZero forces spec.replicas to 0 on a Deployment or StatefulSet.
func setReplicasToZero(obj *unstructured.Unstructured) error {
	if _, ok, err := unstructured.NestedMap(obj.Object, "spec"); err != nil {
		return fmt.Errorf("cannot set replicas: %w", err)
	} else if !ok {
		return fmt.Errorf("cannot set replicas: missing spec")
	}
	if err := unstructured.SetNestedField(obj.Object, int64(0), "spec", "replicas"); err != nil {
		return fmt.Errorf("cannot set replicas: %w", err)
	}
	return nil
}

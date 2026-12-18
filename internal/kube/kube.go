// Package kube provides read-only typed views of rendered Kubernetes
// resources.
//
// The YAML node tree in internal/manifests stays canonical. Typed objects are
// decoded for semantic understanding and validation only, and must never be
// serialized back into the manifest stream: fields unknown to the compiled API
// version would be lost.
//
// Typed decoding is structural interpretation, not Kubernetes schema
// validation or API-server admission validation.
package kube

import (
	"fmt"

	yamlv3 "go.yaml.in/yaml/v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
)

// DecodeInto decodes a resource into a typed Kubernetes object through a
// YAML -> JSON -> typed path. Kubernetes API types only carry JSON tags, so
// decoding a yaml.Node into them directly would silently miss camelCase
// fields.
//
// The returned value is a detached read-only view. DecodeInto does not mutate
// r, and the result must not be marshaled back into the manifest stream.
func DecodeInto[T any](r *manifests.Resource) (T, error) {
	var obj T
	if r == nil || r.Node() == nil {
		return obj, fmt.Errorf("decode: nil resource")
	}
	if err := checkDuplicateKeys(r.Node()); err != nil {
		return obj, fmt.Errorf("%s: %w", r.ID(), err)
	}

	raw, err := yamlv3.Marshal(r.Node())
	if err != nil {
		return obj, fmt.Errorf("encode %s: %w", r.ID(), err)
	}
	if err := sigsyaml.Unmarshal(raw, &obj); err != nil {
		return obj, fmt.Errorf("decode %s: %w", r.ID(), err)
	}
	return obj, nil
}

// Deployment returns the typed view of an apps/v1 Deployment.
func Deployment(r *manifests.Resource) (*appsv1.Deployment, error) {
	if err := requireKind(r, "apps", "v1", "Deployment"); err != nil {
		return nil, err
	}
	dep, err := DecodeInto[appsv1.Deployment](r)
	if err != nil {
		return nil, err
	}
	return &dep, nil
}

// PodSpec returns the typed PodSpec of an apps/v1 Deployment.
func PodSpec(r *manifests.Resource) (*corev1.PodSpec, error) {
	dep, err := Deployment(r)
	if err != nil {
		return nil, err
	}
	return &dep.Spec.Template.Spec, nil
}

func requireKind(r *manifests.Resource, group, version, kind string) error {
	if r == nil {
		return fmt.Errorf("nil resource")
	}
	if r.Group() != group || r.Version() != version || r.Kind() != kind {
		return fmt.Errorf("%s is not a %s/%s %s", r.String(), group, version, kind)
	}
	return nil
}

// checkDuplicateKeys rejects ambiguous mappings before typed decoding. Two
// mappings with the same key can make the typed view disagree with the YAML
// node tree (which preserves both entries).
//
// Scope: scalar keys within one document tree. Alias nodes are not followed,
// and complex (non-scalar) mapping keys are not checked. This is a targeted
// guard, not comprehensive YAML duplicate-key detection.
func checkDuplicateKeys(n *yamlv3.Node) error {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yamlv3.DocumentNode, yamlv3.SequenceNode:
		for _, c := range n.Content {
			if err := checkDuplicateKeys(c); err != nil {
				return err
			}
		}
	case yamlv3.MappingNode:
		seen := make(map[string]bool, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yamlv3.ScalarNode {
				if seen[k.Value] {
					return fmt.Errorf("duplicate mapping key %q at line %d", k.Value, k.Line)
				}
				seen[k.Value] = true
			}
			if err := checkDuplicateKeys(n.Content[i+1]); err != nil {
				return err
			}
		}
	case yamlv3.AliasNode:
		// Alias targets are checked where they are defined; following them
		// here could revisit the same nodes and would not add coverage.
	}
	return nil
}

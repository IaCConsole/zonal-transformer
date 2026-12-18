package manifests

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Resource is a single Kubernetes object decoded from one YAML document.
// It keeps the original yaml.Node tree so unknown fields, comments, anchors
// and ordering survive a round-trip.
type Resource struct {
	doc *yaml.Node
}

func newResource(doc *yaml.Node) (*Resource, error) {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, fmt.Errorf("expected a single document node")
	}
	obj := doc.Content[0]
	if obj.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected a Kubernetes object (mapping), got %s", nodeKind(obj))
	}

	r := &Resource{doc: doc}
	if r.APIVersion() == "" {
		return nil, fmt.Errorf("missing apiVersion")
	}
	if r.Kind() == "" {
		return nil, fmt.Errorf("missing kind")
	}
	if strings.HasSuffix(r.Kind(), "List") {
		return nil, fmt.Errorf("kind %q is a list; render its items as separate documents", r.Kind())
	}
	if r.metadata() == nil {
		return nil, fmt.Errorf("%s is missing metadata", r.Kind())
	}
	if r.Name() == "" {
		if mappingValue(r.metadata(), "generateName") != nil {
			return nil, fmt.Errorf("%s uses generateName; a stable metadata.name is required", r.Kind())
		}
		return nil, fmt.Errorf("%s is missing metadata.name", r.Kind())
	}
	return r, nil
}

// Node returns the document node. Callers must not mutate it; use Clone.
func (r *Resource) Node() *yaml.Node { return r.doc }

// Object returns the top-level mapping node.
func (r *Resource) Object() *yaml.Node { return r.doc.Content[0] }

// APIVersion returns the apiVersion field, e.g. "apps/v1" or "v1".
func (r *Resource) APIVersion() string {
	return scalarString(mappingValue(r.Object(), "apiVersion"))
}

// Kind returns the kind field.
func (r *Resource) Kind() string {
	return scalarString(mappingValue(r.Object(), "kind"))
}

// Group returns the API group, or "" for the core group.
func (r *Resource) Group() string {
	api := r.APIVersion()
	if i := strings.Index(api, "/"); i >= 0 {
		return api[:i]
	}
	return ""
}

// Version returns the API version without the group.
func (r *Resource) Version() string {
	api := r.APIVersion()
	if i := strings.Index(api, "/"); i >= 0 {
		return api[i+1:]
	}
	return api
}

// Metadata returns the metadata mapping, or nil.
func (r *Resource) Metadata() *yaml.Node { return r.metadata() }

// Get returns the value at a mapping path, or nil if any segment is missing.
//
//	image := r.Get("spec", "template", "spec", "containers")
func (r *Resource) Get(path ...string) *yaml.Node {
	n := r.Object()
	for _, key := range path {
		n = mappingValue(n, key)
		if n == nil {
			return nil
		}
	}
	return n
}

// MappingValue returns the value node for key in a mapping, or nil.
func MappingValue(m *yaml.Node, key string) *yaml.Node { return mappingValue(m, key) }

// StringMap decodes a mapping of scalar values. It returns nil for nil or
// non-mapping input.
func StringMap(n *yaml.Node) map[string]string {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	out := make(map[string]string, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode && v.Kind == yaml.ScalarNode {
			out[k.Value] = v.Value
		}
	}
	return out
}

func (r *Resource) metadata() *yaml.Node {
	return mappingValue(r.Object(), "metadata")
}

// Name returns metadata.name.
func (r *Resource) Name() string {
	m := r.metadata()
	if m == nil {
		return ""
	}
	return scalarString(mappingValue(m, "name"))
}

// Namespace returns metadata.namespace, or "" when unset.
func (r *Resource) Namespace() string {
	m := r.metadata()
	if m == nil {
		return ""
	}
	return scalarString(mappingValue(m, "namespace"))
}

// GVK returns a human-readable group/version and kind, e.g. "apps/v1 Deployment".
func (r *Resource) GVK() string {
	return fmt.Sprintf("%s %s", r.APIVersion(), r.Kind())
}

// ID returns the canonical identity of the resource, including namespace when
// present, e.g. "apps/v1 Deployment payments/payments".
func (r *Resource) ID() string {
	if ns := r.Namespace(); ns != "" {
		return fmt.Sprintf("%s %s/%s", r.GVK(), ns, r.Name())
	}
	return fmt.Sprintf("%s %s", r.GVK(), r.Name())
}

// String returns a short display name, e.g. "Deployment/payments/payments".
func (r *Resource) String() string {
	if ns := r.Namespace(); ns != "" {
		return fmt.Sprintf("%s/%s/%s", r.Kind(), ns, r.Name())
	}
	return fmt.Sprintf("%s/%s", r.Kind(), r.Name())
}

// Clone returns a deep copy of the resource, preserving alias targets.
func (r *Resource) Clone() *Resource {
	return &Resource{doc: cloneNode(r.doc, map[*yaml.Node]*yaml.Node{})}
}

func cloneNode(n *yaml.Node, seen map[*yaml.Node]*yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	if c, ok := seen[n]; ok {
		return c
	}
	c := &yaml.Node{
		Kind:        n.Kind,
		Style:       n.Style,
		Tag:         n.Tag,
		Value:       n.Value,
		Anchor:      n.Anchor,
		HeadComment: n.HeadComment,
		LineComment: n.LineComment,
		FootComment: n.FootComment,
		Line:        n.Line,
		Column:      n.Column,
	}
	seen[n] = c
	if n.Alias != nil {
		c.Alias = cloneNode(n.Alias, seen)
	}
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = cloneNode(child, seen)
	}
	return c
}

// mappingValue returns the value node for key in a mapping, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func scalarString(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

func nodeKind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.DocumentNode:
		return "document"
	case yaml.SequenceNode:
		return "sequence"
	case yaml.MappingNode:
		return "mapping"
	case yaml.ScalarNode:
		return "scalar"
	case yaml.AliasNode:
		return "alias"
	default:
		return "unknown"
	}
}

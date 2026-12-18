package transform

import (
	"fmt"
	"sort"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

func stringNode(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func intNode(i int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(i)}
}

func intOrStringNode(v policy.IntOrString) *yaml.Node {
	if v.IsPercent {
		return stringNode(v.String())
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(v.Value)}
}

// ensureMapping returns parent[key], creating an empty mapping when absent or
// null. It fails when the existing value is not a mapping.
func ensureMapping(parent *yaml.Node, key string) (*yaml.Node, error) {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("cannot set %q: parent is not a mapping", key)
	}
	if v := manifests.MappingValue(parent, key); v != nil {
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			v.Kind = yaml.MappingNode
			v.Tag = "!!map"
			v.Value = ""
			return v, nil
		}
		if v.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%q must be a mapping", key)
		}
		return v, nil
	}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setMapping(parent, key, v)
	return v, nil
}

// ensureSequence returns parent[key] as a sequence, creating one when absent
// or null.
func ensureSequence(parent *yaml.Node, key string) (*yaml.Node, error) {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("cannot set %q: parent is not a mapping", key)
	}
	if v := manifests.MappingValue(parent, key); v != nil {
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			v.Kind = yaml.SequenceNode
			v.Tag = "!!seq"
			v.Value = ""
			return v, nil
		}
		if v.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%q must be a sequence", key)
		}
		return v, nil
	}
	v := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	setMapping(parent, key, v)
	return v, nil
}

// setMapping sets parent[key] = value, replacing an existing entry in place.
func setMapping(parent *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			parent.Content[i+1] = value
			return
		}
	}
	parent.Content = append(parent.Content, stringNode(key), value)
}

// removeMapping deletes parent[key] and reports whether it existed.
func removeMapping(parent *yaml.Node, key string) bool {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
			return true
		}
	}
	return false
}

// mappingFromMap builds a mapping with keys in sorted order so output is
// deterministic.
func mappingFromMap(m map[string]string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		n.Content = append(n.Content, stringNode(k), stringNode(m[k]))
	}
	return n
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func intValue(n *yaml.Node) *int {
	if n == nil || n.Kind != yaml.ScalarNode {
		return nil
	}
	i, err := strconv.Atoi(n.Value)
	if err != nil {
		return nil
	}
	return &i
}

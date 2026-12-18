package validate

import (
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// labelSelector mirrors metav1.LabelSelector.
type labelSelector struct {
	MatchLabels      map[string]string `yaml:"matchLabels"`
	MatchExpressions []requirement     `yaml:"matchExpressions"`
}

type requirement struct {
	Key      string   `yaml:"key"`
	Operator string   `yaml:"operator"`
	Values   []string `yaml:"values"`
}

// matches implements Kubernetes label selector semantics.
func (s *labelSelector) matches(labels map[string]string) bool {
	if s == nil {
		return false
	}
	for k, v := range s.MatchLabels {
		if labels[k] != v {
			return false
		}
	}
	for _, e := range s.MatchExpressions {
		if !requirementMatches(e, labels) {
			return false
		}
	}
	return true
}

func requirementMatches(e requirement, labels map[string]string) bool {
	v, exists := labels[e.Key]
	switch e.Operator {
	case "In":
		return exists && contains(e.Values, v)
	case "NotIn":
		return !exists || !contains(e.Values, v)
	case "Exists":
		return exists
	case "DoesNotExist":
		return !exists
	default:
		return false
	}
}

// canonical returns a stable representation of the selector.
func (s labelSelector) canonical() string {
	var parts []string
	for _, k := range sortedKeys(s.MatchLabels) {
		parts = append(parts, k+"="+s.MatchLabels[k])
	}
	exprs := make([]string, 0, len(s.MatchExpressions))
	for _, e := range s.MatchExpressions {
		vals := append([]string(nil), e.Values...)
		sort.Strings(vals)
		exprs = append(exprs, e.Key+e.Operator+strings.Join(vals, ","))
	}
	sort.Strings(exprs)
	parts = append(parts, exprs...)
	return strings.Join(parts, ";")
}

// isEmpty reports whether the selector matches everything (or nothing is set).
func (s *labelSelector) isEmpty() bool {
	return s == nil || (len(s.MatchLabels) == 0 && len(s.MatchExpressions) == 0)
}

// subset reports whether every entry in want is present in have.
func subset(want, have map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mappingKeys(n *yaml.Node) []string {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	keys := make([]string, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		keys = append(keys, n.Content[i].Value)
	}
	sort.Strings(keys)
	return keys
}

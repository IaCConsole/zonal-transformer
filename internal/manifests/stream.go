// Package manifests reads and writes Kubernetes multi-document YAML streams.
package manifests

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// DecodeStream parses a multi-document YAML stream into Kubernetes resources.
// Empty documents are dropped. It fails on non-object documents or objects
// without apiVersion, kind or metadata.name.
func DecodeStream(in []byte) ([]*Resource, error) {
	dec := yaml.NewDecoder(bytes.NewReader(in))

	var resources []*Resource
	for i := 1; ; i++ {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode YAML document %d: %w", i, err)
		}
		if isEmptyDocument(&doc) {
			continue
		}
		r, err := newResource(&doc)
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
		resources = append(resources, r)
	}
	return resources, nil
}

// EncodeStream serializes resources as a multi-document YAML stream with a
// stable two-space indentation. The order of resources is preserved.
func EncodeStream(resources []*Resource) ([]byte, error) {
	if len(resources) == 0 {
		return nil, nil
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	for i, r := range resources {
		if r == nil || r.doc == nil {
			return nil, fmt.Errorf("resource %d is nil", i+1)
		}
		if err := enc.Encode(r.doc); err != nil {
			return nil, fmt.Errorf("encode resource %d (%s): %w", i+1, r.String(), err)
		}
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close YAML encoder: %w", err)
	}
	return out.Bytes(), nil
}

// NormalizeStream decodes and re-encodes a manifest stream.
func NormalizeStream(in []byte) ([]byte, error) {
	resources, err := DecodeStream(in)
	if err != nil {
		return nil, err
	}
	return EncodeStream(resources)
}

// IDs returns the canonical identity of each resource, in input order.
func IDs(resources []*Resource) []string {
	ids := make([]string, len(resources))
	for i, r := range resources {
		ids[i] = r.ID()
	}
	return ids
}

func isEmptyDocument(doc *yaml.Node) bool {
	if doc.Kind == 0 {
		return true
	}
	if doc.Kind != yaml.DocumentNode {
		return false
	}
	if len(doc.Content) == 0 {
		return true
	}
	if len(doc.Content) != 1 {
		return false
	}
	// An empty document ("---" with no content) decodes as a document node
	// wrapping a single null scalar; "{}" decodes as an empty mapping.
	c := doc.Content[0]
	return (c.Kind == yaml.ScalarNode && c.Tag == "!!null") ||
		(c.Kind == yaml.MappingNode && len(c.Content) == 0)
}

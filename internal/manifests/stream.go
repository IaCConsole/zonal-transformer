// Package manifests reads and writes Kubernetes multi-document YAML streams.
package manifests

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// NormalizeStream parses a multi-document YAML stream and re-encodes it with a
// stable two-space indentation. Empty documents are dropped and comments,
// anchors and unknown fields are preserved. It returns an error if any
// document is not valid YAML.
func NormalizeStream(in []byte) ([]byte, error) {
	dec := yaml.NewDecoder(bytes.NewReader(in))

	var docs []*yaml.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode YAML document %d: %w", len(docs)+1, err)
		}
		if isEmptyDocument(&doc) {
			continue
		}
		docs = append(docs, &doc)
	}

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			return nil, fmt.Errorf("encode YAML document: %w", err)
		}
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close YAML encoder: %w", err)
	}

	return out.Bytes(), nil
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
	// An empty document ("---" with no content) decodes as a document node
	// wrapping a single null scalar.
	return len(doc.Content) == 1 &&
		doc.Content[0].Kind == yaml.ScalarNode &&
		doc.Content[0].Tag == "!!null"
}

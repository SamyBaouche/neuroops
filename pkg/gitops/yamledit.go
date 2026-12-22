// Package gitops turns a remediation plan into a pull request on the
// repository that holds the workload's manifests.
package gitops

import (
	"bytes"
	"fmt"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// SetValue sets a dotted key (e.g. resources.limits.memory) in a YAML document
// and returns the new document and the previous value ("" if the key was
// missing).
//
// When the key exists, only that value is rewritten in place, so comments,
// quoting and indentation of the rest of the file are untouched and the pull
// request diff is one line. When it is missing, the missing mappings are
// added and the document is re-encoded.
func SetValue(src []byte, dottedKey, value string) ([]byte, string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, "", fmt.Errorf("parse yaml: %w", err)
	}
	if len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	keys := strings.Split(dottedKey, ".")

	if node := lookup(doc.Content[0], keys); node != nil {
		if node.Kind != yaml.ScalarNode {
			return nil, "", fmt.Errorf("%s is not a scalar value", dottedKey)
		}
		out, err := replaceInPlace(src, node, value)
		return out, node.Value, err
	}

	set(doc.Content[0], keys, value)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, "", fmt.Errorf("encode yaml: %w", err)
	}
	return buf.Bytes(), "", nil
}

func lookup(n *yaml.Node, keys []string) *yaml.Node {
	for _, k := range keys {
		if n.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == k {
				next = n.Content[i+1]
				break
			}
		}
		if next == nil {
			return nil
		}
		n = next
	}
	return n
}

func set(n *yaml.Node, keys []string, value string) {
	for i, k := range keys {
		var next *yaml.Node
		for j := 0; j+1 < len(n.Content); j += 2 {
			if n.Content[j].Value == k {
				next = n.Content[j+1]
				break
			}
		}
		if next == nil {
			next = &yaml.Node{Kind: yaml.MappingNode}
			if i == len(keys)-1 {
				next = &yaml.Node{Kind: yaml.ScalarNode, Value: value}
			}
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, next)
		}
		if i == len(keys)-1 {
			next.Kind, next.Value, next.Tag, next.Style = yaml.ScalarNode, value, "", 0
		}
		n = next
	}
}

// replaceInPlace rewrites the scalar on its own line, keeping any trailing
// comment.
func replaceInPlace(src []byte, node *yaml.Node, value string) ([]byte, error) {
	lines := strings.Split(string(src), "\n")
	li := node.Line - 1
	if li < 0 || li >= len(lines) || node.Column < 1 || node.Column > len(lines[li])+1 {
		return nil, fmt.Errorf("value position %d:%d is outside the file", node.Line, node.Column)
	}
	line := lines[li]
	prefix, rest := line[:node.Column-1], line[node.Column-1:]
	comment := ""
	if i := strings.Index(rest, " #"); i >= 0 {
		comment = rest[i:]
		rest = rest[:i]
	}
	if strings.TrimSpace(rest) == "" || strings.Contains(rest, "\n") {
		return nil, fmt.Errorf("value at line %d is not a single-line scalar", node.Line)
	}
	quoted := value
	switch node.Style {
	case yaml.DoubleQuotedStyle:
		quoted = `"` + value + `"`
	case yaml.SingleQuotedStyle:
		quoted = "'" + value + "'"
	}
	lines[li] = prefix + quoted + comment
	return []byte(strings.Join(lines, "\n")), nil
}

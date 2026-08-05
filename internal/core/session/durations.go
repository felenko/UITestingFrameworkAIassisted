package session

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// SaveDurations records how long a completed run took, so the next run can
// show an ETA (docs/03): it rewrites session.estimatedDuration and each
// matching testCase's lastDuration in the YAML file at path, in place. It
// uses the yaml.v3 node API (not a full struct re-marshal) so comments,
// key order, and formatting elsewhere in the file are preserved — the same
// approach the GUI uses for step edits.
//
// Callers must only invoke this after a run that covered every test case in
// the session and was not cancelled or stopped early; a partial run must
// never overwrite these fields, or it would corrupt the estimate used by
// future runs.
func SaveDurations(path string, total time.Duration, caseDurations map[string]time.Duration) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return fmt.Errorf("empty YAML document")
	}
	root := doc.Content[0]

	sessionNode := ymGetNode(root, "session")
	if sessionNode == nil {
		return fmt.Errorf("session key not found in %s", path)
	}
	ymSetNode(sessionNode, "estimatedDuration", durationScalar(total))

	if len(caseDurations) > 0 {
		if casesNode := ymGetNode(root, "testCases"); casesNode != nil && casesNode.Kind == yaml.SequenceNode {
			for _, c := range casesNode.Content {
				if c.Kind != yaml.MappingNode {
					continue
				}
				id := ymGetStrNode(c, "id")
				if d, ok := caseDurations[id]; ok {
					ymSetNode(c, "lastDuration", durationScalar(d))
				}
			}
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func durationScalar(d time.Duration) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: d.Round(time.Millisecond).String()}
}

// ymGetNode looks up a mapping key. Returns nil if node isn't a mapping or
// the key is absent.
func ymGetNode(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func ymGetStrNode(node *yaml.Node, key string) string {
	n := ymGetNode(node, key)
	if n == nil {
		return ""
	}
	return n.Value
}

// ymSetNode sets node[key] = value, replacing the existing value node if the
// key is already present, otherwise appending the pair at the end of the
// mapping.
func ymSetNode(node *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content[i+1] = value
			return
		}
	}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, value)
}

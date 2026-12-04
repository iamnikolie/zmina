package crew

import (
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"
)

// SetPlaces writes where a role runs as zmina seat place add and rm leave it: place: <node> for one node, place: [a, b] for
// more. The comment on the old value stays. It is no seat key: Set and Add refuse place.
func (e *Edit) SetPlaces(role string, places []string) error {
	body, err := e.roleBody(role)
	if err != nil {
		return err
	}

	if len(places) == 0 {
		return fmt.Errorf("role %s: a role runs on one node at least", role)
	}

	return setPlain(body, "place", placesNode(places))
}

// Merge folds the role pair into the role into, as zmina seat merge does: into's place becomes places (when the crew is spread; nil
// leaves it alone), pair and its own old names join into's was:, and pair's entry goes. The keys of pair's entry other than place and
// was are returned: they go with it.
func (e *Edit) Merge(pair, into string, places []string) (dropped []string, err error) {
	from, err := e.roleBody(pair)
	if err != nil {
		return nil, err
	}

	body, err := e.roleBody(into)
	if err != nil {
		return nil, err
	}

	was := listOf(lookup(body, "was"))
	for _, old := range append([]string{pair}, listOf(lookup(from, "was"))...) {
		if !slices.Contains(was, old) {
			was = append(was, old)
		}
	}

	if places != nil {
		if err := setPlain(body, "place", placesNode(places)); err != nil {
			return nil, err
		}
	}

	if err := setPlain(body, "was", flowList(was)); err != nil {
		return nil, err
	}

	for _, k := range mapKeys(from) {
		if k != "place" && k != "was" {
			dropped = append(dropped, k)
		}
	}

	return dropped, e.Remove(pair)
}

// roleBody is the role's mapping in the file, made one when the role has nothing under it.
func (e *Edit) roleBody(role string) (*yaml.Node, error) {
	body := lookup(e.roles(false), role)
	if body == nil {
		return nil, fmt.Errorf("no role %q in %s", role, e.path)
	}

	if body.Kind != yaml.MappingNode {
		// "dev:" with nothing under it.
		*body = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}

	return body, nil
}

func placesNode(places []string) *yaml.Node {
	if len(places) == 1 {
		return scalar(places[0])
	}

	return flowList(places)
}

func flowList(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, it := range items {
		n.Content = append(n.Content, scalar(it))
	}

	return n
}

// listOf is a scalar or a list of scalars as names: none for no node.
func listOf(n *yaml.Node) []string {
	switch {
	case n == nil:
		return nil
	case n.Kind == yaml.ScalarNode && n.Value != "" && n.Tag != "!!null":
		return []string{n.Value}
	case n.Kind != yaml.SequenceNode:
		return nil
	}

	out := make([]string, 0, len(n.Content))
	for _, it := range n.Content {
		out = append(out, it.Value)
	}

	return out
}

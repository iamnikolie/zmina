package crew

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileDiff is how two crew files differ in what they run: the roles only one of them has, the roles both have with the keys
// that differ, and the other top-level keys that differ. Comments, order and spacing are no difference.
type FileDiff struct {
	OnlyA, OnlyB []string
	// Roles is each role both files have that differs, with the keys of it that do.
	Roles map[string][]string
	// Keys are the top-level keys other than roles: that differ.
	Keys []string
}

// Same reports two files that run the same.
func (d FileDiff) Same() bool {
	return len(d.OnlyA) == 0 && len(d.OnlyB) == 0 && len(d.Roles) == 0 && len(d.Keys) == 0
}

// Lines says the difference in a few lines, with a and b naming the two files.
func (d FileDiff) Lines(a, b string) []string {
	var out []string

	if len(d.OnlyA) > 0 {
		out = append(out, fmt.Sprintf("roles only on %s: %s", a, strings.Join(d.OnlyA, ", ")))
	}

	if len(d.OnlyB) > 0 {
		out = append(out, fmt.Sprintf("roles only on %s: %s", b, strings.Join(d.OnlyB, ", ")))
	}

	names := make([]string, 0, len(d.Roles))
	for n := range d.Roles {
		names = append(names, n)
	}

	sort.Strings(names)

	for _, n := range names {
		out = append(out, fmt.Sprintf("role %s differs in %s", n, strings.Join(d.Roles[n], ", ")))
	}

	if len(d.Keys) > 0 {
		out = append(out, "keys that differ: "+strings.Join(d.Keys, ", "))
	}

	return out
}

// DiffFiles compares two crew files by what they say, role by role; an error when one does not read as YAML.
func DiffFiles(a, b []byte) (FileDiff, error) {
	var left, right map[string]any

	if err := yaml.Unmarshal(a, &left); err != nil {
		return FileDiff{}, fmt.Errorf("the first file: %w", err)
	}

	if err := yaml.Unmarshal(b, &right); err != nil {
		return FileDiff{}, fmt.Errorf("the second file: %w", err)
	}

	d := FileDiff{Roles: map[string][]string{}}

	ra, _ := left["roles"].(map[string]any)
	rb, _ := right["roles"].(map[string]any)

	for n, va := range ra {
		vb, ok := rb[n]
		if !ok {
			d.OnlyA = append(d.OnlyA, n)

			continue
		}

		if keys := differingKeys(asMap(va), asMap(vb)); len(keys) > 0 {
			d.Roles[n] = keys
		}
	}

	for n := range rb {
		if _, ok := ra[n]; !ok {
			d.OnlyB = append(d.OnlyB, n)
		}
	}

	delete(left, "roles")
	delete(right, "roles")

	d.Keys = differingKeys(left, right)

	sort.Strings(d.OnlyA)
	sort.Strings(d.OnlyB)

	return d, nil
}

// asMap is a role's mapping; a role written as {} or as nothing is an empty one.
func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}

	return map[string]any{}
}

// differingKeys are the keys of a and b, sorted, whose values are not the same (a key one of them lacks among them).
func differingKeys(a, b map[string]any) []string {
	var out []string

	for k, va := range a {
		if vb, ok := b[k]; !ok || !reflect.DeepEqual(va, vb) {
			out = append(out, k)
		}
	}

	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}

	sort.Strings(out)

	return out
}

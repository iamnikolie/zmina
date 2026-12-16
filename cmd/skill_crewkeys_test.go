package cmd

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/reference"
)

// TestSkillNamesEveryCrewKey: the crew file is written by hand from internal/reference/skill/skill_*.md, so every key zmina reads from it is
// named there, as `key:` in an example or as `key` in backticks where a block's keys are listed — a key the reference
// does not name is one no owner can find.
func TestSkillNamesEveryCrewKey(t *testing.T) {
	keys := map[string][]string{}
	seen := map[reflect.Type]bool{}

	var walk func(typ reflect.Type)
	walk = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}

		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}

		seen[typ] = true

		for f := range typ.Fields() {
			if !f.IsExported() {
				continue
			}

			tag := f.Tag.Get("yaml")
			name, opts, _ := strings.Cut(tag, ",")

			if strings.Contains(opts, "inline") {
				walk(f.Type)

				continue
			}

			if name == "-" || name == "" {
				continue
			}

			keys[name] = append(keys[name], typ.Name()+"."+f.Name)
			walk(f.Type)
		}
	}

	walk(reflect.TypeFor[crew.Crew]())

	var missing []string

	for key, where := range keys {
		if !regexp.MustCompile("(^|[^a-z_])" + regexp.QuoteMeta(key) + ":|`" + regexp.QuoteMeta(key) + "[` ]").MatchString(reference.Skill) {
			missing = append(missing, key+" ("+strings.Join(where, ", ")+")")
		}
	}

	sort.Strings(missing)
	assert.Empty(t, missing, "internal/reference/skill/skill_*.md does not name these crew-file keys")
}

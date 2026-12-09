package azure

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Azure tag limits.
const (
	maxTags        = 50
	maxTagName     = 512
	maxTagValue    = 256
	forbiddenChars = `<>%&\?/`
)

// validateTags rejects names and values the Tags API would refuse, so the
// error names the tag instead of a failed call.
func validateTags(tags map[string]string) error {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		switch {
		case name == "":
			problems = append(problems, "a tag name cannot be empty")
		case utf8.RuneCountInString(name) > maxTagName:
			problems = append(problems, fmt.Sprintf("tag name %q is longer than %d characters", name, maxTagName))
		case strings.ContainsAny(name, forbiddenChars):
			problems = append(problems, fmt.Sprintf("tag name %q holds one of %s, which Azure refuses", name, forbiddenChars))
		}
		if utf8.RuneCountInString(tags[name]) > maxTagValue {
			problems = append(problems, fmt.Sprintf("value of tag %q is longer than %d characters", name, maxTagValue))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// findName returns the name an existing tag is stored under when it matches
// name ignoring case, as Azure compares tag names.
func findName(current map[string]string, name string) (string, bool) {
	if _, ok := current[name]; ok {
		return name, true
	}
	for existing := range current {
		if strings.EqualFold(existing, name) {
			return existing, true
		}
	}
	return "", false
}

// tagChange is what one write sends.
type tagChange struct {
	// merge holds the tags to add or update, without touching the others.
	merge map[string]string
	// replace, when set, is the whole new tag set: a name changes case, which
	// a merge cannot do since Azure matches names ignoring case.
	replace map[string]string
}

// planSet works out how to set tags on a resource whose tags are current. It
// returns nil when nothing changes.
func planSet(current, set map[string]string) (*tagChange, error) {
	merged := maps.Clone(current)
	if merged == nil {
		merged = map[string]string{}
	}
	changed, recase := false, false
	for name, value := range set {
		existing, found := findName(merged, name)
		switch {
		case !found:
			merged[name] = value
			changed = true
		case existing != name:
			delete(merged, existing)
			merged[name] = value
			changed, recase = true, true
		case merged[name] != value:
			merged[name] = value
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	if len(merged) > maxTags {
		return nil, fmt.Errorf("the resource would carry %d tags, more than the %d Azure allows", len(merged), maxTags)
	}
	if recase {
		return &tagChange{replace: merged}, nil
	}
	diff := map[string]string{}
	for name, value := range set {
		if old, ok := current[name]; !ok || old != value {
			diff[name] = value
		}
	}
	return &tagChange{merge: diff}, nil
}

// planRemove returns the name/value pairs to delete: only names that match
// exactly. A name that differs in case was most likely just set under its new
// spelling by the same plan, and Azure would delete that one.
func planRemove(current map[string]string, names []string) map[string]string {
	gone := map[string]string{}
	for _, name := range names {
		if value, ok := current[name]; ok {
			gone[name] = value
		}
	}
	return gone
}

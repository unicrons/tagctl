package gcp

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// GCP label limits: at most 64 labels; keys of 1 to 63 characters starting
// with a lowercase letter; keys and values made of lowercase letters, digits,
// underscores and dashes, international characters included.
const maxLabels = 64

var (
	labelKeyPattern   = regexp.MustCompile(`^[\p{Ll}\p{Lo}][\p{Ll}\p{Lo}\p{N}_-]{0,62}$`)
	labelValuePattern = regexp.MustCompile(`^[\p{Ll}\p{Lo}\p{N}_-]{0,63}$`)
)

// validateLabels rejects the labels GCP would refuse, so the error names the
// offending label instead of a failed request.
func validateLabels(labels map[string]string) error {
	var problems []string
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if !labelKeyPattern.MatchString(key) {
			problems = append(problems, fmt.Sprintf("label key %q is not valid: GCP keys are 1-63 lowercase letters, digits, '_' or '-', starting with a letter", key))
		}
		if !labelValuePattern.MatchString(labels[key]) {
			problems = append(problems, fmt.Sprintf("value %q of label %q is not a valid GCP label value: at most 63 lowercase letters, digits, '_' or '-'", labels[key], key))
		}
	}
	if len(labels) > maxLabels {
		problems = append(problems, fmt.Sprintf("%d labels, GCP allows at most %d per resource", len(labels), maxLabels))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// mergeLabels returns current with set applied and remove deleted.
func mergeLabels(current, set map[string]string, remove []string) map[string]string {
	merged := make(map[string]string, len(current)+len(set))
	maps.Copy(merged, current)
	maps.Copy(merged, set)
	for _, key := range remove {
		delete(merged, key)
	}
	return merged
}

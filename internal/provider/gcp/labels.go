package gcp

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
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

// ValidLabelKey reports whether GCP accepts a label key.
func ValidLabelKey(key string) bool {
	return labelKeyPattern.MatchString(key)
}

// ValidLabelValue reports whether GCP accepts a label value.
func ValidLabelValue(value string) bool {
	return labelValuePattern.MatchString(value)
}

// labelRune reports whether a character may appear in a GCP label value.
func labelRune(r rune) bool {
	return unicode.IsLower(r) || unicode.Is(unicode.Lo, r) || unicode.IsNumber(r) || r == '_' || r == '-'
}

// UnlabelablePattern names what every value matching a regex must hold and a
// GCP label value cannot: the '@' of ^.+@.+$, or the [A-Z] class of
// ^[A-Z]{2,4}-\d+$. It returns "" when it finds nothing, or when the pattern
// does not compile. The check is conservative: it only follows what the
// regex requires (concatenations, groups, repeats of at least one, and
// alternatives that all require something invalid), so a pattern it passes
// may still match no label.
func UnlabelablePattern(pattern string) string {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return ""
	}
	return requiredUnlabelable(re.Simplify())
}

func requiredUnlabelable(re *syntax.Regexp) string {
	switch re.Op {
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if re.Flags&syntax.FoldCase != 0 && unicode.IsLetter(r) {
				continue // (?i) also matches the lowercase letter
			}
			if !labelRune(r) {
				return strconv.QuoteRune(r)
			}
		}
	case syntax.OpCharClass:
		if !classHasLabelRune(re.Rune) {
			return re.String()
		}
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if s := requiredUnlabelable(sub); s != "" {
				return s
			}
		}
	case syntax.OpCapture, syntax.OpPlus:
		return requiredUnlabelable(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return requiredUnlabelable(re.Sub[0])
		}
	case syntax.OpAlternate:
		first := requiredUnlabelable(re.Sub[0])
		for _, sub := range re.Sub[1:] {
			if requiredUnlabelable(sub) == "" {
				return ""
			}
		}
		return first
	}
	return ""
}

// classHasLabelRune reports whether a character class, given as rune pairs,
// holds a character a label value may contain. A range reaching past ASCII
// is assumed to, rather than walked.
func classHasLabelRune(ranges []rune) bool {
	for i := 0; i+1 < len(ranges); i += 2 {
		lo, hi := ranges[i], ranges[i+1]
		if hi > unicode.MaxASCII {
			return true
		}
		for r := lo; r <= hi; r++ {
			if labelRune(r) {
				return true
			}
		}
	}
	return false
}

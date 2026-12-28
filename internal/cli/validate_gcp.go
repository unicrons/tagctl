package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/equivalence"
	"github.com/unicrons/tagctl/internal/provider/gcp"
)

// gcpLabelWarnings lists the policy tags and rule values GCP labels cannot
// hold, for a config that scans GCP. A policy tag or rule limited to
// resources none of which is a GCP type is skipped. A required tag GCP cannot
// carry fails on every GCP resource; a rule value it cannot hold makes apply
// refuse the change there.
func gcpLabelWarnings(cfg *config.Config) []string {
	if len(cfg.Clouds.GCP) == 0 && cfg.Clouds.GCPOrganization == nil {
		return nil
	}

	var warnings []string
	warn := func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}
	gcpPolicyWarnings(cfg.Policy, warn)
	gcpRuleWarnings(cfg.Rules, warn)
	return warnings
}

// gcpPolicyWarnings checks the required and optional tags that reach GCP.
func gcpPolicyWarnings(policy config.PolicyConfig, warn func(string, ...any)) {
	for _, section := range []struct {
		field string
		reqs  []config.TagRequirement
	}{{"policy.required", policy.Required}, {"policy.optional", policy.Optional}} {
		for i, req := range section.reqs {
			if !reachesGCP(req.Resources...) {
				continue
			}
			at := fmt.Sprintf("%s[%d] (%s)", section.field, i, printable(req.Name))
			if !gcp.ValidLabelKey(req.Name) {
				warn("%s: GCP label keys take lowercase letters, digits, '_' and '-', starting with a letter: no GCP resource can carry this tag; rename it, or limit it with resources to the other clouds", at)
				continue
			}
			if bad := invalidLabelValues(req.Values); len(bad) > 0 {
				warn("%s: values %s cannot be GCP labels (lowercase letters, digits, '_' and '-', up to 63): no GCP resource can hold them", at, quoteList(bad))
			}
			if needs := gcp.UnlabelablePattern(req.Pattern); req.Pattern != "" && needs != "" {
				warn("%s: pattern \"%s\" requires %s, which GCP labels cannot hold: every GCP resource fails it; limit the tag with resources to the other clouds", at, printable(req.Pattern), needs)
			}
		}
	}
}

// gcpRuleWarnings checks the keys and values the rules that reach GCP write.
func gcpRuleWarnings(rules config.RulesConfig, warn func(string, ...any)) {
	for i, rule := range rules.Defaults {
		if reachesGCP(rule.Resource) {
			at := fmt.Sprintf("rules.defaults[%d]", i)
			for _, key := range slices.Sorted(maps.Keys(rule.Set)) {
				warnLabel(warn, at, key, rule.Set[key])
			}
		}
	}
	for i, rule := range rules.Infer {
		at := fmt.Sprintf("rules.infer[%d]", i)
		warnLabel(warn, at, rule.Tag, "")
		for j, p := range rule.FromName {
			warnLabel(warn, fmt.Sprintf("%s.from_name[%d]", at, j), "", p.Value)
		}
		for j, src := range rule.FromTag {
			for _, from := range slices.Sorted(maps.Keys(src.Values)) {
				warnLabel(warn, fmt.Sprintf("%s.from_tag[%d]", at, j), "", src.Values[from])
			}
		}
	}
	for i, rule := range rules.Inherit {
		if reachesGCP(rule.Resource) {
			for _, key := range rule.Tags {
				warnLabel(warn, fmt.Sprintf("rules.inherit[%d]", i), key, "")
			}
		}
	}
	for i, rule := range rules.Rename {
		if reachesGCP(rule.Resource) {
			warnLabel(warn, fmt.Sprintf("rules.rename[%d]", i), rule.To, "")
		}
	}
}

// warnLabel warns about a key or a value a rule would write that GCP rejects;
// an empty key or value is not checked.
func warnLabel(warn func(string, ...any), at, key, value string) {
	if key != "" && !gcp.ValidLabelKey(key) {
		warn("%s: writes the tag %q, which GCP rejects as a label key: apply refuses it on GCP resources", at, printable(key))
	}
	if value != "" && !gcp.ValidLabelValue(value) {
		label := "the value"
		if key != "" {
			label = "the value of " + printable(key)
		}
		warn("%s: %s, %q, is not a valid GCP label value: apply refuses it on GCP resources", at, label, printable(value))
	}
}

// reachesGCP reports whether resource patterns match a GCP type tagctl scans.
// No pattern, or an empty one, means every type.
func reachesGCP(patterns ...string) bool {
	if len(patterns) == 0 || slices.Contains(patterns, "") {
		return true
	}
	return slices.ContainsFunc(gcp.ResourceTypes(), func(resourceType string) bool {
		return slices.ContainsFunc(patterns, func(pattern string) bool {
			return equivalence.MatchPattern(pattern, resourceType)
		})
	})
}

func invalidLabelValues(values []string) []string {
	var bad []string
	for _, v := range values {
		if !gcp.ValidLabelValue(v) {
			bad = append(bad, v)
		}
	}
	return bad
}

func quoteList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = fmt.Sprintf("%q", printable(v))
	}
	return strings.Join(quoted, ", ")
}

package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
)

func gcpConfig(policy config.PolicyConfig, rules config.RulesConfig) *config.Config {
	return &config.Config{
		Clouds: config.CloudsConfig{GCP: []config.GCPAccount{{Project: "p"}}},
		Policy: policy,
		Rules:  rules,
	}
}

// assertWarnings checks that each want is part of exactly one warning and
// that there are no others.
func assertWarnings(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("warnings =\n%s\nwant %d", strings.Join(got, "\n"), len(want))
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g string) bool { return strings.Contains(g, w) }) {
			t.Errorf("no warning contains %q in:\n%s", w, strings.Join(got, "\n"))
		}
	}
}

func TestGCPLabelWarnings_Policy(t *testing.T) {
	cfg := gcpConfig(config.PolicyConfig{
		Required: []config.TagRequirement{
			{Name: "environment", Values: []string{"dev", "Prod", "QA"}},
			{Name: "owner", Pattern: `^.+@.+$`},
			{Name: "cost-center", Pattern: `^[A-Z]{2,4}-\d{3,6}$`},
			{Name: "CostCenter"},
			{Name: "team", Pattern: `^[a-z-]+$`, Values: []string{"web", "data"}},
		},
		Optional: []config.TagRequirement{{Name: "Project"}},
	}, config.RulesConfig{})

	assertWarnings(t, gcpLabelWarnings(cfg),
		`policy.required[0] (environment): values "Prod", "QA" cannot be GCP labels`,
		`policy.required[1] (owner): pattern "^.+@.+$" requires '@'`,
		`policy.required[2] (cost-center): pattern "^[A-Z]{2,4}-\d{3,6}$" requires [A-Z]`,
		`policy.required[3] (CostCenter): GCP label keys take`,
		`policy.optional[0] (Project): GCP label keys take`,
	)
}

func TestGCPLabelWarnings_ScopeOutsideGCPIsSkipped(t *testing.T) {
	cfg := gcpConfig(config.PolicyConfig{Required: []config.TagRequirement{
		{Name: "owner", Pattern: `^.+@.+$`, Resources: []string{"aws_*", "azurerm_*"}},
		{Name: "Owner", Resources: []string{"class:object_storage"}},
	}}, config.RulesConfig{Defaults: []config.DefaultRule{
		{Resource: "aws_s3_bucket", Set: map[string]string{"Owner": "Platform Team"}},
	}})

	assertWarnings(t, gcpLabelWarnings(cfg), `policy.required[1] (Owner): GCP label keys take`)
}

func TestGCPLabelWarnings_Rules(t *testing.T) {
	cfg := gcpConfig(config.PolicyConfig{}, config.RulesConfig{
		Defaults: []config.DefaultRule{
			{Resource: "google_*", Set: map[string]string{"owner": "Platform Team", "Team": "web"}},
			{Resource: "class:object_storage", Set: map[string]string{"data": "internal"}},
		},
		Infer: []config.InferRule{{
			Tag:      "environment",
			FromName: []config.NamePattern{{Pattern: "^prod-", Value: "Production"}},
			FromTag:  []config.TagSource{{Tag: "Env", Values: map[string]string{"p": "prod", "s": "Staging"}}},
		}},
		Inherit: []config.InheritRule{{Resource: "google_compute_disk", Tags: []string{"owner", "CostCenter"}}},
		Rename:  []config.RenameRule{{Resource: "*", From: "env", To: "Environment"}},
	})

	assertWarnings(t, gcpLabelWarnings(cfg),
		`rules.defaults[0]: writes the tag "Team"`,
		`rules.defaults[0]: the value of owner, "Platform Team", is not a valid GCP label value`,
		`rules.infer[0].from_name[0]: the value, "Production", is not a valid GCP label value`,
		`rules.infer[0].from_tag[0]: the value, "Staging", is not a valid GCP label value`,
		`rules.inherit[0]: writes the tag "CostCenter"`,
		`rules.rename[0]: writes the tag "Environment"`,
	)
}

func TestGCPLabelWarnings_OnlyWhenGCPIsScanned(t *testing.T) {
	cfg := gcpConfig(config.PolicyConfig{Required: []config.TagRequirement{{Name: "Owner"}}}, config.RulesConfig{})
	cfg.Clouds.GCP = nil
	if got := gcpLabelWarnings(cfg); len(got) != 0 {
		t.Errorf("warnings without GCP = %v, want none", got)
	}

	cfg.Clouds.GCPOrganization = &config.GCPOrganization{OrganizationID: "1"}
	if got := gcpLabelWarnings(cfg); len(got) != 1 {
		t.Errorf("warnings with a GCP organization = %v, want one", got)
	}
}

func TestRunValidate_WarnsAboutGCPLabels(t *testing.T) {
	body := `clouds:
  gcp:
    - project: my-project
policy:
  required:
    - name: owner
      pattern: "^.+@.+$"
    - name: environment
      values: [dev, prod]
`
	out, err := validateConfig(t, body)
	if err != nil {
		t.Fatalf("runValidate() = %v, want nil: GCP label problems are warnings\n%s", err, out)
	}
	for _, want := range []string{
		"Warnings:\n",
		`⚠ policy.required[0] (owner): pattern "^.+@.+$" requires '@'`,
		"Configuration is valid!\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output misses %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "environment") {
		t.Errorf("a valid tag is warned about:\n%s", out)
	}
}

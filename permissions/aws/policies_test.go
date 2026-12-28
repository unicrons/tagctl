package aws

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestGrants_EveryFile(t *testing.T) {
	for _, name := range []string{ScanPolicyFile, ApplyPolicyFile, UntagPolicyFile, CodeBuildPolicyFile} {
		grants, err := Grants(name)
		if err != nil {
			t.Fatalf("Grants(%s) = %v", name, err)
		}
		if len(grants) == 0 {
			t.Errorf("Grants(%s) is empty", name)
		}
		for _, g := range grants {
			if len(g.Resources) == 0 || !strings.Contains(g.Action, ":") {
				t.Errorf("%s: malformed grant %+v", name, g)
			}
			for _, r := range g.Resources {
				if r != "*" && arnService(r) != g.Service() {
					t.Errorf("%s: %s carries %s, another service's resource", name, g.Action, r)
				}
			}
		}
	}
}

func TestGrants_ScanIsUnscopedAndApplyIsScoped(t *testing.T) {
	scan, err := Grants(ScanPolicyFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range scan {
		// apigateway:GET on "*" would also read API key values
		// (GET /apikeys?includeValues=true): only the API listings are granted.
		if g.Action == "apigateway:GET" {
			if !slices.Equal(g.Resources, []string{"arn:aws:apigateway:*::/restapis", "arn:aws:apigateway:*::/apis"}) {
				t.Errorf("apigateway:GET grant = %+v, want the API listings only", g)
			}
			continue
		}
		if !slices.Equal(g.Resources, []string{"*"}) {
			t.Errorf("scan grant %+v is scoped", g)
		}
	}

	apply, err := Grants(ApplyPolicyFile)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(apply, func(g Grant) bool { return g.Action == "ec2:CreateTags" })
	if i < 0 || !slices.Contains(apply[i].Resources, "arn:aws:ec2:*:*:instance/*") || slices.Contains(apply[i].Resources, "*") {
		t.Errorf("ec2:CreateTags grant = %+v, want the EC2 ARNs only", apply)
	}
}

// The embedded files are the files of this directory, which the templates and
// docs are checked against; this keeps the embed list complete.
func TestGrants_EmbedsEveryPolicyFile(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-policy.json") {
			if _, err := files.ReadFile(e.Name()); err != nil {
				t.Errorf("%s is not embedded: %v", e.Name(), err)
			}
		}
	}
	if _, err := Grants("missing.json"); err == nil {
		t.Error("Grants(missing.json) = nil error")
	}
}

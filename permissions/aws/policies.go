// Package aws embeds the IAM policies tagctl ships for AWS, so the code that
// checks permissions reads the same actions the roles grant.
package aws

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Policy file names, as they sit in this directory.
const (
	ScanPolicyFile      = "tagctl-scan-policy.json"
	ApplyPolicyFile     = "tagctl-apply-policy.json"
	UntagPolicyFile     = "tagctl-apply-untag-policy.json"
	CodeBuildPolicyFile = "tagctl-apply-codebuild-policy.json"
)

//go:embed tagctl-scan-policy.json tagctl-apply-policy.json tagctl-apply-untag-policy.json tagctl-apply-codebuild-policy.json
var files embed.FS

// Grant is one action and the resource ARN patterns a policy allows it on;
// "*" when it is not scoped.
type Grant struct {
	Action    string
	Resources []string
}

// Service is the IAM namespace of the action, such as "ec2".
func (g Grant) Service() string {
	service, _, _ := strings.Cut(g.Action, ":")
	return service
}

// Grants returns every action of an embedded policy file with the resources
// it is allowed on, in file order. Resources of another service namespace in
// the same statement are left out.
func Grants(name string) ([]Grant, error) {
	data, err := files.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("policy %s: %w", name, err)
	}
	var doc struct {
		Statement []struct {
			Action   []string        `json:"Action"`
			Resource json.RawMessage `json:"Resource"`
		} `json:"Statement"`
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("policy %s: %w", name, err)
	}

	var grants []Grant
	for _, st := range doc.Statement {
		resources, err := resourceList(st.Resource)
		if err != nil {
			return nil, fmt.Errorf("policy %s: %w", name, err)
		}
		for _, action := range st.Action {
			grant := Grant{Action: action}
			for _, r := range resources {
				if r == "*" || arnService(r) == grant.Service() {
					grant.Resources = append(grant.Resources, r)
				}
			}
			if len(grant.Resources) == 0 {
				grant.Resources = []string{"*"}
			}
			grants = append(grants, grant)
		}
	}
	return grants, nil
}

// resourceList reads a Resource element, a string or a list of strings.
func resourceList(raw json.RawMessage) ([]string, error) {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, fmt.Errorf("resource %s: %w", raw, err)
	}
	return many, nil
}

// arnService returns the service segment of an ARN pattern.
func arnService(arn string) string {
	parts := strings.SplitN(arn, ":", 4)
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
}

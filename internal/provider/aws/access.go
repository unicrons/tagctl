package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/smithy-go"

	"github.com/unicrons/tagctl/internal/provider"
	policies "github.com/unicrons/tagctl/permissions/aws"
)

// maxSimulatedActions bounds the actions of one SimulatePrincipalPolicy call.
const maxSimulatedActions = 50

// policySimulator is the IAM API CheckAccess uses.
type policySimulator interface {
	iam.SimulatePrincipalPolicyAPIClient
	GetRole(ctx context.Context, params *iam.GetRoleInput, optFns ...func(*iam.Options)) (*iam.GetRoleOutput, error)
}

// CheckAccess evaluates the actions of the shipped scan policy, plus the apply
// policy when write is set, against the caller with iam:SimulatePrincipalPolicy.
// Resource-based policies, conditions and SCPs the simulation cannot see may
// still deny a call.
func (p *Provider) CheckAccess(ctx context.Context, write bool) (provider.AccessReport, error) {
	return p.checkAccessWith(ctx, regionalClient(p, p.globalRegion(), iam.NewFromConfig), write)
}

func (p *Provider) checkAccessWith(ctx context.Context, client policySimulator, write bool) (provider.AccessReport, error) {
	principal, unchecked := p.simulatedPrincipal(ctx, client)
	if unchecked != "" {
		return provider.AccessReport{Unchecked: unchecked}, nil
	}

	grants, err := requiredGrants(write)
	if err != nil {
		return provider.AccessReport{}, err
	}
	partition := p.partitionID()

	allowed := map[string]bool{}
	for _, group := range groupByResources(grants) {
		for chunk := range slices.Chunk(group.actions, maxSimulatedActions) {
			input := &iam.SimulatePrincipalPolicyInput{PolicySourceArn: aws.String(principal), ActionNames: chunk}
			if !slices.Equal(group.resources, []string{"*"}) {
				input.ResourceArns = inPartition(group.resources, partition)
			}
			if err = simulate(ctx, client, input, allowed); err != nil {
				if isAccessDenied(err) {
					return provider.AccessReport{Unchecked: fmt.Sprintf(
						"iam:SimulatePrincipalPolicy is denied to %s; allow it on itself to check permissions", principal)}, nil
				}
				return provider.AccessReport{}, provider.NewProviderError(providerName, "simulate_principal_policy", principal, err)
			}
		}
	}

	report := provider.AccessReport{}
	seen := map[string]bool{}
	for _, g := range grants {
		if seen[g.Action] {
			continue
		}
		seen[g.Action] = true
		report.Checked++
		if !allowed[g.Action] {
			report.Denied = append(report.Denied, g.Action)
		}
	}
	slices.Sort(report.Denied)
	report.Impact = accessImpact(report.Denied, write)
	return report, nil
}

// simulatedPrincipal is the IAM ARN whose policies are simulated: the role
// tagctl assumed, the role behind an assumed-role session (its path read with
// iam:GetRole), or the IAM user. The root user and federated sessions are not
// simulated; the reason is returned instead.
func (p *Provider) simulatedPrincipal(ctx context.Context, client policySimulator) (principal, unchecked string) {
	if p.account.RoleARN != "" {
		return p.account.RoleARN, ""
	}
	parsed, err := arn.Parse(p.callerARN)
	if err != nil {
		return "", fmt.Sprintf("the caller %q is not an ARN", p.callerARN)
	}
	kind, rest, _ := strings.Cut(parsed.Resource, "/")
	switch kind {
	case "user":
		return p.callerARN, ""
	case "assumed-role":
		roleName, _, _ := strings.Cut(rest, "/")
		out, getErr := client.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleName)})
		if getErr == nil && out.Role != nil {
			return aws.ToString(out.Role.Arn), ""
		}
		// Without iam:GetRole the path is unknown; a role under a path then
		// fails the simulation with NoSuchEntity, reported as an error.
		return arn.ARN{Partition: parsed.Partition, Service: "iam", AccountID: parsed.AccountID, Resource: "role/" + roleName}.String(), ""
	case "root":
		return "", "the root user is allowed every action; use a role or an IAM user instead"
	default:
		return "", fmt.Sprintf("%s identities cannot be simulated", kind)
	}
}

// requiredGrants are the actions of the scan policy, plus the apply policy
// when write is set.
func requiredGrants(write bool) ([]policies.Grant, error) {
	grants, err := policies.Grants(policies.ScanPolicyFile)
	if err != nil {
		return nil, err
	}
	if write {
		applyGrants, err := policies.Grants(policies.ApplyPolicyFile)
		if err != nil {
			return nil, err
		}
		grants = append(grants, applyGrants...)
	}
	return grants, nil
}

type actionGroup struct {
	resources []string
	actions   []string
}

// groupByResources batches the actions that share a resource list, in order.
func groupByResources(grants []policies.Grant) []actionGroup {
	var groups []actionGroup
	index := map[string]int{}
	for _, g := range grants {
		key := strings.Join(g.Resources, "\n")
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, actionGroup{resources: g.Resources})
		}
		if !slices.Contains(groups[i].actions, g.Action) {
			groups[i].actions = append(groups[i].actions, g.Action)
		}
	}
	return groups
}

// inPartition rewrites the commercial-partition ARNs of the shipped policies
// for the partition of the caller.
func inPartition(resources []string, partition string) []string {
	out := make([]string, len(resources))
	for i, r := range resources {
		out[i] = strings.Replace(r, "arn:aws:", "arn:"+partition+":", 1)
	}
	return out
}

// simulate runs one simulation and marks every action allowed on at least one
// of the resources.
func simulate(ctx context.Context, client policySimulator, input *iam.SimulatePrincipalPolicyInput, allowed map[string]bool) error {
	paginator := iam.NewSimulatePrincipalPolicyPaginator(client, input)
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, result := range page.EvaluationResults {
			action := aws.ToString(result.EvalActionName)
			if result.EvalDecision == "allowed" {
				allowed[action] = true
			}
			for _, specific := range result.ResourceSpecificResults {
				if specific.EvalResourceDecision == "allowed" {
					allowed[action] = true
				}
			}
		}
	}
	return nil
}

// isAccessDenied reports an IAM authorization failure.
func isAccessDenied(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && (apiErr.ErrorCode() == "AccessDenied" || apiErr.ErrorCode() == "AccessDeniedException")
}

// Actions whose denial costs more than the service they belong to.
var actionImpact = map[string]string{
	"sts:GetCallerIdentity": "tagctl cannot identify the account",
	"ec2:DescribeRegions":   "region discovery fails: list the regions in the config or with --region",
	"tag:GetResources":      "the bulk tag sweep fails: services without their own tag API are skipped",
	"ce:GetCostAndUsage":    "'tagctl cost' fails",
	"tag:TagResources":      "apply fails for every type tagged through the Tagging API",
}

// accessImpact turns denied actions into what a scan or apply loses: the
// actions with a wider cost, then the services whose resources are skipped
// (read actions) or cannot be tagged (write actions).
func accessImpact(denied []string, write bool) []string {
	var impact []string
	var skipped, untaggable []string
	for _, action := range denied {
		if text, ok := actionImpact[action]; ok {
			impact = append(impact, text)
			continue
		}
		service, _, _ := strings.Cut(action, ":")
		target := &skipped
		if write && writeActionName(action) {
			target = &untaggable
		}
		if !slices.Contains(*target, service) {
			*target = append(*target, service)
		}
	}
	if len(skipped) > 0 {
		impact = append(impact, "scan skips the resources of: "+strings.Join(skipped, ", "))
	}
	if len(untaggable) > 0 {
		impact = append(impact, "apply fails for the resources of: "+strings.Join(untaggable, ", "))
	}
	return impact
}

// writeActionName reports a tag write action of the apply policy.
func writeActionName(action string) bool {
	_, name, _ := strings.Cut(action, ":")
	for _, prefix := range []string{"Tag", "Untag", "Add", "Create", "Put", "Change", "Update", "Delete", "PUT", "POST", "PATCH", "DELETE"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

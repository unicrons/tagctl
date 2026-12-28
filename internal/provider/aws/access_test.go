package aws

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
	policies "github.com/unicrons/tagctl/permissions/aws"
)

// fakeSimulator allows every action except the denied ones and records the calls.
type fakeSimulator struct {
	denied   map[string]bool
	err      error
	roleARN  string
	roleErr  error
	inputs   []*iam.SimulatePrincipalPolicyInput
	roleName string
}

func (f *fakeSimulator) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
	f.inputs = append(f.inputs, in)
	if f.err != nil {
		return nil, f.err
	}
	out := &iam.SimulatePrincipalPolicyOutput{}
	for _, action := range in.ActionNames {
		decision := iamtypes.PolicyEvaluationDecisionTypeAllowed
		if f.denied[action] {
			decision = iamtypes.PolicyEvaluationDecisionTypeImplicitDeny
		}
		out.EvaluationResults = append(out.EvaluationResults, iamtypes.EvaluationResult{EvalActionName: aws.String(action), EvalDecision: decision})
	}
	return out, nil
}

func (f *fakeSimulator) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	f.roleName = aws.ToString(in.RoleName)
	if f.roleErr != nil {
		return nil, f.roleErr
	}
	return &iam.GetRoleOutput{Role: &iamtypes.Role{Arn: aws.String(f.roleARN)}}, nil
}

func scanActionCount(t *testing.T, write bool) int {
	t.Helper()
	grants, err := requiredGrants(write)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, g := range grants {
		seen[g.Action] = true
	}
	return len(seen)
}

func TestCheckAccess_AllAllowed(t *testing.T) {
	p := &Provider{account: cfgpkg.AWSAccount{RoleARN: "arn:aws:iam::123456789012:role/TagctlScan"}}
	sim := &fakeSimulator{}

	report, err := p.checkAccessWith(context.Background(), sim, false)

	if err != nil || report.Unchecked != "" || len(report.Denied) != 0 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	if want := scanActionCount(t, false); report.Checked != want {
		t.Errorf("Checked = %d, want every scan action (%d)", report.Checked, want)
	}
	for _, in := range sim.inputs {
		if aws.ToString(in.PolicySourceArn) != "arn:aws:iam::123456789012:role/TagctlScan" {
			t.Errorf("simulated %s, want the configured role", aws.ToString(in.PolicySourceArn))
		}
		if len(in.ActionNames) > maxSimulatedActions {
			t.Errorf("one call simulates %d actions", len(in.ActionNames))
		}
		// apigateway:GET is the one scan action scoped, to the API listings:
		// on "*" it would also read API key values.
		scoped := slices.Equal(in.ActionNames, []string{"apigateway:GET"})
		if len(in.ResourceArns) != 0 && !scoped {
			t.Errorf("scan actions %v are unscoped, got resources %v", in.ActionNames, in.ResourceArns)
		}
		if scoped && !slices.Equal(in.ResourceArns, []string{"arn:aws:apigateway:*::/restapis", "arn:aws:apigateway:*::/apis"}) {
			t.Errorf("apigateway:GET simulated on %v, want the API listings", in.ResourceArns)
		}
	}
}

func TestCheckAccess_DeniedActionsAndImpact(t *testing.T) {
	p := &Provider{callerARN: "arn:aws:iam::123456789012:user/ci-runner"}
	sim := &fakeSimulator{denied: map[string]bool{
		"bedrock:ListGuardrails": true, "ce:GetCostAndUsage": true, "tag:GetResources": true,
	}}

	report, err := p.checkAccessWith(context.Background(), sim, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"bedrock:ListGuardrails", "ce:GetCostAndUsage", "tag:GetResources"}; !slices.Equal(report.Denied, want) {
		t.Errorf("Denied = %v, want %v", report.Denied, want)
	}
	impact := strings.Join(report.Impact, "\n")
	for _, want := range []string{"'tagctl cost' fails", "bulk tag sweep fails", "scan skips the resources of: bedrock"} {
		if !strings.Contains(impact, want) {
			t.Errorf("impact lacks %q:\n%s", want, impact)
		}
	}
}

func TestCheckAccess_WriteAddsScopedApplyActions(t *testing.T) {
	p := &Provider{account: cfgpkg.AWSAccount{RoleARN: "arn:aws-us-gov:iam::123456789012:role/TagctlApply"}, partition: "aws-us-gov"}
	sim := &fakeSimulator{denied: map[string]bool{"s3:PutBucketTagging": true}}

	report, err := p.checkAccessWith(context.Background(), sim, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := scanActionCount(t, true); report.Checked != want {
		t.Errorf("Checked = %d, want scan and apply actions (%d)", report.Checked, want)
	}
	if !strings.Contains(strings.Join(report.Impact, "\n"), "apply fails for the resources of: s3") {
		t.Errorf("impact = %v, want the S3 write failure", report.Impact)
	}
	var scoped bool
	for _, in := range sim.inputs {
		if slices.Contains(in.ActionNames, "ec2:CreateTags") {
			scoped = true
			for _, r := range in.ResourceArns {
				if !strings.HasPrefix(r, "arn:aws-us-gov:ec2:") {
					t.Errorf("ec2:CreateTags simulated on %s, want the EC2 ARNs of the caller's partition", r)
				}
			}
		}
	}
	if !scoped {
		t.Error("ec2:CreateTags was not simulated")
	}
}

func TestCheckAccess_SimulationDenied(t *testing.T) {
	p := &Provider{callerARN: "arn:aws:iam::123456789012:user/ci"}
	sim := &fakeSimulator{err: &smithy.GenericAPIError{Code: "AccessDenied", Message: "no"}}

	report, err := p.checkAccessWith(context.Background(), sim, false)

	if err != nil || !strings.Contains(report.Unchecked, "iam:SimulatePrincipalPolicy is denied") {
		t.Errorf("report = %+v, err = %v, want the check reported as not run", report, err)
	}

	sim.err = errors.New("boom")
	if _, err = p.checkAccessWith(context.Background(), sim, false); err == nil {
		t.Error("another simulation error must be returned")
	}
}

func TestSimulatedPrincipal(t *testing.T) {
	tests := []struct {
		name          string
		provider      *Provider
		sim           fakeSimulator
		want          string
		wantUnchecked string
	}{
		{name: "configured role", provider: &Provider{account: cfgpkg.AWSAccount{RoleARN: "arn:aws:iam::1:role/path/R"}}, want: "arn:aws:iam::1:role/path/R"},
		{name: "IAM user", provider: &Provider{callerARN: "arn:aws:iam::1:user/team/me"}, want: "arn:aws:iam::1:user/team/me"},
		{
			name:     "assumed role resolved with GetRole",
			provider: &Provider{callerARN: "arn:aws:sts::1:assumed-role/AWSReservedSSO_Admin_x/me"},
			sim:      fakeSimulator{roleARN: "arn:aws:iam::1:role/aws-reserved/sso.amazonaws.com/AWSReservedSSO_Admin_x"},
			want:     "arn:aws:iam::1:role/aws-reserved/sso.amazonaws.com/AWSReservedSSO_Admin_x",
		},
		{
			name:     "assumed role without GetRole",
			provider: &Provider{callerARN: "arn:aws:sts::1:assumed-role/Ops/me"},
			sim:      fakeSimulator{roleErr: errors.New("denied")},
			want:     "arn:aws:iam::1:role/Ops",
		},
		{name: "root", provider: &Provider{callerARN: "arn:aws:iam::1:root"}, wantUnchecked: "root user"},
		{name: "federated user", provider: &Provider{callerARN: "arn:aws:sts::1:federated-user/bob"}, wantUnchecked: "federated-user identities"},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			got, unchecked := tt.provider.simulatedPrincipal(context.Background(), &tt.sim)
			if got != tt.want || !strings.Contains(unchecked, tt.wantUnchecked) || (tt.wantUnchecked == "") != (unchecked == "") {
				t.Errorf("simulatedPrincipal() = %q, %q", got, unchecked)
			}
		})
	}
}

func TestGroupByResources(t *testing.T) {
	groups := groupByResources([]policies.Grant{
		{Action: "a:One", Resources: []string{"*"}},
		{Action: "b:Two", Resources: []string{"arn:aws:b:::x/*"}},
		{Action: "a:Three", Resources: []string{"*"}},
		{Action: "a:One", Resources: []string{"*"}},
	})
	if len(groups) != 2 || !slices.Equal(groups[0].actions, []string{"a:One", "a:Three"}) || !slices.Equal(groups[1].actions, []string{"b:Two"}) {
		t.Errorf("groups = %+v", groups)
	}
}

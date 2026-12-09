package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/provider/aws"
	"github.com/unicrons/tagctl/internal/types"
)

// useOrganization serves the given member accounts and records the accounts
// tagctl connects to; accounts in broken fail to connect.
func useOrganization(t *testing.T, ids []string, broken map[string]bool) (*config.AWSOrganization, *[]config.AWSAccount) {
	t.Helper()
	listed := &config.AWSOrganization{}
	var connected []config.AWSAccount
	var mu sync.Mutex
	originalList, originalAWS := organizationAccounts, newAWSProvider
	organizationAccounts = func(_ context.Context, org config.AWSOrganization) ([]aws.OrganizationAccount, error) {
		*listed = org
		var out []aws.OrganizationAccount
		for _, id := range ids {
			if (len(org.Accounts) == 0 || slices.Contains(org.Accounts, id)) && !slices.Contains(org.ExcludeAccounts, id) {
				out = append(out, aws.OrganizationAccount{ID: id, Name: "acc-" + id, Partition: "aws"})
			}
		}
		return out, nil
	}
	newAWSProvider = func(_ context.Context, account config.AWSAccount) (provider.Provider, error) {
		mu.Lock()
		connected = append(connected, account)
		mu.Unlock()
		id := strings.Split(account.RoleARN, ":")[4]
		if broken[id] {
			return nil, errors.New("AccessDenied: not authorized to perform sts:AssumeRole")
		}
		target := provider.Target{Provider: providerAWS, Account: id, Identity: "assumed-role/TagctlScan", Via: "profile management"}
		return checkedProvider{describedProvider: describedProvider{target: target}, report: provider.AccessReport{Checked: 1}}, nil
	}
	t.Cleanup(func() { organizationAccounts, newAWSProvider = originalList, originalAWS })
	return listed, &connected
}

func TestApplyOrganizationFlags(t *testing.T) {
	t.Run("flags create the organization", func(t *testing.T) {
		cfg := &config.Config{}
		taken, err := applyOrganizationFlags(cfg,
			organizationFlags{roleName: "TagctlScan", excludeAccounts: []string{"111111111111"}, excludeOU: []string{"ou-ab12-34cd56ef"}},
			config.AWSAccount{Profile: "management", ExternalID: "x", RetriesMaxAttempts: 9})
		if err != nil || !taken {
			t.Fatalf("applyOrganizationFlags() = %v, %v", taken, err)
		}
		org := cfg.Clouds.AWSOrganization
		if org.RoleName != "TagctlScan" || org.Profile != "management" || org.ExternalID != "x" || org.RetriesMaxAttempts != 9 ||
			!slices.Equal(org.ExcludeAccounts, []string{"111111111111"}) || !slices.Equal(org.ExcludeOUs, []string{"ou-ab12-34cd56ef"}) {
			t.Errorf("organization = %+v", org)
		}
		if len(cfg.Clouds.AWS) != 0 {
			t.Errorf("--profile created an account: %+v", cfg.Clouds.AWS)
		}
	})

	t.Run("flags refine the configured organization", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{AWSOrganization: &config.AWSOrganization{RoleName: "R", ExcludeAccounts: []string{"111111111111"}}}}
		if _, err := applyOrganizationFlags(cfg, organizationFlags{excludeAccounts: []string{"222222222222", "111111111111"}}, config.AWSAccount{}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.Clouds.AWSOrganization.ExcludeAccounts; !slices.Equal(got, []string{"111111111111", "222222222222"}) {
			t.Errorf("exclude_accounts = %v", got)
		}
	})

	t.Run("no organization", func(t *testing.T) {
		taken, err := applyOrganizationFlags(&config.Config{}, organizationFlags{}, config.AWSAccount{Profile: "p"})
		if err != nil || taken {
			t.Errorf("applyOrganizationFlags() = %v, %v, want the flags left to the single account", taken, err)
		}
	})

	errorCases := []struct {
		name     string
		flags    organizationFlags
		identity config.AWSAccount
		wantErr  string
	}{
		{"filters without an organization", organizationFlags{accounts: []string{"111111111111"}}, config.AWSAccount{}, "need an organization"},
		{"--role with --org-role", organizationFlags{roleName: "R"}, config.AWSAccount{RoleARN: "arn:aws:iam::1:role/X"}, "--role names one account"},
		{"--mfa with --org-role", organizationFlags{roleName: "R"}, config.AWSAccount{MFA: true}, "--mfa cannot find a device"},
		{"bad account id", organizationFlags{roleName: "R", accounts: []string{"12"}}, config.AWSAccount{}, "invalid accounts entry"},
	}
	for _, tt := range errorCases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := applyOrganizationFlags(&config.Config{}, tt.flags, tt.identity)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("applyOrganizationFlags() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestLimitOrganizationToPlan(t *testing.T) {
	change := func(providerName, account string) types.TagChange {
		return types.TagChange{Resource: types.Resource{Provider: providerName, Account: account}}
	}
	plan := &types.Plan{Changes: []types.TagChange{
		change(providerAWS, "111111111111"), change(providerAWS, "111111111111"),
		change(providerAWS, "222222222222"), change(providerKubernetes, "333333333333"),
	}}

	cfg := &config.Config{Clouds: config.CloudsConfig{AWSOrganization: &config.AWSOrganization{RoleName: "R"}}}
	limitOrganizationToPlan(cfg, plan)
	if got := cfg.Clouds.AWSOrganization.Accounts; !slices.Equal(got, []string{"111111111111", "222222222222"}) {
		t.Errorf("accounts = %v, want the plan's AWS accounts", got)
	}

	cfg = &config.Config{Clouds: config.CloudsConfig{AWSOrganization: &config.AWSOrganization{RoleName: "R", Accounts: []string{"222222222222"}}}}
	limitOrganizationToPlan(cfg, plan)
	if got := cfg.Clouds.AWSOrganization.Accounts; !slices.Equal(got, []string{"222222222222"}) {
		t.Errorf("accounts = %v, want the allow list kept", got)
	}

	cfg = &config.Config{Clouds: config.CloudsConfig{AWSOrganization: &config.AWSOrganization{RoleName: "R"}}}
	limitOrganizationToPlan(cfg, &types.Plan{Changes: []types.TagChange{change(providerKubernetes, "x")}})
	if cfg.Clouds.AWSOrganization != nil {
		t.Error("a plan without AWS changes must not connect to the organization")
	}
}

func TestScanAWS_Organization(t *testing.T) {
	listed, connected := useOrganization(t, []string{"111111111111", "222222222222", "333333333333", "444444444444"}, map[string]bool{"333333333333": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml",
		"clouds:\n  aws:\n    - profile: base\n      role_arn: arn:aws:iam::444444444444:role/Custom\n"+demoPolicy)

	run := execute(t, "scan", "aws", "--config", cfg, "--no-files", "--org-role", "TagctlScan", "-p", "management",
		"--exclude-account", "222222222222", "--region", "eu-west-1", "--allow-partial")

	if run.err != nil {
		t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
	}
	if listed.Profile != "management" || listed.RoleName != "TagctlScan" || !slices.Equal(listed.Regions, []string{"eu-west-1"}) {
		t.Errorf("organization listed with %+v", listed)
	}
	var roles []string
	for _, acc := range *connected {
		roles = append(roles, acc.RoleARN)
		if acc.RoleARN != "arn:aws:iam::444444444444:role/Custom" && (acc.Profile != "management" || !slices.Equal(acc.Regions, []string{"eu-west-1"})) {
			t.Errorf("member account %+v, want the organization's profile and regions", acc)
		}
	}
	slices.Sort(roles)
	want := []string{
		"arn:aws:iam::111111111111:role/TagctlScan",
		"arn:aws:iam::333333333333:role/TagctlScan",
		"arn:aws:iam::444444444444:role/Custom",
	}
	if !slices.Equal(roles, want) {
		t.Errorf("connected %v, want %v (excluded and already configured accounts left out)", roles, want)
	}
	if !strings.Contains(run.stderr, "accepting a partial scan") {
		t.Errorf("an unreachable member must make the scan partial:\n%s", run.stderr)
	}
}

func TestScanAWS_OrganizationUnreachableMemberFailsWithoutAllowPartial(t *testing.T) {
	useOrganization(t, []string{"111111111111", "333333333333"}, map[string]bool{"333333333333": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws_organization:\n    role_name: TagctlScan\n"+demoPolicy)

	run := execute(t, "scan", "aws", "--config", cfg, "--no-files")

	if run.err == nil || !strings.Contains(run.err.Error(), "account 333333333333") || !strings.Contains(run.err.Error(), "--allow-partial") {
		t.Errorf("scan error = %v, want the partial scan naming the account", run.err)
	}
}

func TestApplyAWS_OrganizationConnectsToThePlanAccountsOnly(t *testing.T) {
	_, connected := useOrganization(t, []string{"111111111111", "222222222222", "333333333333"}, nil)
	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  aws_organization:\n    role_name: TagctlApply\n"+demoPolicy)
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "222222222222", Region: "us-east-1"}, Tag: "owner", Action: types.ActionAdd, NewValue: "me"},
	})

	run := execute(t, "apply", "aws", "--config", cfg, "--plan", plan, "--auto-approve")

	if run.err != nil {
		t.Fatalf("apply error = %v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	if len(*connected) != 1 || (*connected)[0].RoleARN != "arn:aws:iam::222222222222:role/TagctlApply" {
		t.Errorf("connected %+v, want only the plan's account", *connected)
	}
}

func TestAuthCheck_OrganizationReportsEveryMember(t *testing.T) {
	useOrganization(t, []string{"111111111111", "333333333333"}, map[string]bool{"333333333333": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "--org-role", "TagctlScan")

	if ExitCode(run.err) != exitError {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitError)
	}
	if !strings.Contains(run.stdout, "aws 111111111111") || !strings.Contains(run.stdout, "aws 333333333333 (acc-333333333333)") ||
		!strings.Contains(run.stdout, "sts:AssumeRole") {
		t.Errorf("want both members, the failing one with its error:\n%s", run.stdout)
	}
}

func TestScanKubernetes_IgnoresTheOrganization(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws_organization:\n    role_name: R\n  kubernetes:\n    - name: c\n"+demoPolicy)
	run := execute(t, "scan", "k8s", "--config", cfg, "--no-files")
	if run.err != nil || got.Clouds.AWSOrganization != nil {
		t.Errorf("scan k8s = %v, organization = %+v", run.err, got.Clouds.AWSOrganization)
	}
}

func TestUnreachableAccount(t *testing.T) {
	u := unreachableAccount{providerName: providerAWS, account: "333333333333", err: errors.New("denied")}
	if _, err := u.ListResources(context.Background()); err == nil || !strings.Contains(err.Error(), "account 333333333333: denied") {
		t.Errorf("ListResources() = %v", err)
	}
	if err := u.ApplyTags(context.Background(), "i-1", nil); err == nil {
		t.Error("ApplyTags() = nil")
	}
	if got := u.Target(); got.Account != "333333333333" || got.Via != "unreachable" {
		t.Errorf("Target() = %+v", got)
	}
}

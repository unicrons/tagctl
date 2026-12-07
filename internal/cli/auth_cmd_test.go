package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

// checkedProvider describes itself and answers CheckAccess with report.
type checkedProvider struct {
	describedProvider
	report provider.AccessReport
	err    error
	write  *bool
}

func (p checkedProvider) CheckAccess(_ context.Context, write bool) (provider.AccessReport, error) {
	if p.write != nil {
		*p.write = write
	}
	return p.report, p.err
}

// useAuthProviders serves the AWS accounts by profile and the clusters by name.
func useAuthProviders(t *testing.T, aws map[string]provider.Provider, clusters map[string]provider.Provider) {
	t.Helper()
	originalAWS, originalK8s := newAWSProvider, newKubernetesProvider
	newAWSProvider = func(_ context.Context, account config.AWSAccount) (provider.Provider, error) {
		if p, ok := aws[account.Profile]; ok {
			return p, nil
		}
		return nil, errors.New("no valid credential sources found")
	}
	newKubernetesProvider = func(_ context.Context, cluster config.KubernetesCluster) (provider.Provider, error) {
		if p, ok := clusters[cluster.Name]; ok {
			return p, nil
		}
		return nil, errors.New("context not found")
	}
	t.Cleanup(func() { newAWSProvider, newKubernetesProvider = originalAWS, originalK8s })
}

const authConfig = "clouds:\n  aws:\n    - profile: production\n  kubernetes:\n    - name: prod-eks\n" + demoPolicy

func TestAuthCheck_AllAllowed(t *testing.T) {
	var write bool
	useAuthProviders(t,
		map[string]provider.Provider{"production": checkedProvider{describedProvider: describedProvider{target: prodTarget}, report: provider.AccessReport{Checked: 145}, write: &write}},
		map[string]provider.Provider{"prod-eks": checkedProvider{describedProvider: describedProvider{target: clusterTarget}, report: provider.AccessReport{Checked: 6}}})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", authConfig)

	run := execute(t, "auth", "check", "--config", cfg, "--apply")

	if run.err != nil {
		t.Fatalf("auth check error = %v\n%s", run.err, run.stdout)
	}
	for _, want := range []string{
		"aws 123456789012", "assumed-role/TagctlScan via profile production", "scan+apply  145/145 allowed",
		"kubernetes prod-eks", "context prod-eks via ~/.kube/config", "6/6 allowed",
	} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, run.stdout)
		}
	}
	if !write {
		t.Error("--apply did not reach CheckAccess")
	}
}

func TestAuthCheck_DeniedIsExitOne(t *testing.T) {
	useAuthProviders(t, map[string]provider.Provider{"production": checkedProvider{
		describedProvider: describedProvider{target: prodTarget},
		report: provider.AccessReport{
			Checked: 145, Denied: []string{"bedrock:ListGuardrails", "ce:GetCostAndUsage"},
			Impact: []string{"'tagctl cost' fails", "scan skips the resources of: bedrock"},
		},
	}}, nil)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws:\n    - profile: production\n"+demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg)

	if ExitCode(run.err) != exitGateFailed {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitGateFailed)
	}
	for _, want := range []string{"143/145 allowed", "denied    bedrock:ListGuardrails, ce:GetCostAndUsage", "impact    'tagctl cost' fails", "scan skips the resources of: bedrock"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, run.stdout)
		}
	}
}

func TestAuthCheck_UnreachableIsExitTwoAndTheOthersAreChecked(t *testing.T) {
	useAuthProviders(t, nil, map[string]provider.Provider{"prod-eks": checkedProvider{describedProvider: describedProvider{target: clusterTarget}, report: provider.AccessReport{Checked: 6}}})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", authConfig)

	run := execute(t, "auth", "check", "--config", cfg)

	if ExitCode(run.err) != exitError {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitError)
	}
	if !strings.Contains(run.stdout, "aws profile production") || !strings.Contains(run.stdout, "no valid credential sources found") {
		t.Errorf("want the failing account and its error:\n%s", run.stdout)
	}
	if !strings.Contains(run.stdout, "6/6 allowed") {
		t.Errorf("the reachable cluster was not checked:\n%s", run.stdout)
	}
}

func TestAuthCheck_UncheckedIsExitZero(t *testing.T) {
	useAuthProviders(t, map[string]provider.Provider{
		"production": checkedProvider{describedProvider: describedProvider{target: prodTarget}, report: provider.AccessReport{Unchecked: "iam:SimulatePrincipalPolicy is denied"}},
	}, map[string]provider.Provider{"prod-eks": describedProvider{target: clusterTarget}})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", authConfig)

	run := execute(t, "auth", "check", "--config", cfg)

	if run.err != nil {
		t.Fatalf("auth check error = %v\n%s", run.err, run.stdout)
	}
	if !strings.Contains(run.stdout, "not checked: iam:SimulatePrincipalPolicy is denied") ||
		!strings.Contains(run.stdout, "not checked: this provider cannot check its permissions") {
		t.Errorf("want both accounts reported as not checked:\n%s", run.stdout)
	}
}

func TestAuthCheck_JSON(t *testing.T) {
	useAuthProviders(t, map[string]provider.Provider{"production": checkedProvider{
		describedProvider: describedProvider{target: prodTarget},
		report:            provider.AccessReport{Checked: 2, Denied: []string{"ce:GetCostAndUsage"}, Impact: []string{"'tagctl cost' fails"}},
	}}, nil)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws:\n    - profile: production\n"+demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "-o", "json")

	var results []authResult
	if err := json.Unmarshal([]byte(run.stdout), &results); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, run.stdout)
	}
	if len(results) != 1 || results[0].Account != "123456789012" || results[0].Checked != 2 || results[0].Denied[0] != "ce:GetCostAndUsage" {
		t.Errorf("results = %+v", results)
	}
}

func TestAuthCheck_NothingConfigured(t *testing.T) {
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)
	run := execute(t, "auth", "check", "--config", cfg)
	if run.err == nil || !strings.Contains(run.err.Error(), "no AWS account or Kubernetes cluster") {
		t.Errorf("auth check error = %v", run.err)
	}
}

func TestAuthCheck_FlagsSelectTheAccount(t *testing.T) {
	useAuthProviders(t, map[string]provider.Provider{"other": checkedProvider{describedProvider: describedProvider{target: ciTarget}, report: provider.AccessReport{Checked: 1}}}, nil)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "-p", "other")

	if run.err != nil || !strings.Contains(run.stdout, "aws 210987654321") {
		t.Errorf("auth check -p other = %v:\n%s", run.err, run.stdout)
	}
}

func TestAuthWhoami(t *testing.T) {
	useAuthProviders(t, map[string]provider.Provider{"production": describedProvider{target: prodTarget}}, nil)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", authConfig)

	run := execute(t, "auth", "whoami", "--config", cfg)

	if ExitCode(run.err) != exitError {
		t.Errorf("exit code = %d, want %d for the unreachable cluster", ExitCode(run.err), exitError)
	}
	if !strings.Contains(run.stdout, "Targets (1)") || !strings.Contains(run.stdout, "assumed-role/TagctlScan") {
		t.Errorf("want the targets table on stdout:\n%s", run.stdout)
	}
	if !strings.Contains(run.stdout, "✗ kubernetes prod-eks: context not found") {
		t.Errorf("want the unreachable cluster listed:\n%s", run.stdout)
	}
}

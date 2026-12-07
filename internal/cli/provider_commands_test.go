package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// captureScanConfig replaces the scan providers with none and records the
// config scan built them from.
func captureScanConfig(t *testing.T) *config.Config {
	t.Helper()
	got := &config.Config{}
	original := scanProviders
	scanProviders = func(_ context.Context, cfg *config.Config, _ []string) ([]provider.Provider, error) {
		*got = *cfg
		return nil, nil
	}
	t.Cleanup(func() { scanProviders = original })
	return got
}

const bothProviders = "clouds:\n  aws:\n    - profile: prod\n  kubernetes:\n    - name: cluster\n" + demoPolicy

func TestScanAWS_IgnoresTheClusters(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", bothProviders)

	run := execute(t, "scan", "aws", "--config", cfg, "--no-files")

	if run.err != nil {
		t.Fatalf("scan aws error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.AWS) != 1 || got.Clouds.AWS[0].Profile != "prod" || len(got.Clouds.Kubernetes) != 0 {
		t.Errorf("clouds = %+v, want the AWS account only", got.Clouds)
	}
}

func TestScanKubernetes_IgnoresTheAccounts(t *testing.T) {
	for _, name := range []string{"k8s", "kubernetes"} {
		t.Run(name, func(t *testing.T) {
			got := captureScanConfig(t)
			cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", bothProviders)

			run := execute(t, "scan", name, "--config", cfg, "--no-files")

			if run.err != nil {
				t.Fatalf("scan %s error = %v\n%s", name, run.err, run.stderr)
			}
			if len(got.Clouds.AWS) != 0 || len(got.Clouds.Kubernetes) != 1 || got.Clouds.Kubernetes[0].Name != "cluster" {
				t.Errorf("clouds = %+v, want the cluster only", got.Clouds)
			}
		})
	}
}

func TestProviderSubcommands_WorkWithoutCloudsInTheConfig(t *testing.T) {
	useCurrentContext(t, "dev", nil)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	t.Run("aws uses the SDK default chain", func(t *testing.T) {
		got := captureScanConfig(t)
		run := execute(t, "scan", "aws", "--config", cfg, "--no-files")
		if run.err != nil || strings.Contains(run.stderr, "DEMO MODE") {
			t.Fatalf("scan aws error = %v\n%s", run.err, run.stderr)
		}
		if len(got.Clouds.AWS) != 1 || got.Clouds.AWS[0].Profile != "" {
			t.Errorf("accounts = %+v, want one default-chain account", got.Clouds.AWS)
		}
	})

	t.Run("k8s uses the current context", func(t *testing.T) {
		got := captureScanConfig(t)
		run := execute(t, "scan", "k8s", "--config", cfg, "--no-files")
		if run.err != nil || strings.Contains(run.stderr, "DEMO MODE") {
			t.Fatalf("scan k8s error = %v\n%s", run.err, run.stderr)
		}
		if len(got.Clouds.Kubernetes) != 1 || got.Clouds.Kubernetes[0].Name != "dev" {
			t.Errorf("clusters = %+v, want the current context", got.Clouds.Kubernetes)
		}
	})

	t.Run("aws flags create the account", func(t *testing.T) {
		got := captureScanConfig(t)
		run := execute(t, "scan", "aws", "--config", cfg, "--no-files", "-p", "audit", "--region", "eu-west-1")
		if run.err != nil {
			t.Fatalf("scan aws error = %v\n%s", run.err, run.stderr)
		}
		if len(got.Clouds.AWS) != 1 || got.Clouds.AWS[0].Profile != "audit" {
			t.Errorf("accounts = %+v", got.Clouds.AWS)
		}
	})
}

func TestProviderSubcommands_HaveOnlyTheirFlags(t *testing.T) {
	tests := []struct {
		cmd       *cobra.Command
		has, lack []string
	}{
		{scanAWSCmd, []string{"profile", "role", "mfa", "region", "exclude-region", "fail-under", "quiet", "no-files"}, []string{"context", "kubeconfig", "namespace"}},
		{scanKubernetesCmd, []string{"context", "kubeconfig", "namespace", "fail-under", "quiet", "resource-type"}, []string{"profile", "role", "region"}},
		{applyAWSCmd, []string{"profile", "role", "plan", "auto-approve", "allow-removals"}, []string{"context", "region"}},
		{applyKubernetesCmd, []string{"context", "plan", "interactive"}, []string{"profile", "role"}},
	}
	for _, tt := range tests {
		t.Run(tt.cmd.Parent().Name()+" "+tt.cmd.Name(), func(t *testing.T) {
			for _, name := range tt.has {
				if tt.cmd.Flags().Lookup(name) == nil {
					t.Errorf("lacks --%s", name)
				}
			}
			for _, name := range tt.lack {
				if tt.cmd.Flags().Lookup(name) != nil {
					t.Errorf("has --%s, which belongs to another provider", name)
				}
			}
		})
	}
}

func TestBareCommands_HideTheProviderFlags(t *testing.T) {
	for _, cmd := range []*cobra.Command{scanCmd, applyCmd} {
		for _, name := range []string{"profile", "role", "context", "kubeconfig"} {
			f := cmd.Flags().Lookup(name)
			if f == nil {
				t.Errorf("%s lost --%s, which stays for one release", cmd.Name(), name)
				continue
			}
			if !f.Hidden || f.Deprecated == "" {
				t.Errorf("%s --%s is not hidden and deprecated", cmd.Name(), name)
			}
		}
	}

	run := execute(t, "scan", "--help")
	if run.err != nil {
		t.Fatal(run.err)
	}
	_, flags, found := strings.Cut(run.stdout, "\nFlags:\n")
	if !found {
		t.Fatalf("scan --help has no Flags section:\n%s", run.stdout)
	}
	if strings.Contains(flags, "--profile") || strings.Contains(flags, "--context") {
		t.Errorf("scan --help lists a deprecated flag:\n%s", flags)
	}
	if !strings.Contains(run.stdout, "Available Commands:") || !strings.Contains(run.stdout, "  k8s ") {
		t.Errorf("scan --help does not list the subcommands:\n%s", run.stdout)
	}
}

func TestBareScan_DeprecatedFlagStillWorks(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "scan", "--config", cfg, "--no-files", "--profile", "legacy")

	if run.err != nil {
		t.Fatalf("scan --profile error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.AWS) != 1 || got.Clouds.AWS[0].Profile != "legacy" {
		t.Errorf("accounts = %+v, want the deprecated flag applied", got.Clouds.AWS)
	}
	if !strings.Contains(run.stdout+run.stderr, "use 'tagctl scan aws --profile'") {
		t.Errorf("no deprecation notice:\n%s\n%s", run.stdout, run.stderr)
	}
}

func TestScan_UnknownSubcommandIsAnError(t *testing.T) {
	run := execute(t, "scan", "gcp")
	if run.err == nil || ExitCode(run.err) != exitError {
		t.Errorf("scan gcp error = %v, want a usage error", run.err)
	}
}

func TestApplyKubernetes_SkipsTheOtherProviders(t *testing.T) {
	useFailingCluster(t, "denied")
	answerApplyPrompts(t, "", false)

	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  aws:\n    - profile: prod\n  kubernetes:\n    - name: prod\n")
	deployment := types.Resource{ID: "k8s_deployment/app/web", Type: "k8s_deployment", Provider: providerKubernetes, Account: "prod", Region: "app"}
	instance := types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "123456789012", Region: "us-east-1"}
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: deployment, Tag: "owner", Action: types.ActionAdd, NewValue: "me"},
		{Resource: instance, Tag: "owner", Action: types.ActionAdd, NewValue: "me"},
		{Resource: instance, Tag: "team", Action: types.ActionAdd, NewValue: "web"},
	})

	run := execute(t, "apply", "k8s", "--config", cfg, "--plan", plan, "--auto-approve")

	if !strings.Contains(run.stderr, "Skipping 2 change(s) for providers other than kubernetes") {
		t.Errorf("want the skipped AWS changes reported:\n%s", run.stderr)
	}
	if !strings.Contains(run.stdout, "[1/1]") || strings.Contains(run.stdout, "i-1") {
		t.Errorf("want only the cluster change applied:\n%s", run.stdout)
	}
}

func TestOnlyProviderChanges(t *testing.T) {
	plan := &types.Plan{ID: "p", Changes: []types.TagChange{
		{Resource: types.Resource{Provider: providerAWS}},
		{Resource: types.Resource{Provider: providerKubernetes}},
	}}

	whole, skipped := onlyProviderChanges(plan, "")
	if whole != plan || skipped != 0 {
		t.Errorf("no selection = %v, %d, want the plan untouched", whole, skipped)
	}

	kept, skipped := onlyProviderChanges(plan, providerAWS)
	if len(kept.Changes) != 1 || skipped != 1 || kept.ID != "p" || len(plan.Changes) != 2 {
		t.Errorf("onlyProviderChanges(aws) = %+v, %d", kept, skipped)
	}
}

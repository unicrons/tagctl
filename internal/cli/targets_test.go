package cli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// describedProvider is a provider with a Target and nothing to list.
type describedProvider struct{ target provider.Target }

func (p describedProvider) Name() string            { return p.target.Provider }
func (p describedProvider) AccountID() string       { return p.target.Account }
func (p describedProvider) Target() provider.Target { return p.target }
func (p describedProvider) ListResources(context.Context) ([]types.Resource, error) {
	return nil, nil
}
func (p describedProvider) ApplyTags(context.Context, string, map[string]string) error { return nil }

var (
	prodTarget = provider.Target{
		Provider: providerAWS, Account: "123456789012", Identity: "assumed-role/TagctlScan",
		Via: "profile production", Scope: []string{"a", "b", "c", "d"}, ScopeKind: provider.ScopeRegions,
	}
	ciTarget = provider.Target{
		Provider: providerAWS, Account: "210987654321", Identity: "user/ci-runner",
		Via: "env", Scope: []string{"eu-west-1", "us-east-1"}, ScopeKind: provider.ScopeRegions,
	}
	clusterTarget = provider.Target{
		Provider: providerKubernetes, Account: "prod-eks", Identity: "context prod-eks",
		Via: "~/.kube/config", Scope: []string{"app", "backend"}, ScopeKind: provider.ScopeNamespaces,
	}
)

func TestFormatScope(t *testing.T) {
	tests := []struct {
		target provider.Target
		want   string
	}{
		{provider.Target{ScopeKind: provider.ScopeRegions}, "all regions"},
		{provider.Target{}, "all regions"},
		{provider.Target{ScopeKind: provider.ScopeNamespaces}, "all namespaces"},
		{provider.Target{Scope: []string{"eu-west-1"}, ScopeKind: provider.ScopeRegions}, "eu-west-1"},
		{provider.Target{Scope: []string{"a", "b", "c"}, ScopeKind: provider.ScopeRegions}, "a, b, c"},
		{prodTarget, "4 regions"},
		{clusterTarget, "ns app, backend"},
		{provider.Target{Scope: []string{"a", "b", "c", "d", "e"}, ScopeKind: provider.ScopeNamespaces}, "5 namespaces"},
	}
	for _, tt := range tests {
		if got := formatScope(tt.target); got != tt.want {
			t.Errorf("formatScope(%+v) = %q, want %q", tt.target, got, tt.want)
		}
	}
}

func TestTargetsOf_ProviderWithoutDescription(t *testing.T) {
	got := targetsOf([]provider.Provider{failingCluster{}, describedProvider{target: ciTarget}})

	if len(got) != 2 {
		t.Fatalf("targetsOf() = %+v, want two rows", got)
	}
	if got[0].Provider != providerKubernetes || got[0].Account != "prod" || got[0].Identity != "-" {
		t.Errorf("fallback row = %+v, want the name and account with no identity", got[0])
	}
	if got[1].Account != ciTarget.Account {
		t.Errorf("described row = %+v, want the provider's own target", got[1])
	}
}

func TestPrintTargets_Scan(t *testing.T) {
	var out bytes.Buffer
	printTargets(&out, scanRows([]provider.Target{prodTarget, ciTarget, clusterTarget}))

	got := out.String()
	for _, want := range []string{
		"Targets (3)",
		"PROVIDER    ACCOUNT",
		"aws         123456789012  assumed-role/TagctlScan  profile production  4 regions",
		"aws         210987654321  user/ci-runner           env                 eu-west-1, us-east-1",
		"kubernetes  prod-eks      context prod-eks         ~/.kube/config      ns app, backend",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("table lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "CHANGES") {
		t.Errorf("a scan table has no CHANGES column:\n%s", got)
	}
}

func TestPrintTargets_NoRowsPrintsNothing(t *testing.T) {
	var out bytes.Buffer
	printTargets(&out, nil)
	if out.Len() != 0 {
		t.Errorf("printTargets(nil) wrote %q", out.String())
	}
}

func TestPrintTargets_NeutralisesControlCharacters(t *testing.T) {
	var out bytes.Buffer
	target := clusterTarget
	target.Account += injected
	target.Identity += injected
	target.Via += injected
	target.Scope = []string{"ns" + injected}
	printTargets(&out, scanRows([]provider.Target{target}))

	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Errorf("table carries control characters: %q", out.String())
	}
}

func TestPrintTargets_Truncates(t *testing.T) {
	targets := make([]provider.Target, maxTargetRows+5)
	for i := range targets {
		targets[i] = provider.Target{Provider: providerAWS, Account: fmt.Sprintf("%012d", i)}
	}

	t.Run("at the default level", func(t *testing.T) {
		var out bytes.Buffer
		printTargets(&out, scanRows(targets))
		got := out.String()
		if !strings.Contains(got, fmt.Sprintf("Targets (%d)", len(targets))) || !strings.Contains(got, "… and 5 more") {
			t.Errorf("want the full count and the truncation line:\n%s", got)
		}
		if strings.Contains(got, targets[maxTargetRows].Account) {
			t.Errorf("row %d is listed past the limit", maxTargetRows+1)
		}
	})

	t.Run("at info level", func(t *testing.T) {
		setLogLevel(t, log.LevelInfo)
		var out bytes.Buffer
		printTargets(&out, scanRows(targets))
		got := out.String()
		if strings.Contains(got, "more") || !strings.Contains(got, targets[len(targets)-1].Account) {
			t.Errorf("want every row at info level:\n%s", got)
		}
	})
}

func TestApplyRows(t *testing.T) {
	change := func(providerName, account string) types.TagChange {
		return types.TagChange{Resource: types.Resource{Provider: providerName, Account: account}, Tag: "owner", Action: types.ActionAdd}
	}
	plan := &types.Plan{Changes: []types.TagChange{
		change(providerAWS, "123456789012"),
		change(providerAWS, "123456789012"),
		change(providerKubernetes, "prod-eks"),
		change(providerAWS, "999999999999"),
	}}

	rows := applyRows([]provider.Target{prodTarget, ciTarget, clusterTarget}, plan)

	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = fmt.Sprintf("%s/%s %s %d", r.Provider, r.Account, r.Via, r.changes)
	}
	want := []string{
		"aws/123456789012 profile production 2",
		"kubernetes/prod-eks ~/.kube/config 1",
		"aws/999999999999 " + notConfigured + " 1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("applyRows() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	var out bytes.Buffer
	printTargets(&out, rows)
	if !strings.Contains(out.String(), "CHANGES") {
		t.Errorf("an apply table has a CHANGES column:\n%s", out.String())
	}
}

func TestShowTargets(t *testing.T) {
	tests := []struct {
		name     string
		terminal bool
		level    log.Level
		quiet    bool
		want     bool
	}{
		{name: "terminal", terminal: true, level: log.LevelError, want: true},
		{name: "pipe", level: log.LevelError, want: false},
		{name: "pipe at info", level: log.LevelInfo, want: true},
		{name: "terminal with --quiet", terminal: true, level: log.LevelError, quiet: true, want: false},
		{name: "info with --quiet", level: log.LevelDebug, quiet: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setStderrTerminal(t, tt.terminal)
			setLogLevel(t, tt.level)
			cmd := scanCmd
			if tt.quiet {
				setFlag(t, cmd, flagQuiet, "true")
			}
			if got := showTargets(cmd); got != tt.want {
				t.Errorf("showTargets() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScan_PrintsTargetsBeforeDiscovery(t *testing.T) {
	useScanProviders(t, describedProvider{target: ciTarget}, describedProvider{target: clusterTarget})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws:\n    - regions: [us-east-1]\n"+demoPolicy)

	t.Run("on a terminal", func(t *testing.T) {
		setStderrTerminal(t, true)
		run := execute(t, "scan", "--config", cfg, "--no-files", "-o", "json")
		if run.err != nil {
			t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
		}
		table := strings.Index(run.stderr, "Targets (2)")
		discovery := strings.Index(run.stderr, "Discovering resources")
		if table < 0 || discovery < 0 || table > discovery {
			t.Errorf("want the targets table on stderr before discovery:\n%s", run.stderr)
		}
		if strings.Contains(run.stdout, "Targets (") {
			t.Errorf("the table leaked to stdout:\n%s", run.stdout)
		}
	})

	t.Run("with --quiet", func(t *testing.T) {
		setStderrTerminal(t, true)
		run := execute(t, "scan", "--config", cfg, "--no-files", "--quiet")
		if run.err != nil || strings.Contains(run.stderr, "Targets (") {
			t.Errorf("--quiet still printed the table (err %v):\n%s", run.err, run.stderr)
		}
	})

	t.Run("piped", func(t *testing.T) {
		setStderrTerminal(t, false)
		run := execute(t, "scan", "--config", cfg, "--no-files")
		if run.err != nil || strings.Contains(run.stderr, "Targets (") {
			t.Errorf("a piped stderr got the table (err %v):\n%s", run.err, run.stderr)
		}
	})
}

func TestApply_PrintsTargetsBeforeThePrompt(t *testing.T) {
	setStderrTerminal(t, true)
	useFailingCluster(t, "denied")
	answerApplyPrompts(t, "n\n", true)

	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  kubernetes:\n    - name: prod\n")
	resource := types.Resource{ID: "k8s_deployment/app/web", Type: "k8s_deployment", Provider: providerKubernetes, Account: "prod", Region: "app"}
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: resource, Tag: "owner", Action: types.ActionAdd, NewValue: "me", Reason: types.ReasonDefault},
		{Resource: resource, Tag: "team", Action: types.ActionAdd, NewValue: "web", Reason: types.ReasonDefault},
	})

	run := execute(t, "apply", "--config", cfg, "--plan", plan)
	if run.err != nil {
		t.Fatalf("apply error = %v\n%s", run.err, run.stderr)
	}

	table := strings.Index(run.stderr, "Targets (1)")
	prompt := strings.Index(run.stderr, "Do you want to apply")
	if table < 0 || prompt < 0 || table > prompt {
		t.Fatalf("want the targets table before the prompt:\n%s", run.stderr)
	}
	if !strings.Contains(run.stderr, "CHANGES") || !strings.Contains(run.stderr, "kubernetes  prod") {
		t.Errorf("want the cluster with its change count:\n%s", run.stderr)
	}
}

func TestApply_MockPrintsNoTargets(t *testing.T) {
	setStderrTerminal(t, true)
	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  kubernetes:\n    - name: prod\n")
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "1"}, Tag: "owner", Action: types.ActionAdd, NewValue: "me"},
	})

	run := execute(t, "apply", "--config", cfg, "--plan", plan, "--mock", "--auto-approve")
	if run.err != nil || strings.Contains(run.stderr, "Targets (") {
		t.Errorf("a simulated apply printed targets (err %v):\n%s", run.err, run.stderr)
	}
}

func useScanProviders(t *testing.T, providers ...provider.Provider) {
	t.Helper()
	original := scanProviders
	scanProviders = func(context.Context, *config.Config, []string) ([]provider.Provider, error) {
		return providers, nil
	}
	t.Cleanup(func() { scanProviders = original })
}

func setStderrTerminal(t *testing.T, terminal bool) {
	t.Helper()
	original := stderrIsTerminal
	stderrIsTerminal = func() bool { return terminal }
	t.Cleanup(func() { stderrIsTerminal = original })
}

func setLogLevel(t *testing.T, level log.Level) {
	t.Helper()
	original := log.GetLevel()
	log.SetLevel(level)
	t.Cleanup(func() { log.SetLevel(original) })
}

// setFlag sets a flag of cmd for the test and restores its default after.
func setFlag(t *testing.T, cmd *cobra.Command, name, value string) {
	t.Helper()
	flag := cmd.Flags().Lookup(name)
	if err := cmd.Flags().Set(name, value); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Flags().Set(name, flag.DefValue)
		flag.Changed = false
	})
}

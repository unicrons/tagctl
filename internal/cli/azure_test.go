package cli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/provider/azure"
	"github.com/unicrons/tagctl/internal/types"
)

const (
	subA = "00000000-0000-0000-0000-00000000000a"
	subB = "00000000-0000-0000-0000-00000000000b"
)

const withAzure = "clouds:\n  aws:\n    - profile: prod\n  gcp:\n    - project: my-project\n  azure:\n    - subscription: " + subA +
	"\n      locations: [westeurope]\n  kubernetes:\n    - name: cluster\n" + demoPolicy

func TestScanAzure_IgnoresTheOtherProviders(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", withAzure)

	run := execute(t, "scan", "azure", "--config", cfg, "--no-files")

	if run.err != nil {
		t.Fatalf("scan azure error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.Azure) != 1 || got.Clouds.Azure[0].Subscription != subA || len(got.Clouds.AWS) != 0 ||
		len(got.Clouds.GCP) != 0 || len(got.Clouds.Kubernetes) != 0 {
		t.Errorf("clouds = %+v, want the Azure subscription only", got.Clouds)
	}
}

func TestScanAzure_DefaultSubscription(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	if run := execute(t, "scan", "az", "--config", cfg, "--no-files"); run.err != nil {
		t.Fatalf("scan az error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.Azure) != 1 || got.Clouds.Azure[0].Subscription != "" {
		t.Errorf("clouds.azure = %+v, want one entry for every readable subscription", got.Clouds.Azure)
	}
}

func TestScanOtherProviders_IgnoreAzure(t *testing.T) {
	for _, sub := range []string{"aws", "gcp", "k8s"} {
		got := captureScanConfig(t)
		cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", withAzure)
		if run := execute(t, "scan", sub, "--config", cfg, "--no-files"); run.err != nil {
			t.Fatalf("scan %s error = %v", sub, run.err)
		}
		if len(got.Clouds.Azure) != 0 {
			t.Errorf("scan %s kept clouds.azure = %+v", sub, got.Clouds.Azure)
		}
	}
}

func TestScanAzure_Flags(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", withAzure)

	run := execute(t, "scan", "azure", "--config", cfg, "--no-files", "--subscription-id", subA+","+subB,
		"--location", "eastus", "--resource-group", "rg-web")

	if run.err != nil {
		t.Fatalf("scan azure error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.Azure) != 2 || got.Clouds.Azure[1].Subscription != subB || got.Clouds.Azure[0].Locations[0] != "eastus" ||
		got.Clouds.Azure[1].ResourceGroups[0] != "rg-web" {
		t.Errorf("clouds.azure = %+v", got.Clouds.Azure)
	}
}

func TestBareScan_RegionDoesNotReachAzure(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", withAzure)
	if run := execute(t, "scan", "--config", cfg, "--no-files", "--region", "eu-west-1"); run.err != nil {
		t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.Azure) != 1 || got.Clouds.Azure[0].Locations[0] != "westeurope" {
		t.Errorf("an AWS --region reached clouds.azure: %+v", got.Clouds.Azure)
	}
}

func TestApplyAzureFlags(t *testing.T) {
	t.Run("subscriptions inherit the only entry", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Subscription: subA, Locations: []string{"westeurope"}}}}}
		if err := applyAzureFlags(cfg, azureFlags{subscriptions: []string{subB}}); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.Azure) != 1 || cfg.Clouds.Azure[0].Subscription != subB || cfg.Clouds.Azure[0].Locations[0] != "westeurope" {
			t.Errorf("clouds.azure = %+v", cfg.Clouds.Azure)
		}
	})

	t.Run("scope flags alone describe the default subscription", func(t *testing.T) {
		cfg := &config.Config{}
		if err := applyAzureFlags(cfg, azureFlags{locations: []string{"eastus"}}); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.Azure) != 1 || cfg.Clouds.Azure[0].Subscription != "" || cfg.Clouds.Azure[0].Locations[0] != "eastus" {
			t.Errorf("clouds.azure = %+v", cfg.Clouds.Azure)
		}
	})

	t.Run("nothing set", func(t *testing.T) {
		cfg := &config.Config{}
		if err := applyAzureFlags(cfg, azureFlags{}); err != nil || len(cfg.Clouds.Azure) != 0 {
			t.Errorf("applyAzureFlags() = %v, %+v", err, cfg.Clouds.Azure)
		}
	})

	for name, tt := range map[string]struct {
		cfg     *config.Config
		flags   azureFlags
		wantErr string
	}{
		"subscriptions with several entries": {&config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Subscription: subA}, {Subscription: subB}}}},
			azureFlags{subscriptions: []string{subA}}, "configures 2"},
		"bad subscription": {&config.Config{}, azureFlags{subscriptions: []string{"my-subscription"}}, "want a subscription id"},
		"display name":     {&config.Config{}, azureFlags{locations: []string{"West Europe"}}, "invalid location"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := applyAzureFlags(tt.cfg, tt.flags); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("applyAzureFlags() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestInitProviders_Azure(t *testing.T) {
	// initProviders connects the subscriptions in parallel.
	var mu sync.Mutex
	var seen []config.AzureAccount
	original := newAzureProvider
	newAzureProvider = func(_ context.Context, account config.AzureAccount) (provider.Provider, error) {
		mu.Lock()
		seen = append(seen, account)
		mu.Unlock()
		if account.Subscription == subB {
			return nil, errors.New("no credentials")
		}
		return describedProvider{target: provider.Target{Provider: providerAzure, Account: account.Subscription}}, nil
	}
	t.Cleanup(func() { newAzureProvider = original })

	useAzureSubscriptions(t, []azure.Subscription{{ID: subA}, {ID: "00000000-0000-0000-0000-00000000000c", Name: "Dev"}}, nil)
	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Subscription: subA}, {}}}}
	providers, err := initProviders(context.Background(), cfg, nil)
	if err != nil || len(providers) != 2 || len(seen) != 2 {
		t.Fatalf("initProviders() = %d providers, %v", len(providers), err)
	}
	if !hasConfiguredProviders(&config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{}}}}) {
		t.Error("an Azure subscription alone is a configured provider")
	}

	cfg.Clouds.Azure = []config.AzureAccount{{Subscription: subB}}
	if _, err = initProviders(context.Background(), cfg, nil); err == nil || !strings.Contains(err.Error(), "azure "+subB) {
		t.Errorf("initProviders() error = %v", err)
	}
}

func TestApplyAzure_SkipsTheOtherProviders(t *testing.T) {
	var applied []string
	original := newAzureProvider
	newAzureProvider = func(_ context.Context, account config.AzureAccount) (provider.Provider, error) {
		return recordingProvider{name: providerAzure, account: account.Subscription, applied: &applied}, nil
	}
	t.Cleanup(func() { newAzureProvider = original })

	vm := "/subscriptions/" + subA + "/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm1"
	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  azure:\n    - subscription: "+subA+"\n"+demoPolicy)
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: types.Resource{ID: vm, Type: "azurerm_virtual_machine", Provider: providerAzure, Account: subA}, Tag: "owner", Action: types.ActionAdd, NewValue: "web"},
		{Resource: types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "111111111111"}, Tag: "owner", Action: types.ActionAdd, NewValue: "x"},
	})

	run := execute(t, "apply", "azure", "--config", cfg, "--plan", plan, "--auto-approve")

	if run.err != nil {
		t.Fatalf("apply azure error = %v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	if len(applied) != 1 || applied[0] != vm {
		t.Errorf("applied = %v, want the Azure change only", applied)
	}
	if !strings.Contains(run.stderr, "Skipping 1 change(s) for providers other than azure") {
		t.Errorf("stderr lacks the skipped count:\n%s", run.stderr)
	}
}

func TestAuthCheck_AzureIsConnected(t *testing.T) {
	original := newAzureProvider
	newAzureProvider = func(_ context.Context, account config.AzureAccount) (provider.Provider, error) {
		return describedProvider{target: provider.Target{Provider: providerAzure, Account: account.Subscription, Identity: "ana@contoso.com", Via: "az login"}}, nil
	}
	t.Cleanup(func() { newAzureProvider = original })
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  azure:\n    - subscription: "+subA+"\n"+demoPolicy)

	run := execute(t, "auth", "whoami", "--config", cfg)

	if run.err != nil {
		t.Fatalf("auth whoami error = %v\n%s", run.err, run.stderr)
	}
	for _, want := range []string{subA, "ana@contoso.com"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, run.stdout)
		}
	}
}

func useAzureSubscriptions(t *testing.T, subscriptions []azure.Subscription, err error) *[]config.AzureAccount {
	t.Helper()
	var asked []config.AzureAccount
	original := discoverAzureSubscriptions
	discoverAzureSubscriptions = func(_ context.Context, account config.AzureAccount) ([]azure.Subscription, error) {
		asked = append(asked, account)
		return subscriptions, err
	}
	t.Cleanup(func() { discoverAzureSubscriptions = original })
	return &asked
}

func TestApplyAzureFlags_Auth(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{
		{Subscription: subA, Auth: config.AzureAuthManagedIdentity, ManagedIdentityClientID: subB},
		{Subscription: subB, Auth: config.AzureAuthCLI, TenantID: "contoso.onmicrosoft.com"},
	}}}
	if err := applyAzureFlags(cfg, azureFlags{auth: config.AzureAuthServicePrincipalEnv}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range cfg.Clouds.Azure {
		if entry.Auth != config.AzureAuthServicePrincipalEnv || entry.TenantID != "" || entry.ManagedIdentityClientID != "" {
			t.Errorf("entry = %+v, want sp_env without the tenant and identity of the old mode", entry)
		}
	}

	cfg = &config.Config{}
	if err := applyAzureFlags(cfg, azureFlags{auth: config.AzureAuthBrowser, tenantID: "contoso.onmicrosoft.com"}); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Clouds.Azure) != 1 || cfg.Clouds.Azure[0].Subscription != "" || cfg.Clouds.Azure[0].TenantID != "contoso.onmicrosoft.com" {
		t.Errorf("clouds.azure = %+v", cfg.Clouds.Azure)
	}

	if err := applyAzureFlags(&config.Config{}, azureFlags{auth: config.AzureAuthBrowser}); err == nil || !strings.Contains(err.Error(), "--browser-auth needs --tenant-id") {
		t.Errorf("applyAzureFlags() = %v, want the tenant required", err)
	}
}

func TestScanAzure_AuthFlags(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", withAzure)

	run := execute(t, "scan", "azure", "--config", cfg, "--no-files", "--az-cli-auth", "--tenant-id", "contoso.onmicrosoft.com")
	if run.err != nil {
		t.Fatalf("scan azure error = %v\n%s", run.err, run.stderr)
	}
	if got.Clouds.Azure[0].Auth != config.AzureAuthCLI || got.Clouds.Azure[0].TenantID != "contoso.onmicrosoft.com" {
		t.Errorf("clouds.azure = %+v", got.Clouds.Azure)
	}

	run = execute(t, "scan", "azure", "--config", cfg, "--no-files", "--az-cli-auth", "--browser-auth")
	if ExitCode(run.err) != exitError || !strings.Contains(run.err.Error(), "none of the others can be") {
		t.Errorf("two auth flags = %v, want a usage error", run.err)
	}
}

func TestInitProviders_AzureDiscovery(t *testing.T) {
	// initProviders connects the subscriptions in parallel.
	var mu sync.Mutex
	var connected []string
	original := newAzureProvider
	newAzureProvider = func(_ context.Context, account config.AzureAccount) (provider.Provider, error) {
		mu.Lock()
		connected = append(connected, account.Subscription+"/"+account.Auth)
		mu.Unlock()
		if account.Subscription == subB {
			return nil, errors.New("AuthorizationFailed")
		}
		return describedProvider{target: provider.Target{Provider: providerAzure, Account: account.Subscription}}, nil
	}
	t.Cleanup(func() { newAzureProvider = original })
	asked := useAzureSubscriptions(t, []azure.Subscription{{ID: subA, Name: "Prod"}, {ID: subB, Name: "Old"}}, nil)

	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Auth: config.AzureAuthCLI}}}}
	providers, err := initProviders(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || (*asked)[0].Auth != config.AzureAuthCLI {
		t.Errorf("discovery asked with %+v, want the entry's auth", *asked)
	}
	if len(providers) != 2 || len(connected) != 2 || !strings.HasSuffix(connected[0], "/az_cli") || !strings.HasSuffix(connected[1], "/az_cli") {
		t.Fatalf("providers = %d, connected %v", len(providers), connected)
	}
	if _, listErr := providers[1].ListResources(context.Background()); listErr == nil || !strings.Contains(listErr.Error(), "AuthorizationFailed") {
		t.Errorf("an unreachable subscription lists with %v, want its error", listErr)
	}

	useAzureSubscriptions(t, nil, errors.New("no login"))
	if _, err = initProviders(context.Background(), cfg, nil); err == nil || !strings.Contains(err.Error(), "listing the Azure subscriptions") {
		t.Errorf("initProviders() error = %v", err)
	}
}

func TestAzureMembers_SkipNamedSubscriptions(t *testing.T) {
	useAzureSubscriptions(t, []azure.Subscription{{ID: strings.ToUpper(subA)}, {ID: subB}}, nil)
	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Subscription: subA, Locations: []string{"westeurope"}}, {Locations: []string{"eastus"}}}}}
	members, err := azureMembers(context.Background(), cfg)
	if err != nil || len(members) != 1 || members[0].ID != subB || members[0].account.Locations[0] != "eastus" {
		t.Errorf("azureMembers() = %+v, %v, want only %s with the settings of its entry", members, err, subB)
	}
}

func TestLimitAzureToPlan(t *testing.T) {
	plan := &types.Plan{Changes: []types.TagChange{
		{Resource: types.Resource{Provider: providerAzure, Account: subA}},
		{Resource: types.Resource{Provider: providerAzure, Account: subB}},
		{Resource: types.Resource{Provider: providerAzure, Account: subB}},
		{Resource: types.Resource{Provider: providerAWS, Account: "111111111111"}},
	}}
	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{Subscription: subA}, {Auth: config.AzureAuthCLI}}}}
	limitAzureToPlan(cfg, plan)
	if len(cfg.Clouds.Azure) != 2 || cfg.Clouds.Azure[1].Subscription != subB || cfg.Clouds.Azure[1].Auth != config.AzureAuthCLI {
		t.Errorf("clouds.azure = %+v, want %s named and %s from the plan with the entry's auth", cfg.Clouds.Azure, subA, subB)
	}

	cfg = &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{}}}}
	limitAzureToPlan(cfg, &types.Plan{})
	if len(cfg.Clouds.Azure) != 0 {
		t.Errorf("clouds.azure = %+v, want nothing to connect to", cfg.Clouds.Azure)
	}
}

func TestLimitAzureToPlan_DropsSubscriptionsTheRunDoesNotScan(t *testing.T) {
	plan := &types.Plan{Changes: []types.TagChange{
		{Resource: types.Resource{Provider: providerAzure, Account: "not-a-guid/../x"}},
		{Resource: types.Resource{Provider: providerAzure, Account: subA}},
		{Resource: types.Resource{Provider: providerAzure, Account: subB}},
	}}

	t.Setenv("AZURE_SUBSCRIPTION_ID", "")
	cfg := &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{}}}}
	limitAzureToPlan(cfg, plan)
	if len(cfg.Clouds.Azure) != 2 || cfg.Clouds.Azure[0].Subscription != subA || cfg.Clouds.Azure[1].Subscription != subB {
		t.Errorf("clouds.azure = %+v, want the two GUIDs only", cfg.Clouds.Azure)
	}

	t.Setenv("AZURE_SUBSCRIPTION_ID", subB)
	cfg = &config.Config{Clouds: config.CloudsConfig{Azure: []config.AzureAccount{{}}}}
	limitAzureToPlan(cfg, plan)
	if len(cfg.Clouds.Azure) != 1 || cfg.Clouds.Azure[0].Subscription != subB {
		t.Errorf("clouds.azure = %+v, want only AZURE_SUBSCRIPTION_ID", cfg.Clouds.Azure)
	}
}

func TestAuthWhoami_AzureDiscoveryFailure(t *testing.T) {
	useAzureSubscriptions(t, nil, errors.New("no login"))
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  azure:\n    - auth: az_cli\n"+demoPolicy)

	run := execute(t, "auth", "whoami", "--config", cfg)

	if ExitCode(run.err) != exitError || !strings.Contains(run.stdout+run.stderr, "no login") {
		t.Errorf("auth whoami = %v\n%s\n%s, want exit 2 naming the failure", run.err, run.stdout, run.stderr)
	}
}

func TestAuthCheck_Azure(t *testing.T) {
	original := newAzureProvider
	newAzureProvider = func(_ context.Context, account config.AzureAccount) (provider.Provider, error) {
		target := provider.Target{Provider: providerAzure, Account: account.Subscription, Identity: "app 1234", Via: "service principal (environment)"}
		return checkedProvider{describedProvider: describedProvider{target: target}, report: provider.AccessReport{
			Checked: 5, Denied: []string{"Microsoft.Resources/tags/write"}, Impact: []string{"apply fails for: every resource"},
		}}, nil
	}
	t.Cleanup(func() { newAzureProvider = original })
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "--apply", "--subscription-id", subA, "--sp-env-auth")

	if ExitCode(run.err) != exitGateFailed {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitGateFailed)
	}
	for _, want := range []string{"azure " + subA, "app 1234 via service principal (environment)", "4/5 allowed", "Microsoft.Resources/tags/write", "apply fails for: every resource"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, run.stdout)
		}
	}
}

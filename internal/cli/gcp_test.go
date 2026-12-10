package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

const everyProvider = "clouds:\n  aws:\n    - profile: prod\n  gcp:\n    - project: my-project\n      regions: [europe-west1]\n  kubernetes:\n    - name: cluster\n" + demoPolicy

func TestScanGCP_IgnoresTheOtherProviders(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", everyProvider)

	run := execute(t, "scan", "gcp", "--config", cfg, "--no-files")

	if run.err != nil {
		t.Fatalf("scan gcp error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.GCP) != 1 || got.Clouds.GCP[0].Project != "my-project" || len(got.Clouds.AWS) != 0 || len(got.Clouds.Kubernetes) != 0 {
		t.Errorf("clouds = %+v, want the GCP project only", got.Clouds)
	}
}

func TestScanGCP_DefaultProject(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	if run := execute(t, "scan", "google", "--config", cfg, "--no-files"); run.err != nil {
		t.Fatalf("scan google error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.GCP) != 1 || got.Clouds.GCP[0].Project != "" {
		t.Errorf("clouds.gcp = %+v, want one entry for the default credentials", got.Clouds.GCP)
	}
}

func TestScanAWSAndK8s_IgnoreTheProjects(t *testing.T) {
	for _, sub := range []string{"aws", "k8s"} {
		got := captureScanConfig(t)
		cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", everyProvider)
		if run := execute(t, "scan", sub, "--config", cfg, "--no-files"); run.err != nil {
			t.Fatalf("scan %s error = %v", sub, run.err)
		}
		if len(got.Clouds.GCP) != 0 {
			t.Errorf("scan %s kept clouds.gcp = %+v", sub, got.Clouds.GCP)
		}
	}
}

func TestInitProviders_GCP(t *testing.T) {
	var seen []config.GCPAccount
	original := newGCPProvider
	newGCPProvider = func(_ context.Context, project config.GCPAccount) (provider.Provider, error) {
		seen = append(seen, project)
		if project.Project == "broken" {
			return nil, errors.New("no credentials")
		}
		return describedProvider{target: provider.Target{Provider: providerGCP, Account: project.Project}}, nil
	}
	t.Cleanup(func() { newGCPProvider = original })

	cfg := &config.Config{Clouds: config.CloudsConfig{GCP: []config.GCPAccount{{Project: "a-project"}, {Project: "b-project"}}}}
	providers, err := initProviders(context.Background(), cfg, nil)
	if err != nil || len(providers) != 2 || len(seen) != 2 {
		t.Fatalf("initProviders() = %d providers, %v", len(providers), err)
	}

	cfg.Clouds.GCP = []config.GCPAccount{{Project: "broken"}}
	if _, err = initProviders(context.Background(), cfg, nil); err == nil || !strings.Contains(err.Error(), "project 'broken'") {
		t.Errorf("initProviders() error = %v", err)
	}
	if !hasConfiguredProviders(cfg) {
		t.Error("a GCP project alone is a configured provider")
	}
}

func TestApplyGCP_SkipsTheOtherProviders(t *testing.T) {
	var applied []string
	original := newGCPProvider
	newGCPProvider = func(_ context.Context, project config.GCPAccount) (provider.Provider, error) {
		return recordingProvider{name: providerGCP, account: project.Project, applied: &applied}, nil
	}
	t.Cleanup(func() { newGCPProvider = original })

	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  gcp:\n    - project: my-project\n"+demoPolicy)
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: types.Resource{ID: "//compute.googleapis.com/projects/my-project/zones/z/instances/web-1", Type: "google_compute_instance", Provider: providerGCP, Account: "my-project"}, Tag: "owner", Action: types.ActionAdd, NewValue: "web"},
		{Resource: types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "111111111111"}, Tag: "owner", Action: types.ActionAdd, NewValue: "x"},
	})

	run := execute(t, "apply", "gcp", "--config", cfg, "--plan", plan, "--auto-approve")

	if run.err != nil {
		t.Fatalf("apply gcp error = %v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	if len(applied) != 1 || applied[0] != "//compute.googleapis.com/projects/my-project/zones/z/instances/web-1" {
		t.Errorf("applied = %v, want the GCP change only", applied)
	}
	if !strings.Contains(run.stderr, "Skipping 1 change(s) for providers other than gcp") {
		t.Errorf("stderr lacks the skipped count:\n%s", run.stderr)
	}
}

// recordingProvider records the resources it tags.
type recordingProvider struct {
	name, account string
	applied       *[]string
}

func (p recordingProvider) Name() string      { return p.name }
func (p recordingProvider) AccountID() string { return p.account }
func (p recordingProvider) ListResources(context.Context) ([]types.Resource, error) {
	return nil, nil
}
func (p recordingProvider) ApplyTags(_ context.Context, id string, _ map[string]string) error {
	*p.applied = append(*p.applied, id)
	return nil
}
func (p recordingProvider) Target() provider.Target {
	return provider.Target{Provider: p.name, Account: p.account, Identity: "tagctl@p.iam.gserviceaccount.com", Via: "gcloud adc"}
}

func TestApplyGCPFlags(t *testing.T) {
	const sa = "tagctl@my-project.iam.gserviceaccount.com"
	t.Run("projects from flags", func(t *testing.T) {
		cfg := &config.Config{}
		err := applyGCPFlags(cfg, gcpFlags{projects: []string{"a-project", "b-project"}, impersonate: sa, regions: []string{"europe-west1"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.GCP) != 2 || cfg.Clouds.GCP[1].Project != "b-project" || cfg.Clouds.GCP[1].ImpersonateServiceAccount != sa || cfg.Clouds.GCP[0].Regions[0] != "europe-west1" {
			t.Errorf("clouds.gcp = %+v", cfg.Clouds.GCP)
		}
	})

	t.Run("projects inherit the only entry", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{GCP: []config.GCPAccount{{Project: "old-project", Regions: []string{"us-central1"}, ImpersonateServiceAccount: sa}}}}
		if err := applyGCPFlags(cfg, gcpFlags{projects: []string{"new-project"}}); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.GCP) != 1 || cfg.Clouds.GCP[0].Project != "new-project" || cfg.Clouds.GCP[0].Regions[0] != "us-central1" || cfg.Clouds.GCP[0].ImpersonateServiceAccount != sa {
			t.Errorf("clouds.gcp = %+v", cfg.Clouds.GCP)
		}
	})

	t.Run("identity flags apply to every project", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{GCP: []config.GCPAccount{{Project: "a-project"}, {Project: "b-project"}}}}
		if err := applyGCPFlags(cfg, gcpFlags{credentialsFile: "/keys/k.json"}); err != nil {
			t.Fatal(err)
		}
		for _, entry := range cfg.Clouds.GCP {
			if entry.CredentialsFile != "/keys/k.json" {
				t.Errorf("entry = %+v", entry)
			}
		}
	})

	t.Run("identity flags alone describe the default project", func(t *testing.T) {
		cfg := &config.Config{}
		if err := applyGCPFlags(cfg, gcpFlags{impersonate: sa}); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.GCP) != 1 || cfg.Clouds.GCP[0].Project != "" || cfg.Clouds.GCP[0].ImpersonateServiceAccount != sa {
			t.Errorf("clouds.gcp = %+v", cfg.Clouds.GCP)
		}
	})

	t.Run("nothing set", func(t *testing.T) {
		cfg := &config.Config{}
		if err := applyGCPFlags(cfg, gcpFlags{}); err != nil || len(cfg.Clouds.GCP) != 0 {
			t.Errorf("applyGCPFlags() = %v, %+v", err, cfg.Clouds.GCP)
		}
	})

	for name, tt := range map[string]struct {
		cfg     *config.Config
		flags   gcpFlags
		wantErr string
	}{
		"projects with several entries": {&config.Config{Clouds: config.CloudsConfig{GCP: []config.GCPAccount{{Project: "a-project"}, {Project: "b-project"}}}}, gcpFlags{projects: []string{"c-project"}}, "configures 2"},
		"bad project":                   {&config.Config{}, gcpFlags{projects: []string{"Bad_Project"}}, "invalid project id"},
		"bad service account":           {&config.Config{}, gcpFlags{impersonate: "someone@example.com"}, "invalid impersonate_service_account"},
		"zone as region":                {&config.Config{}, gcpFlags{regions: []string{"europe-west1-b"}}, "not a zone"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := applyGCPFlags(tt.cfg, tt.flags); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("applyGCPFlags() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestScanGCP_Flags(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", everyProvider)

	run := execute(t, "scan", "gcp", "--config", cfg, "--no-files", "--project-id", "a-project,b-project",
		"--region", "us-central1", "--impersonate-service-account", "tagctl@a-project.iam.gserviceaccount.com")

	if run.err != nil {
		t.Fatalf("scan gcp error = %v\n%s", run.err, run.stderr)
	}
	if len(got.Clouds.GCP) != 2 || got.Clouds.GCP[0].Project != "a-project" || got.Clouds.GCP[0].Regions[0] != "us-central1" ||
		got.Clouds.GCP[1].ImpersonateServiceAccount != "tagctl@a-project.iam.gserviceaccount.com" {
		t.Errorf("clouds.gcp = %+v", got.Clouds.GCP)
	}
}

func TestBareScan_RegionDoesNotReachGCP(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", everyProvider)
	if run := execute(t, "scan", "--config", cfg, "--no-files", "--region", "eu-west-1"); run.err != nil {
		t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
	}
	if got.Clouds.GCP[0].Regions[0] != "europe-west1" {
		t.Errorf("an AWS --region reached clouds.gcp: %+v", got.Clouds.GCP)
	}
}

func TestAuthCheck_GCP(t *testing.T) {
	original := newGCPProvider
	newGCPProvider = func(_ context.Context, project config.GCPAccount) (provider.Provider, error) {
		target := provider.Target{Provider: providerGCP, Account: project.Project, Identity: project.ImpersonateServiceAccount, Via: "gcloud adc + impersonation"}
		return checkedProvider{describedProvider: describedProvider{target: target}, report: provider.AccessReport{
			Checked: 3, Denied: []string{"storage.buckets.list"}, Impact: []string{"scan skips: google_storage_bucket"},
		}}, nil
	}
	t.Cleanup(func() { newGCPProvider = original })
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "--project-id", "my-project", "--impersonate-service-account", "tagctl@my-project.iam.gserviceaccount.com")

	if ExitCode(run.err) != exitGateFailed {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitGateFailed)
	}
	for _, want := range []string{"gcp my-project", "tagctl@my-project.iam.gserviceaccount.com via gcloud adc + impersonation", "2/3 allowed", "storage.buckets.list", "scan skips: google_storage_bucket"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, run.stdout)
		}
	}
}

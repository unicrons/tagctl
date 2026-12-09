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
		{Resource: types.Resource{ID: "zones/z/instances/web-1", Type: "google_compute_instance", Provider: providerGCP, Account: "my-project"}, Tag: "owner", Action: types.ActionAdd, NewValue: "web"},
		{Resource: types.Resource{ID: "i-1", Type: "aws_instance", Provider: providerAWS, Account: "111111111111"}, Tag: "owner", Action: types.ActionAdd, NewValue: "x"},
	})

	run := execute(t, "apply", "gcp", "--config", cfg, "--plan", plan, "--auto-approve")

	if run.err != nil {
		t.Fatalf("apply gcp error = %v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	if len(applied) != 1 || applied[0] != "zones/z/instances/web-1" {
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

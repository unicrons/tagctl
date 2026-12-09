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
	"github.com/unicrons/tagctl/internal/provider/gcp"
	"github.com/unicrons/tagctl/internal/types"
)

// useGCPOrganization serves the given projects from discovery and records
// the projects tagctl connects to; projects in broken fail to connect.
func useGCPOrganization(t *testing.T, ids []string, broken map[string]bool) (*config.GCPOrganization, *[]config.GCPAccount) {
	t.Helper()
	discovered := &config.GCPOrganization{}
	var connected []config.GCPAccount
	var mu sync.Mutex
	originalDiscover, originalGCP := discoverGCPProjects, newGCPProvider
	discoverGCPProjects = func(_ context.Context, org config.GCPOrganization) ([]gcp.DiscoveredProject, error) {
		*discovered = org
		var out []gcp.DiscoveredProject
		for _, id := range ids {
			if (len(org.Projects) == 0 || slices.Contains(org.Projects, id)) && !slices.Contains(org.ExcludeProjects, id) {
				out = append(out, gcp.DiscoveredProject{ID: id, Name: "Project " + id})
			}
		}
		return out, nil
	}
	newGCPProvider = func(_ context.Context, project config.GCPAccount) (provider.Provider, error) {
		mu.Lock()
		connected = append(connected, project)
		mu.Unlock()
		if broken[project.Project] {
			return nil, errors.New("googleapi: Error 403: Compute Engine API has not been used in project")
		}
		target := provider.Target{Provider: providerGCP, Account: project.Project, Identity: "tagctl-scan@ops.iam.gserviceaccount.com", Via: "gcloud adc + impersonation"}
		return checkedProvider{describedProvider: describedProvider{target: target}, report: provider.AccessReport{Checked: 1}}, nil
	}
	t.Cleanup(func() { discoverGCPProjects, newGCPProvider = originalDiscover, originalGCP })
	return discovered, &connected
}

func connectedProjects(accounts []config.GCPAccount) []string {
	var ids []string
	for _, a := range accounts {
		ids = append(ids, a.Project)
	}
	slices.Sort(ids)
	return ids
}

func TestApplyGCPOrganizationFlags(t *testing.T) {
	const sa = "tagctl-scan@ops-project.iam.gserviceaccount.com"
	t.Run("flags create the organization", func(t *testing.T) {
		cfg := &config.Config{}
		taken, err := applyGCPOrganizationFlags(cfg,
			gcpOrganizationFlags{organizationID: "123", excludeFolders: []string{"55"}, excludeProjects: []string{"sandbox-project"}},
			gcpFlags{impersonate: sa, regions: []string{"europe-west1"}, projects: []string{"prod-project"}})
		if err != nil || !taken {
			t.Fatalf("applyGCPOrganizationFlags() = %v, %v", taken, err)
		}
		org := cfg.Clouds.GCPOrganization
		if org.Parent() != "organizations/123" || org.ImpersonateServiceAccount != sa || org.Regions[0] != "europe-west1" ||
			!slices.Equal(org.Projects, []string{"prod-project"}) || org.ExcludeFolders[0] != "55" || org.ExcludeProjects[0] != "sandbox-project" {
			t.Errorf("organization = %+v", org)
		}
		if len(cfg.Clouds.GCP) != 0 {
			t.Errorf("--project-id created entries: %+v", cfg.Clouds.GCP)
		}
	})

	t.Run("a folder flag replaces the configured parent", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{GCPOrganization: &config.GCPOrganization{OrganizationID: "123"}}}
		if _, err := applyGCPOrganizationFlags(cfg, gcpOrganizationFlags{folderID: "456"}, gcpFlags{}); err != nil {
			t.Fatal(err)
		}
		if cfg.Clouds.GCPOrganization.Parent() != "folders/456" {
			t.Errorf("parent = %s", cfg.Clouds.GCPOrganization.Parent())
		}
	})

	t.Run("no organization", func(t *testing.T) {
		taken, err := applyGCPOrganizationFlags(&config.Config{}, gcpOrganizationFlags{}, gcpFlags{projects: []string{"a-project"}})
		if err != nil || taken {
			t.Errorf("applyGCPOrganizationFlags() = %v, %v, want the flags left to clouds.gcp", taken, err)
		}
	})

	t.Run("exclusions without an organization", func(t *testing.T) {
		_, err := applyGCPOrganizationFlags(&config.Config{}, gcpOrganizationFlags{excludeProjects: []string{"a-project"}}, gcpFlags{})
		if err == nil || !strings.Contains(err.Error(), "need an organization or folder") {
			t.Errorf("error = %v", err)
		}
	})
}

func TestScanGCP_Organization(t *testing.T) {
	discovered, connected := useGCPOrganization(t, []string{"prod-api", "prod-web", "sandbox-1", "listed-project"}, map[string]bool{"sandbox-1": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml",
		"clouds:\n  gcp:\n    - project: listed-project\n      regions: [us-central1]\n"+demoPolicy)

	run := execute(t, "scan", "gcp", "--config", cfg, "--no-files", "--organization-id", "123",
		"--exclude-project", "prod-web", "--impersonate-service-account", "tagctl-scan@ops-project.iam.gserviceaccount.com",
		"--region", "europe-west1", "--allow-partial")

	if run.err != nil {
		t.Fatalf("scan gcp error = %v\n%s", run.err, run.stderr)
	}
	if discovered.Parent() != "organizations/123" || discovered.ImpersonateServiceAccount == "" {
		t.Errorf("discovered with %+v", discovered)
	}
	if got := connectedProjects(*connected); !slices.Equal(got, []string{"listed-project", "prod-api", "sandbox-1"}) {
		t.Errorf("connected %v, want the configured project once, the excluded one left out", got)
	}
	for _, acc := range *connected {
		switch acc.Project {
		case "listed-project":
			if acc.Regions[0] != "us-central1" || acc.ImpersonateServiceAccount != "" {
				t.Errorf("the configured entry must keep its own settings: %+v", acc)
			}
		default:
			if acc.Regions[0] != "europe-west1" || acc.ImpersonateServiceAccount != "tagctl-scan@ops-project.iam.gserviceaccount.com" {
				t.Errorf("discovered project %+v, want the organization's settings", acc)
			}
		}
	}
	if !strings.Contains(run.stderr, "accepting a partial scan") {
		t.Errorf("an unreachable project must make the scan partial:\n%s", run.stderr)
	}
}

func TestScanGCP_UnreachableProjectFailsWithoutAllowPartial(t *testing.T) {
	useGCPOrganization(t, []string{"prod-api", "sandbox-1"}, map[string]bool{"sandbox-1": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  gcp_organization:\n    folder_id: \"456\"\n"+demoPolicy)

	run := execute(t, "scan", "gcp", "--config", cfg, "--no-files")

	if run.err == nil || !strings.Contains(run.err.Error(), "account sandbox-1") || !strings.Contains(run.err.Error(), "Compute Engine API") {
		t.Errorf("scan error = %v, want the partial scan naming the project", run.err)
	}
}

func TestApplyGCP_OrganizationConnectsToThePlanProjectsOnly(t *testing.T) {
	_, connected := useGCPOrganization(t, []string{"prod-api", "prod-web", "sandbox-1"}, nil)
	dir := t.TempDir()
	cfg := writeFixture(t, dir, "tagctl.yaml", "clouds:\n  gcp_organization:\n    organization_id: \"123\"\n"+demoPolicy)
	plan := writePlan(t, dir, "plan.json", []types.TagChange{
		{Resource: types.Resource{ID: "//compute.googleapis.com/projects/prod-web/zones/z/instances/web-1", Type: "google_compute_instance", Provider: providerGCP, Account: "prod-web"}, Tag: "owner", Action: types.ActionAdd, NewValue: "web"},
	})

	run := execute(t, "apply", "gcp", "--config", cfg, "--plan", plan, "--auto-approve")

	if run.err != nil {
		t.Fatalf("apply error = %v\n%s\n%s", run.err, run.stdout, run.stderr)
	}
	if got := connectedProjects(*connected); !slices.Equal(got, []string{"prod-web"}) {
		t.Errorf("connected %v, want only the plan's project", got)
	}
}

func TestLimitGCPOrganizationToPlan(t *testing.T) {
	plan := &types.Plan{Changes: []types.TagChange{
		{Resource: types.Resource{Provider: providerGCP, Account: "a-project"}},
		{Resource: types.Resource{Provider: providerAWS, Account: "111111111111"}},
	}}
	cfg := &config.Config{Clouds: config.CloudsConfig{GCPOrganization: &config.GCPOrganization{OrganizationID: "1"}}}
	limitGCPOrganizationToPlan(cfg, plan)
	if !slices.Equal(cfg.Clouds.GCPOrganization.Projects, []string{"a-project"}) {
		t.Errorf("projects = %v", cfg.Clouds.GCPOrganization.Projects)
	}
	cfg = &config.Config{Clouds: config.CloudsConfig{GCPOrganization: &config.GCPOrganization{OrganizationID: "1"}}}
	limitGCPOrganizationToPlan(cfg, &types.Plan{})
	if cfg.Clouds.GCPOrganization != nil {
		t.Error("a plan without GCP changes must skip discovery")
	}
}

func TestAuthCheck_GCPOrganizationReportsEveryProject(t *testing.T) {
	useGCPOrganization(t, []string{"prod-api", "sandbox-1"}, map[string]bool{"sandbox-1": true})
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)

	run := execute(t, "auth", "check", "--config", cfg, "--folder-id", "456")

	if ExitCode(run.err) != exitError {
		t.Errorf("exit code = %d (err %v), want %d", ExitCode(run.err), run.err, exitError)
	}
	if !strings.Contains(run.stdout, "gcp prod-api") || !strings.Contains(run.stdout, "gcp sandbox-1 (Project sandbox-1)") || !strings.Contains(run.stdout, "Error 403") {
		t.Errorf("want both projects, the failing one with its error:\n%s", run.stdout)
	}
}

func TestScanAWS_IgnoresTheGCPOrganization(t *testing.T) {
	got := captureScanConfig(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws:\n    - profile: prod\n  gcp_organization:\n    organization_id: \"1\"\n"+demoPolicy)
	if run := execute(t, "scan", "aws", "--config", cfg, "--no-files"); run.err != nil || got.Clouds.GCPOrganization != nil {
		t.Errorf("scan aws = %v, gcp_organization = %+v", run.err, got.Clouds.GCPOrganization)
	}
}

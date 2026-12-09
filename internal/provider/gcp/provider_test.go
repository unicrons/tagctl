package gcp

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

// fakeCompute serves instances from memory and records label writes.
type fakeCompute struct {
	mu          sync.Mutex
	instances   []instance
	unreachable []string
	listErr     error
	setErr      error
	sets        []labelWrite
}

type labelWrite struct {
	zone, name, fingerprint string
	labels                  map[string]string
}

func (f *fakeCompute) ListInstances(_ context.Context, _ string, each func(instance)) ([]string, error) {
	for _, inst := range f.instances {
		each(inst)
	}
	return f.unreachable, f.listErr
}

func (f *fakeCompute) GetInstance(_ context.Context, _, zone, name string) (instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inst := range f.instances {
		if inst.Zone == zone && inst.Name == name {
			inst.Labels = maps.Clone(inst.Labels)
			return inst, nil
		}
	}
	return instance{}, errors.New("googleapi: Error 404: not found")
}

func (f *fakeCompute) SetInstanceLabels(_ context.Context, _, zone, name string, labels map[string]string, fingerprint string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, labelWrite{zone: zone, name: name, fingerprint: fingerprint, labels: labels})
	return nil
}

func testCompute() *fakeCompute {
	return &fakeCompute{instances: []instance{
		{Name: "web-1", Zone: "europe-west1-b", Labels: map[string]string{"owner": "web", "env": "prod"}, Fingerprint: "fp1", Created: "2026-01-02T03:04:05.000-07:00"},
		{Name: "batch-1", Zone: "us-central1-a", Fingerprint: "fp2"},
	}}
}

func TestListResources(t *testing.T) {
	p := NewWithClients("my-project", nil, testCompute())

	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d resources, want 2", len(got))
	}
	web := got[0]
	if web.ID != "zones/europe-west1-b/instances/web-1" || web.Name != "web-1" || web.Type != "google_compute_instance" ||
		web.Region != "europe-west1-b" || web.Account != "my-project" || web.Provider != "gcp" || web.Tags["owner"] != "web" {
		t.Errorf("resource = %+v", web)
	}
	if web.CreatedAt == nil || web.CreatedAt.Year() != 2026 {
		t.Errorf("CreatedAt = %v", web.CreatedAt)
	}
	if got[1].Tags == nil {
		t.Error("an instance without labels must have an empty tag map, not nil")
	}
}

func TestListResources_Regions(t *testing.T) {
	p := NewWithClients("my-project", []string{"us-central1"}, testCompute())
	got, err := p.ListResources(context.Background())
	if err != nil || len(got) != 1 || got[0].Name != "batch-1" {
		t.Errorf("ListResources() = %+v, %v, want only the us-central1 instance", got, err)
	}
}

func TestListResources_Partial(t *testing.T) {
	fake := testCompute()
	fake.unreachable = []string{"zones/us-east1-b", "zones/asia-east1-a"}
	got, err := NewWithClients("my-project", nil, fake).ListResources(context.Background())
	if len(got) != 2 {
		t.Errorf("the readable zones must still be returned, got %d", len(got))
	}
	if err == nil || !strings.Contains(err.Error(), "zones not read: zones/asia-east1-a, zones/us-east1-b") {
		t.Errorf("error = %v", err)
	}

	fake.listErr = errors.New("googleapi: Error 403: Compute Engine API has not been used in project")
	if _, err = NewWithClients("my-project", nil, fake).ListResources(context.Background()); err == nil || !strings.Contains(err.Error(), "Error 403") {
		t.Errorf("error = %v", err)
	}
}

func TestTagResource_MergesWithTheFingerprint(t *testing.T) {
	fake := testCompute()
	p := NewWithClients("my-project", nil, fake)
	r := listWeb(t, p)

	if err := p.TagResource(context.Background(), r, map[string]string{"env": "staging", "team": "a"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.sets) != 1 {
		t.Fatalf("writes = %+v", fake.sets)
	}
	w := fake.sets[0]
	want := map[string]string{"owner": "web", "env": "staging", "team": "a"}
	if w.zone != "europe-west1-b" || w.name != "web-1" || w.fingerprint != "fp1" || !maps.Equal(w.labels, want) {
		t.Errorf("write = %+v, want labels %v with fingerprint fp1", w, want)
	}
}

func TestTagResource_NoChangeWritesNothing(t *testing.T) {
	fake := testCompute()
	p := NewWithClients("my-project", nil, fake)
	if err := p.TagResource(context.Background(), listWeb(t, p), map[string]string{"env": "prod"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.sets) != 0 {
		t.Errorf("writes = %+v, want none", fake.sets)
	}
}

func TestTagResource_InvalidLabelsWriteNothing(t *testing.T) {
	fake := testCompute()
	p := NewWithClients("my-project", nil, fake)
	err := p.TagResource(context.Background(), listWeb(t, p), map[string]string{"owner": "me@example.com"})
	if err == nil || !strings.Contains(err.Error(), `value "me@example.com"`) || len(fake.sets) != 0 {
		t.Errorf("TagResource() = %v, writes %+v", err, fake.sets)
	}
}

func TestRemoveTags(t *testing.T) {
	fake := testCompute()
	p := NewWithClients("my-project", nil, fake)
	if err := p.RemoveTags(context.Background(), listWeb(t, p), []string{"env", "missing"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.sets) != 1 || !maps.Equal(fake.sets[0].labels, map[string]string{"owner": "web"}) {
		t.Errorf("writes = %+v", fake.sets)
	}
}

func TestApplyTags_ByID(t *testing.T) {
	fake := testCompute()
	p := NewWithClients("my-project", nil, fake)
	if err := p.ApplyTags(context.Background(), "zones/us-central1-a/instances/batch-1", map[string]string{"owner": "batch"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.sets) != 1 || fake.sets[0].name != "batch-1" || fake.sets[0].labels["owner"] != "batch" {
		t.Errorf("writes = %+v", fake.sets)
	}
	if err := p.ApplyTags(context.Background(), "web-1", map[string]string{"a": "b"}); err == nil || !strings.Contains(err.Error(), "invalid instance id") {
		t.Errorf("ApplyTags(bad id) = %v", err)
	}
}

func TestUpdateLabels_Errors(t *testing.T) {
	fake := testCompute()
	fake.setErr = errors.New("googleapi: Error 412: Labels fingerprint either invalid or resource labels have changed")
	p := NewWithClients("my-project", nil, fake)
	r := listWeb(t, p)

	if err := p.TagResource(context.Background(), r, map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "Error 412") {
		t.Errorf("stale fingerprint: %v", err)
	}
	r.Type = "google_storage_bucket"
	if err := p.TagResource(context.Background(), r, map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "cannot be labelled") {
		t.Errorf("unsupported type: %v", err)
	}
	gone := r
	gone.Type, gone.ID = ResourceTypeInstance, "zones/europe-west1-b/instances/gone"
	if err := p.TagResource(context.Background(), gone, map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing instance: %v", err)
	}
}

func TestTarget(t *testing.T) {
	p := NewWithClients("my-project", []string{"europe-west1"}, testCompute())
	p.identity, p.via = "scan@my-project.iam.gserviceaccount.com", "service account key"
	got := p.Target()
	if got.Provider != "gcp" || got.Account != "my-project" || got.Identity != p.identity || got.Via != p.via ||
		got.Scope[0] != "europe-west1" || got.ScopeKind != "regions" {
		t.Errorf("Target() = %+v", got)
	}
	if p.Name() != "gcp" || p.AccountID() != "my-project" {
		t.Errorf("Name/AccountID = %s/%s", p.Name(), p.AccountID())
	}
}

func TestZoneRegion(t *testing.T) {
	for zone, want := range map[string]string{"europe-west1-b": "europe-west1", "us-central1-a": "us-central1", "odd": "odd"} {
		if got := zoneRegion(zone); got != want {
			t.Errorf("zoneRegion(%q) = %q, want %q", zone, got, want)
		}
	}
}

// listWeb lists the provider's resources and returns the web-1 instance.
func listWeb(t *testing.T, p *Provider) types.Resource {
	t.Helper()
	resources, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range resources {
		if r.Name == "web-1" {
			return r
		}
	}
	t.Fatal("no resource web-1")
	return types.Resource{}
}

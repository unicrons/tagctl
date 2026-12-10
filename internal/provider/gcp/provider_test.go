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

// fakeCompute serves Compute Engine resources from memory and records writes.
type fakeCompute struct {
	mu          sync.Mutex
	items       []labeled
	unreachable map[string][]string
	listErr     map[string]error
	setErr      error
	sets        []computeWrite
}

type computeWrite struct {
	ref         computeRef
	fingerprint string
	labels      map[string]string
}

func (f *fakeCompute) List(_ context.Context, _, kind string, each func(labeled)) ([]string, error) {
	for _, item := range f.items {
		if item.Ref.Kind == kind {
			each(item)
		}
	}
	return f.unreachable[kind], f.listErr[kind]
}

func (f *fakeCompute) Get(_ context.Context, _ string, ref computeRef) (labeled, error) {
	for _, item := range f.items {
		if item.Ref == ref {
			item.Labels = maps.Clone(item.Labels)
			return item, nil
		}
	}
	return labeled{}, errors.New("googleapi: Error 404: not found")
}

func (f *fakeCompute) SetLabels(_ context.Context, _ string, ref computeRef, labels map[string]string, fingerprint string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, computeWrite{ref: ref, fingerprint: fingerprint, labels: labels})
	return nil
}

// fakeStorage serves buckets from memory and records patches.
type fakeStorage struct {
	buckets  []bucket
	listErr  error
	patchErr error
	patches  []bucketPatch
}

type bucketPatch struct {
	name           string
	set            map[string]string
	remove         []string
	metageneration int64
}

func (f *fakeStorage) ListBuckets(_ context.Context, _ string, each func(bucket)) error {
	for _, b := range f.buckets {
		each(b)
	}
	return f.listErr
}

func (f *fakeStorage) GetBucket(_ context.Context, name string) (bucket, error) {
	for _, b := range f.buckets {
		if b.Name == name {
			b.Labels = maps.Clone(b.Labels)
			return b, nil
		}
	}
	return bucket{}, errors.New("googleapi: Error 404: bucket not found")
}

func (f *fakeStorage) PatchBucketLabels(_ context.Context, name string, set map[string]string, remove []string, metageneration int64) error {
	if f.patchErr != nil {
		return f.patchErr
	}
	f.patches = append(f.patches, bucketPatch{name: name, set: set, remove: remove, metageneration: metageneration})
	return nil
}

var (
	webRef     = computeRef{Scope: scopeZones, Location: "europe-west1-b", Kind: kindInstances, Name: "web-1"}
	batchRef   = computeRef{Scope: scopeZones, Location: "us-central1-a", Kind: kindInstances, Name: "batch-1"}
	dataRef    = computeRef{Scope: scopeZones, Location: "europe-west1-b", Kind: kindDisks, Name: "data-1"}
	replicaRef = computeRef{Scope: scopeRegions, Location: "us-central1", Kind: kindDisks, Name: "replica-1"}
)

func testClients() (*fakeCompute, *fakeStorage) {
	c := &fakeCompute{items: []labeled{
		{Ref: webRef, Labels: map[string]string{"owner": "web", "env": "prod"}, Fingerprint: "fp1", Created: "2026-01-02T03:04:05.000-07:00"},
		{Ref: batchRef, Fingerprint: "fp2"},
		{Ref: dataRef, Labels: map[string]string{"owner": "web"}, Fingerprint: "fp3"},
		{Ref: replicaRef, Fingerprint: "fp4"},
	}}
	s := &fakeStorage{buckets: []bucket{
		{Name: "logs-eu", Location: "europe-west1", Labels: map[string]string{"owner": "ops", "tmp": "1"}, Metageneration: 7, Created: "2025-05-06T07:08:09.123Z"},
		{Name: "assets", Location: "eu"},
	}}
	return c, s
}

func testProvider(regions ...string) (*Provider, *fakeCompute, *fakeStorage) {
	c, s := testClients()
	return NewWithClients("my-project", regions, c, s), c, s
}

func byName(t *testing.T, resources []types.Resource) map[string]types.Resource {
	t.Helper()
	out := map[string]types.Resource{}
	for _, r := range resources {
		out[r.Name] = r
	}
	return out
}

func TestListResources(t *testing.T) {
	p, _, _ := testProvider()

	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byName(t, got)
	if len(resources) != 6 {
		t.Fatalf("got %d resources, want 6: %v", len(resources), got)
	}
	want := map[string][3]string{
		"web-1":     {"google_compute_instance", "//compute.googleapis.com/projects/my-project/zones/europe-west1-b/instances/web-1", "europe-west1-b"},
		"data-1":    {"google_compute_disk", "//compute.googleapis.com/projects/my-project/zones/europe-west1-b/disks/data-1", "europe-west1-b"},
		"replica-1": {"google_compute_disk", "//compute.googleapis.com/projects/my-project/regions/us-central1/disks/replica-1", "us-central1"},
		"logs-eu":   {"google_storage_bucket", "//storage.googleapis.com/logs-eu", "europe-west1"},
		"assets":    {"google_storage_bucket", "//storage.googleapis.com/assets", "eu"},
	}
	for name, w := range want {
		r := resources[name]
		if r.Type != w[0] || r.ID != w[1] || r.Region != w[2] || r.Account != "my-project" || r.Provider != "gcp" {
			t.Errorf("%s = %+v, want type %s id %s region %s", name, r, w[0], w[1], w[2])
		}
	}
	if resources["web-1"].Tags["owner"] != "web" || resources["web-1"].CreatedAt == nil || resources["logs-eu"].CreatedAt == nil {
		t.Errorf("labels or creation time lost: %+v", resources["web-1"])
	}
	if resources["batch-1"].Tags == nil || resources["assets"].Tags == nil {
		t.Error("a resource without labels must have an empty tag map, not nil")
	}
}

func TestListResources_Regions(t *testing.T) {
	p, _, _ := testProvider("us-central1")
	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byName(t, got)
	if len(resources) != 2 || resources["batch-1"].ID == "" || resources["replica-1"].ID == "" {
		t.Errorf("resources = %v, want the us-central1 instance and regional disk only", got)
	}

	p, _, _ = testProvider("europe-west1")
	got, _ = p.ListResources(context.Background())
	resources = byName(t, got)
	if _, ok := resources["logs-eu"]; !ok {
		t.Error("a regional bucket in a listed region must be kept")
	}
	if _, ok := resources["assets"]; ok {
		t.Error("a multi-region bucket matches no region")
	}
}

func TestListResources_PartialKeepsTheRest(t *testing.T) {
	p, c, s := testProvider()
	c.unreachable = map[string][]string{kindInstances: {"zones/us-east1-b", "zones/asia-east1-a"}}
	c.listErr = map[string]error{kindDisks: errors.New("googleapi: Error 403: Compute Engine API has not been used in project")}
	s.listErr = errors.New("googleapi: Error 403: storage.buckets.list denied")

	got, err := p.ListResources(context.Background())

	if len(byName(t, got)) != 6 {
		t.Errorf("what was read must still be returned, got %d", len(got))
	}
	for _, want := range []string{"locations not read: zones/asia-east1-a, zones/us-east1-b", "list_disks", "Compute Engine API has not been used", "list_buckets", "storage.buckets.list denied"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
}

func listed(t *testing.T, p *Provider, name string) types.Resource {
	t.Helper()
	resources, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r, ok := byName(t, resources)[name]
	if !ok {
		t.Fatalf("no resource %q", name)
	}
	return r
}

func TestTagResource_Compute(t *testing.T) {
	for _, tt := range []struct {
		name, fingerprint string
		ref               computeRef
		want              map[string]string
	}{
		{"web-1", "fp1", webRef, map[string]string{"owner": "web", "env": "staging", "team": "a"}},
		{"data-1", "fp3", dataRef, map[string]string{"owner": "web", "env": "staging", "team": "a"}},
		{"replica-1", "fp4", replicaRef, map[string]string{"env": "staging", "team": "a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, c, _ := testProvider()
			if err := p.TagResource(context.Background(), listed(t, p, tt.name), map[string]string{"env": "staging", "team": "a"}); err != nil {
				t.Fatal(err)
			}
			if len(c.sets) != 1 || c.sets[0].ref != tt.ref || c.sets[0].fingerprint != tt.fingerprint || !maps.Equal(c.sets[0].labels, tt.want) {
				t.Errorf("writes = %+v, want %v on %v with %s", c.sets, tt.want, tt.ref, tt.fingerprint)
			}
		})
	}
}

func TestTagResource_Bucket(t *testing.T) {
	p, _, s := testProvider()
	if err := p.TagResource(context.Background(), listed(t, p, "logs-eu"), map[string]string{"owner": "ops", "team": "data"}); err != nil {
		t.Fatal(err)
	}
	if len(s.patches) != 1 {
		t.Fatalf("patches = %+v", s.patches)
	}
	patch := s.patches[0]
	if patch.name != "logs-eu" || patch.metageneration != 7 || !maps.Equal(patch.set, map[string]string{"team": "data"}) || len(patch.remove) != 0 {
		t.Errorf("patch = %+v, want only the changed label, at metageneration 7", patch)
	}
}

func TestRemoveTags(t *testing.T) {
	p, c, s := testProvider()
	if err := p.RemoveTags(context.Background(), listed(t, p, "web-1"), []string{"env", "missing"}); err != nil {
		t.Fatal(err)
	}
	if len(c.sets) != 1 || !maps.Equal(c.sets[0].labels, map[string]string{"owner": "web"}) {
		t.Errorf("compute writes = %+v", c.sets)
	}
	if err := p.RemoveTags(context.Background(), listed(t, p, "logs-eu"), []string{"tmp", "missing"}); err != nil {
		t.Fatal(err)
	}
	if len(s.patches) != 1 || len(s.patches[0].remove) != 1 || s.patches[0].remove[0] != "tmp" || len(s.patches[0].set) != 0 {
		t.Errorf("bucket patches = %+v, want only the existing key deleted", s.patches)
	}
}

func TestTagResource_NoChangeWritesNothing(t *testing.T) {
	p, c, s := testProvider()
	if err := p.TagResource(context.Background(), listed(t, p, "web-1"), map[string]string{"env": "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveTags(context.Background(), listed(t, p, "assets"), []string{"missing"}); err != nil {
		t.Fatal(err)
	}
	if len(c.sets) != 0 || len(s.patches) != 0 {
		t.Errorf("writes = %+v %+v, want none", c.sets, s.patches)
	}
}

func TestTagResource_InvalidLabelsWriteNothing(t *testing.T) {
	p, c, s := testProvider()
	for _, name := range []string{"web-1", "logs-eu"} {
		err := p.TagResource(context.Background(), listed(t, p, name), map[string]string{"owner": "me@example.com"})
		if err == nil || !strings.Contains(err.Error(), `value "me@example.com"`) {
			t.Errorf("%s: TagResource() = %v", name, err)
		}
	}
	if len(c.sets) != 0 || len(s.patches) != 0 {
		t.Errorf("writes = %+v %+v, want none", c.sets, s.patches)
	}
}

func TestApplyTags_ByID(t *testing.T) {
	p, c, s := testProvider()
	for _, id := range []string{"//compute.googleapis.com/projects/my-project/zones/us-central1-a/instances/batch-1", "//compute.googleapis.com/projects/my-project/regions/us-central1/disks/replica-1", "//storage.googleapis.com/assets"} {
		if err := p.ApplyTags(context.Background(), id, map[string]string{"owner": "x"}); err != nil {
			t.Fatalf("ApplyTags(%s) = %v", id, err)
		}
	}
	if len(c.sets) != 2 || c.sets[0].ref != batchRef || c.sets[1].ref != replicaRef || len(s.patches) != 1 || s.patches[0].name != "assets" {
		t.Errorf("writes = %+v %+v", c.sets, s.patches)
	}
	for _, bad := range []string{"web-1", "//compute.googleapis.com/projects/my-project/zones/z/disks", "//storage.googleapis.com/a/b", "zones/z/instances/web-1"} {
		if err := p.ApplyTags(context.Background(), bad, map[string]string{"a": "b"}); err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Errorf("ApplyTags(%q) = %v", bad, err)
		}
	}
}

func TestUpdateLabels_Errors(t *testing.T) {
	p, c, s := testProvider()
	c.setErr = errors.New("googleapi: Error 412: Labels fingerprint either invalid or resource labels have changed")
	s.patchErr = errors.New("googleapi: Error 412: conditionNotMet")

	if err := p.TagResource(context.Background(), listed(t, p, "web-1"), map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "Error 412") {
		t.Errorf("stale fingerprint: %v", err)
	}
	if err := p.TagResource(context.Background(), listed(t, p, "logs-eu"), map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "conditionNotMet") {
		t.Errorf("stale metageneration: %v", err)
	}
	if err := p.TagResource(context.Background(), types.Resource{ID: "x", Type: "google_dns_managed_zone"}, map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "cannot be labelled") {
		t.Errorf("unsupported type: %v", err)
	}
	gone := types.Resource{ID: "//compute.googleapis.com/projects/my-project/zones/europe-west1-b/instances/gone", Type: ResourceTypeInstance}
	if err := p.TagResource(context.Background(), gone, map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing instance: %v", err)
	}
}

func TestTarget(t *testing.T) {
	p, _, _ := testProvider("europe-west1")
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

func TestComputeRef(t *testing.T) {
	if zoneRegion("europe-west1-b") != "europe-west1" || zoneRegion("odd") != "odd" {
		t.Error("zoneRegion")
	}
	if webRef.region() != "europe-west1" || replicaRef.region() != "us-central1" {
		t.Error("computeRef.region")
	}
	got, err := parseComputeRef(computeID("my-project", replicaRef), kindDisks)
	if err != nil || got != replicaRef {
		t.Errorf("parseComputeRef(%s) = %+v, %v", replicaRef, got, err)
	}
	if _, err = parseComputeRef(computeID("my-project", webRef), kindDisks); err == nil {
		t.Error("an instance id is not a disk id")
	}
	if resourceTypeOf("//storage.googleapis.com/a") != ResourceTypeBucket || resourceTypeOf(computeID("p", dataRef)) != ResourceTypeDisk ||
		resourceTypeOf(computeID("p", webRef)) != ResourceTypeInstance || resourceTypeOf("buckets/a") != "" {
		t.Error("resourceTypeOf")
	}
}

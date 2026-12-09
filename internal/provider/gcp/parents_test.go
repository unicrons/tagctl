package gcp

import (
	"context"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func TestListResources_Parents(t *testing.T) {
	const prefix = "//compute.googleapis.com/projects/my-project/"
	p, c, _ := testProvider()
	p.assets = &fakeAssets{results: []asset{
		{Name: "//cloudresourcemanager.googleapis.com/projects/123", AssetType: "cloudresourcemanager.googleapis.com/Project", DisplayName: "my-project", Location: "global"},
		{Name: prefix + "zones/europe-west1-b/instances/web-1", AssetType: "compute.googleapis.com/Instance", Location: "europe-west1-b"},
		{Name: prefix + "zones/europe-west1-b/disks/data-1", AssetType: "compute.googleapis.com/Disk", Location: "europe-west1-b"},
		{Name: prefix + "global/snapshots/snap-1", AssetType: "compute.googleapis.com/Snapshot", Location: "global"},
		{Name: prefix + "global/snapshots/old", AssetType: "compute.googleapis.com/Snapshot", Location: "global"},
		{Name: "//pubsub.googleapis.com/projects/my-project/topics/t", AssetType: "pubsub.googleapis.com/Topic", Location: "global"},
	}}
	c.items = append(c.items,
		labeled{Ref: computeRef{scopeZones, "europe-west1-b", kindDisks, "data-1"},
			Users: []string{"https://www.googleapis.com/compute/v1/projects/my-project/zones/europe-west1-b/instances/web-1"}},
		labeled{Ref: computeRef{scopeGlobal, "global", kindSnapshots, "snap-1"},
			SourceDisk: "https://www.googleapis.com/compute/v1/projects/my-project/zones/europe-west1-b/disks/data-1"},
		labeled{Ref: computeRef{scopeGlobal, "global", kindSnapshots, "old"},
			SourceDisk: "https://www.googleapis.com/compute/v1/projects/my-project/zones/europe-west1-b/disks/deleted"},
	)

	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := byName(t, got)
	project := identity(r["my-project"])
	if len(r["my-project"].Parents) != 0 {
		t.Errorf("the project has parents %v", r["my-project"].Parents)
	}
	if r["t"].Parents[types.RelationProject] != project || r["web-1"].Parents[types.RelationProject] != project {
		t.Errorf("project parents: topic %v, instance %v, want %s", r["t"].Parents, r["web-1"].Parents, project)
	}
	if r["data-1"].Parents[types.RelationAttachedInstance] != identity(r["web-1"]) {
		t.Errorf("disk parents = %v, want the instance %s", r["data-1"].Parents, identity(r["web-1"]))
	}
	if r["snap-1"].Parents[types.RelationSourceVolume] != identity(r["data-1"]) {
		t.Errorf("snapshot parents = %v", r["snap-1"].Parents)
	}
	if _, ok := r["old"].Parents[types.RelationSourceVolume]; ok {
		t.Error("a snapshot of a deleted disk has no source volume parent")
	}
}

func TestListDirect_DiskParents(t *testing.T) {
	p, c, _ := testProvider()
	for i := range c.items {
		if c.items[i].Ref.Name == "data-1" {
			c.items[i].Users = []string{"https://www.googleapis.com/compute/v1/projects/my-project/zones/europe-west1-b/instances/web-1"}
		}
	}
	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := byName(t, got)
	if r["data-1"].Parents[types.RelationAttachedInstance] != identity(r["web-1"]) {
		t.Errorf("disk parents = %v", r["data-1"].Parents)
	}
}

func TestComputeName(t *testing.T) {
	for url, want := range map[string]string{
		"https://www.googleapis.com/compute/v1/projects/p/zones/z/instances/i":     "//compute.googleapis.com/projects/p/zones/z/instances/i",
		"https://compute.googleapis.com/compute/beta/projects/p/regions/r/disks/d": "//compute.googleapis.com/projects/p/regions/r/disks/d",
		"": "", "projects/p/zones/z/instances/i": "",
	} {
		if got := computeName(url); got != want {
			t.Errorf("computeName(%q) = %q, want %q", url, got, want)
		}
	}
}

func identity(r types.Resource) string { return r.Identity() }

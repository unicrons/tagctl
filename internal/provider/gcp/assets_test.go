package gcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	cloudasset "google.golang.org/api/cloudasset/v1"
	"google.golang.org/api/option"
)

// fakeAssets serves search results from memory.
type fakeAssets struct {
	results []asset
	err     error
	types   []string
}

func (f *fakeAssets) Search(_ context.Context, _ string, assetTypes []string, each func(asset)) error {
	f.types = assetTypes
	for _, a := range f.results {
		if slices.Contains(assetTypes, a.AssetType) {
			each(a)
		}
	}
	return f.err
}

func testAssets() *fakeAssets {
	return &fakeAssets{results: []asset{
		{Name: "//compute.googleapis.com/projects/my-project/zones/europe-west1-b/instances/web-1", AssetType: "compute.googleapis.com/Instance",
			DisplayName: "web-1", Location: "europe-west1-b", Labels: map[string]string{"env": "prod"}, Created: "2026-01-02T03:04:05Z"},
		{Name: "//pubsub.googleapis.com/projects/my-project/topics/orders", AssetType: "pubsub.googleapis.com/Topic", Location: "global"},
		{Name: "//container.googleapis.com/projects/my-project/locations/us-central1/clusters/prod", AssetType: "container.googleapis.com/Cluster",
			DisplayName: "prod", Location: "us-central1", Labels: map[string]string{"team": "platform"}},
		{Name: "//cloudsql.googleapis.com/projects/my-project/instances/db", AssetType: "sqladmin.googleapis.com/Instance", Location: "europe-west1"},
		{Name: "//iam.googleapis.com/projects/my-project/serviceAccounts/x", AssetType: "iam.googleapis.com/ServiceAccount", Location: "global"},
	}}
}

func TestListResources_AssetInventory(t *testing.T) {
	assets := testAssets()
	p, c, s := testProvider()
	p.assets = assets

	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byName(t, got)
	want := map[string][2]string{
		"web-1":  {"google_compute_instance", "europe-west1-b"},
		"orders": {"google_pubsub_topic", "global"},
		"prod":   {"google_container_cluster", "us-central1"},
		"db":     {"google_sql_database_instance", "europe-west1"},
	}
	if len(resources) != len(want) {
		t.Fatalf("resources = %v, want %d", got, len(want))
	}
	for name, w := range want {
		r := resources[name]
		if r.Type != w[0] || r.Region != w[1] || r.Account != "my-project" || r.Provider != "gcp" || r.Tags == nil || !strings.HasPrefix(r.ID, "//") {
			t.Errorf("%s = %+v, want type %s region %s", name, r, w[0], w[1])
		}
	}
	if resources["web-1"].CreatedAt == nil || resources["prod"].Tags["team"] != "platform" {
		t.Errorf("labels or creation time lost: %+v", resources)
	}
	if len(assets.types) != len(catalog) {
		t.Errorf("searched %d asset types, want the %d of the catalog", len(assets.types), len(catalog))
	}
	if len(c.sets)+len(s.patches) != 0 {
		t.Error("listing must not write")
	}
}

func TestListResources_AssetInventoryRegions(t *testing.T) {
	p, _, _ := testProvider("europe-west1")
	p.assets = testAssets()
	got, err := p.ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byName(t, got)
	if len(resources) != 2 || resources["web-1"].Name == "" || resources["db"].Name == "" {
		t.Errorf("resources = %v, want the zone and the region of europe-west1 only", got)
	}
}

func TestListResources_FallsBackWhenTheSearchFails(t *testing.T) {
	p, _, _ := testProvider()
	p.assets = &fakeAssets{err: errors.New("googleapi: Error 403: Cloud Asset API has not been used in project 123")}

	got, err := p.ListResources(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Cloud Asset API") || !strings.Contains(err.Error(), "only instances, disks and buckets") {
		t.Errorf("error = %v, want the search error and what was scanned instead", err)
	}
	if len(got) != 6 {
		t.Errorf("got %d resources, want the 6 listed directly", len(got))
	}
}

func TestRestAssets_Search(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/my-project:searchAllResources" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if len(q["assetTypes"]) != 2 || q.Get("readMask") != searchFields || q.Get("pageSize") != "500" {
			t.Errorf("query = %v", q)
		}
		if q.Get("pageToken") == "" {
			_, _ = io.WriteString(w, `{"results":[{"name":"//pubsub.googleapis.com/projects/my-project/topics/a","assetType":"pubsub.googleapis.com/Topic","labels":{"x":"y"}}],"nextPageToken":"t2"}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"name":"//storage.googleapis.com/b","assetType":"storage.googleapis.com/Bucket","location":"eu","createTime":"2026-01-02T03:04:05Z"}]}`)
	}))
	t.Cleanup(server.Close)
	svc, err := cloudasset.NewService(context.Background(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}

	var got []asset
	err = restAssets{svc: svc}.Search(context.Background(), "my-project", []string{"pubsub.googleapis.com/Topic", "storage.googleapis.com/Bucket"}, func(a asset) { got = append(got, a) })
	if err != nil || len(got) != 2 || got[0].Labels["x"] != "y" || got[1].Location != "eu" || got[1].Created == "" {
		t.Errorf("Search() = %+v, %v", got, err)
	}
}

func TestRestAssets_SearchSkipsRefusedTypes(t *testing.T) {
	var calls [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		types := r.URL.Query()["assetTypes"]
		calls = append(calls, types)
		if slices.Contains(types, "retired.googleapis.com/Thing") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":400,"message":"retired.googleapis.com/Thing is not supported"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"name":"//pubsub.googleapis.com/projects/my-project/topics/a","assetType":"pubsub.googleapis.com/Topic"}]}`)
	}))
	t.Cleanup(server.Close)
	svc, err := cloudasset.NewService(context.Background(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	var got []asset
	err = restAssets{svc: svc}.Search(context.Background(), "my-project", []string{"pubsub.googleapis.com/Topic", "retired.googleapis.com/Thing"}, func(a asset) { got = append(got, a) })
	if err != nil || len(got) != 1 || len(calls) != 3 {
		t.Errorf("Search() = %+v, %v after calls %v, want the topic and the refused type left out", got, err, calls)
	}

	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":403,"message":"denied"}}`)
	}))
	t.Cleanup(denied.Close)
	svc, _ = cloudasset.NewService(context.Background(), option.WithEndpoint(denied.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(denied.Client()))
	if err = (restAssets{svc: svc}).Search(context.Background(), "my-project", []string{"a.googleapis.com/A", "b.googleapis.com/B"}, func(asset) {}); err == nil {
		t.Error("a denied search must be an error, not searched type by type")
	}
}

func TestCatalog(t *testing.T) {
	seenAsset, seenType := map[string]bool{}, map[string]bool{}
	for _, k := range catalog {
		if seenAsset[k.AssetType] || seenType[k.Type] {
			t.Errorf("%+v is listed twice", k)
		}
		seenAsset[k.AssetType], seenType[k.Type] = true, true
		if !strings.Contains(k.AssetType, ".googleapis.com/") || !strings.HasPrefix(k.Type, "google_") {
			t.Errorf("%+v: want service.googleapis.com/Type and a google_ Terraform type", k)
		}
		if got, ok := kindOfType(k.Type); !ok || got != k {
			t.Errorf("kindOfType(%s) = %+v", k.Type, got)
		}
	}
	if _, ok := kindOfAsset("iam.googleapis.com/ServiceAccount"); ok {
		t.Error("a type outside the catalog was found")
	}
}

func TestLocationRegion(t *testing.T) {
	for location, want := range map[string]string{"europe-west1-b": "europe-west1", "us-central1": "us-central1", "global": "global", "eu": "eu", "nam4": "nam4"} {
		if got := locationRegion(location); got != want {
			t.Errorf("locationRegion(%s) = %s, want %s", location, got, want)
		}
	}
}

package gcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// computeServer serves the Compute Engine REST calls restCompute makes.
func computeServer(t *testing.T, handler http.HandlerFunc) restCompute {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return restCompute{svc: svc}
}

func TestRestCompute_ListInstancesPages(t *testing.T) {
	c := computeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/projects/p1/aggregated/instances") {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("pageToken") == "" {
			_, _ = io.WriteString(w, `{"items":{"zones/europe-west1-b":{"instances":[{"name":"web-1","zone":"https://www.googleapis.com/compute/v1/projects/p1/zones/europe-west1-b","labels":{"env":"prod"},"labelFingerprint":"fp"}]},"zones/us-east1-b":{"warning":{"code":"NO_RESULTS_ON_PAGE"}}},"nextPageToken":"t2","unreachables":["zones/asia-east1-a"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"items":{"zones/us-central1-a":{"instances":[{"name":"batch-1","zone":"projects/p1/zones/us-central1-a"}]}}}`)
	})

	var got []labeled
	unreachable, err := c.List(context.Background(), "p1", kindInstances, func(l labeled) { got = append(got, l) })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Ref != (computeRef{scopeZones, "europe-west1-b", kindInstances, "web-1"}) || got[0].Labels["env"] != "prod" || got[0].Fingerprint != "fp" || got[1].Ref.Name != "batch-1" {
		t.Errorf("instances = %+v", got)
	}
	if len(unreachable) != 1 || unreachable[0] != "zones/asia-east1-a" {
		t.Errorf("unreachable = %v", unreachable)
	}
}

func TestRestCompute_SetLabelsWaitsForTheOperation(t *testing.T) {
	var body map[string]any
	waits := 0
	c := computeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/zones/z1/instances/web-1/setLabels"):
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = io.WriteString(w, `{"name":"op-1","status":"RUNNING"}`)
		case strings.HasSuffix(r.URL.Path, "/zones/z1/operations/op-1/wait"):
			waits++
			if waits == 1 {
				_, _ = io.WriteString(w, `{"name":"op-1","status":"RUNNING"}`)
				return
			}
			_, _ = io.WriteString(w, `{"name":"op-1","status":"DONE"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})

	if err := c.SetLabels(context.Background(), "p1", computeRef{scopeZones, "z1", kindInstances, "web-1"}, map[string]string{}, "fp"); err != nil {
		t.Fatal(err)
	}
	if waits != 2 {
		t.Errorf("waited %d times, want until DONE", waits)
	}
	if labels, ok := body["labels"]; !ok || len(labels.(map[string]any)) != 0 || body["labelFingerprint"] != "fp" {
		t.Errorf("body = %v, want an explicit empty label map and the fingerprint", body)
	}
}

func TestRestCompute_OperationError(t *testing.T) {
	c := computeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name":"op-1","status":"DONE","error":{"errors":[{"code":"CONDITION_NOT_MET","message":"Labels fingerprint is invalid"}]}}`)
	})
	err := c.SetLabels(context.Background(), "p1", computeRef{scopeZones, "z1", kindInstances, "web-1"}, map[string]string{"a": "b"}, "fp")
	if err == nil || !strings.Contains(err.Error(), "CONDITION_NOT_MET: Labels fingerprint is invalid") {
		t.Errorf("error = %v", err)
	}
}

func TestRestCompute_GetInstance(t *testing.T) {
	c := computeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/projects/p1/zones/z1/instances/web-1") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"name":"web-1","zone":"projects/p1/zones/z1","labels":{"a":"b"},"labelFingerprint":"fp"}`)
	})
	got, err := c.Get(context.Background(), "p1", computeRef{scopeZones, "z1", kindInstances, "web-1"})
	if err != nil || got.Fingerprint != "fp" || got.Labels["a"] != "b" {
		t.Errorf("GetInstance() = %+v, %v", got, err)
	}
	if _, err = c.Get(context.Background(), "p1", computeRef{scopeZones, "z1", kindInstances, "gone"}); err == nil {
		t.Error("a 404 must be an error")
	}
}

func TestRestCompute_Disks(t *testing.T) {
	var setPath, waitPath string
	c := computeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/projects/p1/aggregated/disks"):
			_, _ = io.WriteString(w, `{"items":{"zones/europe-west1-b":{"disks":[{"name":"data-1","zone":"projects/p1/zones/europe-west1-b","labelFingerprint":"f1"}]},"regions/us-central1":{"disks":[{"name":"replica-1","region":"projects/p1/regions/us-central1","labels":{"a":"b"},"labelFingerprint":"f2"}]}}}`)
		case strings.HasSuffix(r.URL.Path, "/projects/p1/regions/us-central1/disks/replica-1"):
			_, _ = io.WriteString(w, `{"name":"replica-1","region":"projects/p1/regions/us-central1","labelFingerprint":"f2"}`)
		case strings.HasSuffix(r.URL.Path, "/setLabels"):
			setPath = r.URL.Path
			_, _ = io.WriteString(w, `{"name":"op-2","status":"RUNNING"}`)
		case strings.Contains(r.URL.Path, "/operations/"):
			waitPath = r.URL.Path
			_, _ = io.WriteString(w, `{"name":"op-2","status":"DONE"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})

	var got []labeled
	if _, err := c.List(context.Background(), "p1", kindDisks, func(l labeled) { got = append(got, l) }); err != nil {
		t.Fatal(err)
	}
	refs := map[string]computeRef{}
	for _, l := range got {
		refs[l.Ref.Name] = l.Ref
	}
	if refs["data-1"] != (computeRef{scopeZones, "europe-west1-b", kindDisks, "data-1"}) || refs["replica-1"] != (computeRef{scopeRegions, "us-central1", kindDisks, "replica-1"}) {
		t.Errorf("refs = %+v", refs)
	}

	regional := refs["replica-1"]
	if l, err := c.Get(context.Background(), "p1", regional); err != nil || l.Fingerprint != "f2" {
		t.Errorf("Get(regional disk) = %+v, %v", l, err)
	}
	if err := c.SetLabels(context.Background(), "p1", regional, map[string]string{"a": "c"}, "f2"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(setPath, "/regions/us-central1/disks/replica-1/setLabels") || !strings.HasSuffix(waitPath, "/regions/us-central1/operations/op-2/wait") {
		t.Errorf("set %s, wait %s: want the regional endpoints", setPath, waitPath)
	}
	if _, err := c.List(context.Background(), "p1", "images", func(labeled) {}); err == nil {
		t.Error("an unknown kind must be an error")
	}
	if err := c.SetLabels(context.Background(), "p1", computeRef{scopeRegions, "r", kindInstances, "x"}, nil, ""); err == nil {
		t.Error("a regional instance does not exist")
	}
}

func TestRestCompute_SnapshotsAndDiskUsers(t *testing.T) {
	c := computeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/projects/p1/global/snapshots"):
			_, _ = io.WriteString(w, `{"items":[{"name":"snap-1","sourceDisk":"https://www.googleapis.com/compute/v1/projects/p1/zones/z1/disks/data-1"}]}`)
		case strings.HasSuffix(r.URL.Path, "/projects/p1/aggregated/disks"):
			_, _ = io.WriteString(w, `{"items":{"zones/z1":{"disks":[{"name":"data-1","zone":"projects/p1/zones/z1","users":["https://www.googleapis.com/compute/v1/projects/p1/zones/z1/instances/web-1"]}]}}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	var snaps, disks []labeled
	if _, err := c.List(context.Background(), "p1", kindSnapshots, func(l labeled) { snaps = append(snaps, l) }); err != nil {
		t.Fatal(err)
	}
	if _, err := c.List(context.Background(), "p1", kindDisks, func(l labeled) { disks = append(disks, l) }); err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || snaps[0].Ref.String() != "global/snapshots/snap-1" || !strings.HasSuffix(snaps[0].SourceDisk, "/disks/data-1") {
		t.Errorf("snapshots = %+v", snaps)
	}
	if len(disks) != 1 || len(disks[0].Users) != 1 {
		t.Errorf("disks = %+v", disks)
	}
}

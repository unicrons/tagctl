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

	var got []instance
	unreachable, err := c.ListInstances(context.Background(), "p1", func(i instance) { got = append(got, i) })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Zone != "europe-west1-b" || got[0].Labels["env"] != "prod" || got[0].Fingerprint != "fp" || got[1].Name != "batch-1" {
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

	if err := c.SetInstanceLabels(context.Background(), "p1", "z1", "web-1", map[string]string{}, "fp"); err != nil {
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
	err := c.SetInstanceLabels(context.Background(), "p1", "z1", "web-1", map[string]string{"a": "b"}, "fp")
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
	got, err := c.GetInstance(context.Background(), "p1", "z1", "web-1")
	if err != nil || got.Fingerprint != "fp" || got.Labels["a"] != "b" {
		t.Errorf("GetInstance() = %+v, %v", got, err)
	}
	if _, err = c.GetInstance(context.Background(), "p1", "z1", "gone"); err == nil {
		t.Error("a 404 must be an error")
	}
}

package gcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/option"
	storage "google.golang.org/api/storage/v1"
)

func storageServer(t *testing.T, handler http.HandlerFunc) restStorage {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	svc, err := storage.NewService(context.Background(), option.WithEndpoint(server.URL+"/storage/v1/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return restStorage{svc: svc}
}

func TestRestStorage_ListAndGet(t *testing.T) {
	s := storageServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/b") && r.URL.Query().Get("project") == "p1":
			if r.URL.Query().Get("pageToken") == "" {
				_, _ = io.WriteString(w, `{"items":[{"name":"logs","location":"EUROPE-WEST1","labels":{"a":"b"},"metageneration":"3","timeCreated":"2025-01-01T00:00:00Z"}],"nextPageToken":"t"}`)
				return
			}
			_, _ = io.WriteString(w, `{"items":[{"name":"assets","location":"EU","metageneration":"1"}]}`)
		case strings.HasSuffix(r.URL.Path, "/b/logs"):
			_, _ = io.WriteString(w, `{"name":"logs","location":"EUROPE-WEST1","metageneration":"4"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	var got []bucket
	if err := s.ListBuckets(context.Background(), "p1", func(b bucket) { got = append(got, b) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Location != "europe-west1" || got[0].Metageneration != 3 || got[0].Labels["a"] != "b" || got[1].Location != "eu" {
		t.Errorf("buckets = %+v", got)
	}
	if b, err := s.GetBucket(context.Background(), "logs"); err != nil || b.Metageneration != 4 {
		t.Errorf("GetBucket() = %+v, %v", b, err)
	}
	if _, err := s.GetBucket(context.Background(), "gone"); err == nil {
		t.Error("a 404 must be an error")
	}
}

func TestRestStorage_PatchLabels(t *testing.T) {
	var body map[string]any
	var query string
	s := storageServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/b/logs") {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		query = r.URL.RawQuery
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = io.WriteString(w, `{"name":"logs"}`)
	})

	if err := s.PatchBucketLabels(context.Background(), "logs", map[string]string{"team": "data"}, []string{"tmp"}, 7); err != nil {
		t.Fatal(err)
	}
	labels, _ := body["labels"].(map[string]any)
	if labels["team"] != "data" || labels["tmp"] != nil {
		t.Errorf("labels = %v, want team set and tmp sent as null", labels)
	}
	if _, present := labels["tmp"]; !present {
		t.Errorf("tmp must be sent as null to delete it: %v", labels)
	}
	if !strings.Contains(query, "ifMetagenerationMatch=7") {
		t.Errorf("query = %s, want the metageneration precondition", query)
	}
	if err := s.PatchBucketLabels(context.Background(), "logs", nil, nil, 7); err != nil {
		t.Errorf("an empty patch must be a no-op: %v", err)
	}
}

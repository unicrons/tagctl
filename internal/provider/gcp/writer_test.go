package gcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func typesResource(id, resourceType string) types.Resource {
	return types.Resource{ID: id, Type: resourceType}
}

// request is one call the label server received.
type request struct {
	method, path, query, ifMatch string
	body                         map[string]any
}

// labelServer answers GETs with the given resources (by path) and records
// every write, answering it with reply.
type labelServer struct {
	mu        sync.Mutex
	resources map[string]string
	reply     map[string]string
	requests  []request
}

func (s *labelServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		req := request{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, ifMatch: r.Header.Get("If-Match")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &req.body); err != nil {
				t.Errorf("%s %s: body %s: %v", r.Method, r.URL.Path, raw, err)
			}
		}
		if r.Method == http.MethodGet {
			body, ok := s.resources[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":{"code":404,"message":"not found"}}`)
				return
			}
			_, _ = io.WriteString(w, body)
			return
		}
		s.requests = append(s.requests, req)
		if reply, ok := s.reply[r.URL.Path]; ok {
			_, _ = io.WriteString(w, reply)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}
}

func newLabelServer(t *testing.T, s *labelServer) restLabels {
	t.Helper()
	server := httptest.NewServer(s.handler(t))
	t.Cleanup(server.Close)
	return restLabels{client: server.Client(), endpoint: server.URL}
}

func kind(t *testing.T, tfType string) assetKind {
	t.Helper()
	k, ok := kindOfType(tfType)
	if !ok {
		t.Fatalf("%s is not in the catalog", tfType)
	}
	return k
}

func TestRestLabels_Styles(t *testing.T) {
	tests := []struct {
		name, tfType, id, getPath, getBody string
		wantMethod, wantPath, wantQuery    string
		wantBody                           string
		wantIfMatch                        string
	}{
		{
			name: "mask patch", tfType: "google_redis_instance", id: "//redis.googleapis.com/projects/p/locations/europe-west1/instances/cache",
			getPath: "/v1/projects/p/locations/europe-west1/instances/cache", getBody: `{"labels":{"env":"prod","tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/europe-west1/instances/cache", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"env":"prod","owner":"web"}}`,
		},
		{
			name: "pub/sub wraps the topic", tfType: "google_pubsub_topic", id: "//pubsub.googleapis.com/projects/p/topics/orders",
			getPath: "/v1/projects/p/topics/orders", getBody: `{"name":"projects/p/topics/orders"}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/topics/orders",
			wantBody: `{"topic":{"labels":{"owner":"web"}},"updateMask":"labels"}`,
		},
		{
			name: "spanner uses fieldMask", tfType: "google_spanner_instance", id: "//spanner.googleapis.com/projects/p/instances/main",
			getPath: "/v1/projects/p/instances/main", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/instances/main",
			wantBody: `{"fieldMask":"labels","instance":{"labels":{"owner":"web"}}}`,
		},
		{
			name: "bigquery merges with nulls and the etag", tfType: "google_bigquery_dataset", id: "//bigquery.googleapis.com/projects/p/datasets/sales",
			getPath: "/bigquery/v2/projects/p/datasets/sales", getBody: `{"etag":"e1","labels":{"env":"prod","tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/bigquery/v2/projects/p/datasets/sales",
			wantBody: `{"labels":{"owner":"web","tmp":null}}`, wantIfMatch: "e1",
		},
		{
			name: "cloud sql merges under settings", tfType: "google_sql_database_instance", id: "//cloudsql.googleapis.com/projects/p/instances/db",
			getPath: "/v1/projects/p/instances/db", getBody: `{"etag":"e2","settings":{"tier":"db-f1-micro","userLabels":{"tmp":"1"}}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/instances/db",
			wantBody: `{"settings":{"userLabels":{"owner":"web","tmp":null}}}`,
		},
		{
			name: "gke sets resource labels with the fingerprint", tfType: "google_container_cluster", id: "//container.googleapis.com/projects/p/zones/europe-west1-b/clusters/prod",
			getPath: "/v1/projects/p/locations/europe-west1-b/clusters/prod", getBody: `{"resourceLabels":{"tmp":"1"},"labelFingerprint":"fp"}`,
			wantMethod: "POST", wantPath: "/v1/projects/p/locations/europe-west1-b/clusters/prod:setResourceLabels",
			wantBody: `{"labelFingerprint":"fp","resourceLabels":{"owner":"web"}}`,
		},
		{
			name: "dns patches without a mask", tfType: "google_dns_managed_zone", id: "//dns.googleapis.com/projects/p/managedZones/corp",
			getPath: "/dns/v1/projects/p/managedZones/corp", getBody: `{"name":"corp","labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/dns/v1/projects/p/managedZones/corp",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "alert policies keep user labels", tfType: "google_monitoring_alert_policy", id: "//monitoring.googleapis.com/projects/p/alertPolicies/123",
			getPath: "/v3/projects/p/alertPolicies/123", getBody: `{"userLabels":{"tmp":"1","env":"prod"}}`,
			wantMethod: "PATCH", wantPath: "/v3/projects/p/alertPolicies/123", wantQuery: "updateMask=userLabels",
			wantBody: `{"userLabels":{"env":"prod","owner":"web"}}`,
		},
		{
			name: "cloud run services", tfType: "google_cloud_run_v2_service", id: "//run.googleapis.com/projects/p/locations/europe-west1/services/api",
			getPath: "/v2/projects/p/locations/europe-west1/services/api", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v2/projects/p/locations/europe-west1/services/api", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "vertex endpoints", tfType: "google_vertex_ai_endpoint", id: "//aiplatform.googleapis.com/projects/p/locations/europe-west4/endpoints/42",
			getPath: "/v1/projects/p/locations/europe-west4/endpoints/42", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/europe-west4/endpoints/42", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "project labels", tfType: "google_project", id: "//cloudresourcemanager.googleapis.com/projects/123456",
			getPath: "/v3/projects/123456", getBody: `{"labels":{}}`,
			wantMethod: "PATCH", wantPath: "/v3/projects/123456", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &labelServer{resources: map[string]string{tt.getPath: tt.getBody}}
			api := newLabelServer(t, s)
			err := api.Update(context.Background(), kind(t, tt.tfType), tt.id, map[string]string{"owner": "web"}, []string{"tmp"})
			if err != nil {
				t.Fatal(err)
			}
			if len(s.requests) != 1 {
				t.Fatalf("writes = %+v, want one", s.requests)
			}
			got := s.requests[0]
			body, _ := json.Marshal(got.body)
			if got.method != tt.wantMethod || got.path != tt.wantPath || got.query != tt.wantQuery || string(body) != tt.wantBody || got.ifMatch != tt.wantIfMatch {
				t.Errorf("write = %s %s?%s If-Match=%q %s\nwant    %s %s?%s If-Match=%q %s",
					got.method, got.path, got.query, got.ifMatch, body, tt.wantMethod, tt.wantPath, tt.wantQuery, tt.wantIfMatch, tt.wantBody)
			}
		})
	}
}

func TestRestLabels_ComputeWaitsForTheOperation(t *testing.T) {
	s := &labelServer{resources: map[string]string{
		"/compute/v1/projects/p/global/images/base": `{"labels":{"a":"b"},"labelFingerprint":"fp"}`,
	}}
	api := newLabelServer(t, s)
	s.reply = map[string]string{
		"/compute/v1/projects/p/global/images/base/setLabels": `{"name":"op-1","status":"RUNNING","selfLink":"https://compute.googleapis.com/compute/v1/projects/p/global/operations/op-1"}`,
		"/compute/v1/projects/p/global/operations/op-1/wait":  `{"name":"op-1","status":"DONE"}`,
	}

	err := api.Update(context.Background(), kind(t, "google_compute_image"), "//compute.googleapis.com/projects/p/global/images/base", map[string]string{"owner": "web"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.requests) != 2 || s.requests[1].path != "/compute/v1/projects/p/global/operations/op-1/wait" {
		t.Fatalf("requests = %+v, want setLabels then wait", s.requests)
	}
	body, _ := json.Marshal(s.requests[0].body)
	if string(body) != `{"labelFingerprint":"fp","labels":{"a":"b","owner":"web"}}` {
		t.Errorf("setLabels body = %s", body)
	}

	s.requests = nil
	s.reply["/compute/v1/projects/p/global/operations/op-1/wait"] = `{"name":"op-1","status":"DONE","error":{"errors":[{"code":"QUOTA"}]}}`
	if err = api.Update(context.Background(), kind(t, "google_compute_image"), "//compute.googleapis.com/projects/p/global/images/base", map[string]string{"owner": "x"}, nil); err == nil || !strings.Contains(err.Error(), "QUOTA") {
		t.Errorf("failed operation = %v", err)
	}
}

func TestRestLabels_NothingToWrite(t *testing.T) {
	s := &labelServer{resources: map[string]string{"/v1/projects/p/topics/t": `{"labels":{"owner":"web"}}`}}
	api := newLabelServer(t, s)
	if err := api.Update(context.Background(), kind(t, "google_pubsub_topic"), "//pubsub.googleapis.com/projects/p/topics/t", map[string]string{"owner": "web"}, []string{"gone"}); err != nil {
		t.Fatal(err)
	}
	if len(s.requests) != 0 {
		t.Errorf("writes = %+v, want none", s.requests)
	}
}

func TestRestLabels_Errors(t *testing.T) {
	s := &labelServer{resources: map[string]string{"/v1/projects/p/topics/t": `{"labels":{}}`}}
	api := newLabelServer(t, s)
	topic := kind(t, "google_pubsub_topic")

	if err := api.Update(context.Background(), topic, "//pubsub.googleapis.com/projects/p/topics/t", map[string]string{"owner": "Web@Example.com"}, nil); err == nil || len(s.requests) != 0 {
		t.Errorf("invalid label = %v, writes %+v, want refused before any write", err, s.requests)
	}
	if err := api.Update(context.Background(), topic, "//pubsub.googleapis.com/projects/p/topics/gone", map[string]string{"a": "b"}, nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing resource = %v", err)
	}
	if err := api.Update(context.Background(), topic, "projects/p/topics/t", map[string]string{"a": "b"}, nil); err == nil || !strings.Contains(err.Error(), "full resource name") {
		t.Errorf("short id = %v", err)
	}
}

func TestLabelsAtAndNest(t *testing.T) {
	resource := map[string]any{"settings": map[string]any{"userLabels": map[string]any{"a": "b", "n": 1.0}}}
	if got := labelsAt(resource, "settings.userLabels"); len(got) != 1 || got["a"] != "b" {
		t.Errorf("labelsAt = %v", got)
	}
	if got := labelsAt(resource, "labels"); len(got) != 0 {
		t.Errorf("labelsAt(missing) = %v", got)
	}
	body, _ := json.Marshal(nest("settings.userLabels", map[string]any{"a": nil}))
	if string(body) != `{"settings":{"userLabels":{"a":null}}}` {
		t.Errorf("nest = %s", body)
	}
}

func TestCatalog_Writable(t *testing.T) {
	for _, k := range catalog {
		if k.Style == 0 || k.Get == "" || k.Update == "" || k.Labels == "" {
			t.Errorf("%s has no complete write settings: %+v", k.Type, k)
		}
		if k.Style != writeBucket && !strings.HasPrefix(k.Base, "https://") {
			t.Errorf("%s: base %q", k.Type, k.Base)
		}
		if k.Style == writeWrapped && (k.Wrapper == "" || k.Mask == "") {
			t.Errorf("%s: wrapped without wrapper or mask", k.Type)
		}
	}
}

// fakeLabels records the writes the provider routes to labelAPI.
type fakeLabels struct {
	updates []string
}

func (f *fakeLabels) Update(_ context.Context, k assetKind, name string, set map[string]string, remove []string) error {
	f.updates = append(f.updates, k.Type+" "+name+" "+strings.Join(remove, ","))
	_ = set
	return nil
}

func TestTagResource_OtherTypes(t *testing.T) {
	p, c, s := testProvider()
	labels := &fakeLabels{}
	p.labels = labels
	ctx := context.Background()

	topic := "//pubsub.googleapis.com/projects/my-project/topics/orders"
	if err := p.TagResource(ctx, typesResource(topic, "google_pubsub_topic"), map[string]string{"owner": "web"}); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveTags(ctx, typesResource(topic, "google_pubsub_topic"), []string{"tmp"}); err != nil {
		t.Fatal(err)
	}
	project := "//cloudresourcemanager.googleapis.com/projects/123456"
	if err := p.TagResource(ctx, typesResource(project, "google_project"), map[string]string{"owner": "web"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"google_pubsub_topic " + topic + " ", "google_pubsub_topic " + topic + " tmp", "google_project " + project + " "}
	if strings.Join(labels.updates, "|") != strings.Join(want, "|") || len(c.sets)+len(s.patches) != 0 {
		t.Errorf("updates = %q, want %q", labels.updates, want)
	}

	other := "//pubsub.googleapis.com/projects/other-project/topics/orders"
	if err := p.TagResource(ctx, typesResource(other, "google_pubsub_topic"), map[string]string{"owner": "web"}); err == nil || !strings.Contains(err.Error(), "not in project my-project") {
		t.Errorf("another project = %v", err)
	}
	if err := p.TagResource(ctx, typesResource(topic, "google_pubsub_topic"), map[string]string{"Owner": "web"}); err == nil || len(labels.updates) != 3 {
		t.Errorf("invalid label = %v, updates %v", err, labels.updates)
	}
}

func TestRestLabels_RegionalHost(t *testing.T) {
	api := restLabels{}
	got, err := api.url(kind(t, "google_vertex_ai_endpoint"), "//aiplatform.googleapis.com/projects/p/locations/europe-west4/endpoints/42")
	if err != nil || got != "https://europe-west4-aiplatform.googleapis.com/v1/projects/p/locations/europe-west4/endpoints/42" {
		t.Errorf("url() = %q, %v", got, err)
	}
	if _, err = api.url(kind(t, "google_vertex_ai_endpoint"), "//aiplatform.googleapis.com/projects/p/locations/global/endpoints/42"); err == nil {
		t.Error("a global Vertex AI endpoint has no regional host")
	}
	got, err = api.url(kind(t, "google_redis_instance"), "//redis.googleapis.com/projects/p/locations/europe-west1/instances/c")
	if err != nil || got != "https://redis.googleapis.com/v1/projects/p/locations/europe-west1/instances/c" {
		t.Errorf("url() = %q, %v", got, err)
	}
}

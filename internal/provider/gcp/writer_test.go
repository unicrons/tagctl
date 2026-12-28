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
			name: "cloud run jobs go back whole with their etag", tfType: "google_cloud_run_v2_job", id: "//run.googleapis.com/projects/p/locations/europe-west1/jobs/nightly",
			getPath:    "/v2/projects/p/locations/europe-west1/jobs/nightly",
			getBody:    `{"etag":"\"e3\"","labels":{"tmp":"1"},"name":"projects/p/locations/europe-west1/jobs/nightly","template":{"taskCount":2}}`,
			wantMethod: "PATCH", wantPath: "/v2/projects/p/locations/europe-west1/jobs/nightly",
			wantBody: `{"etag":"\"e3\"","labels":{"owner":"web"},"name":"projects/p/locations/europe-west1/jobs/nightly","template":{"taskCount":2}}`,
		},
		{
			name: "model armor templates", tfType: "google_model_armor_template", id: "//modelarmor.googleapis.com/projects/p/locations/us/templates/strict",
			getPath: "/v1/projects/p/locations/us/templates/strict", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/us/templates/strict", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "workstations", tfType: "google_workstations_workstation", id: "//workstations.googleapis.com/projects/p/locations/europe-west1/workstationClusters/c/workstationConfigs/dev/workstations/ana",
			getPath: "/v1/projects/p/locations/europe-west1/workstationClusters/c/workstationConfigs/dev/workstations/ana", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/europe-west1/workstationClusters/c/workstationConfigs/dev/workstations/ana", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "managed microsoft ad domains", tfType: "google_active_directory_domain", id: "//managedidentities.googleapis.com/projects/p/locations/global/domains/corp.example.com",
			getPath: "/v1/projects/p/locations/global/domains/corp.example.com", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/global/domains/corp.example.com", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "parameters", tfType: "google_parameter_manager_parameter", id: "//parametermanager.googleapis.com/projects/p/locations/global/parameters/flags",
			getPath: "/v1/projects/p/locations/global/parameters/flags", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/global/parameters/flags", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "firewall endpoint associations", tfType: "google_network_security_firewall_endpoint_association", id: "//networksecurity.googleapis.com/projects/p/locations/europe-west1-b/firewallEndpointAssociations/vpc-a",
			getPath: "/v1/projects/p/locations/europe-west1-b/firewallEndpointAssociations/vpc-a", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/europe-west1-b/firewallEndpointAssociations/vpc-a", wantQuery: "updateMask=labels",
			wantBody: `{"labels":{"owner":"web"}}`,
		},
		{
			name: "infrastructure manager deployments", tfType: "google_infra_manager_deployment", id: "//config.googleapis.com/projects/p/locations/europe-west1/deployments/net",
			getPath: "/v1/projects/p/locations/europe-west1/deployments/net", getBody: `{"labels":{"tmp":"1"}}`,
			wantMethod: "PATCH", wantPath: "/v1/projects/p/locations/europe-west1/deployments/net", wantQuery: "updateMask=labels",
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
		if k.Style != writeBucket && !strings.HasPrefix(k.Base, "https://") && !strings.HasPrefix(k.RegionalBase, "https://") {
			t.Errorf("%s: base %q, regional base %q", k.Type, k.Base, k.RegionalBase)
		}
		if k.RegionalBase != "" && !strings.Contains(k.RegionalBase, "{location}") {
			t.Errorf("%s: regional base %q has no {location}", k.Type, k.RegionalBase)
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
	p.projectNumber = func() (string, error) { return "123456", nil }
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
	for _, tt := range []struct{ tfType, id, want string }{
		{"google_vertex_ai_endpoint", "//aiplatform.googleapis.com/projects/p/locations/europe-west4/endpoints/42",
			"https://europe-west4-aiplatform.googleapis.com/v1/projects/p/locations/europe-west4/endpoints/42"},
		{"google_model_armor_template", "//modelarmor.googleapis.com/projects/p/locations/us/templates/strict",
			"https://modelarmor.us.rep.googleapis.com/v1/projects/p/locations/us/templates/strict"},
		{"google_secret_manager_secret", "//secretmanager.googleapis.com/projects/p/secrets/db",
			"https://secretmanager.googleapis.com/v1/projects/p/secrets/db"},
		{"google_secret_manager_secret", "//secretmanager.googleapis.com/projects/p/locations/europe-west1/secrets/db",
			"https://secretmanager.europe-west1.rep.googleapis.com/v1/projects/p/locations/europe-west1/secrets/db"},
		{"google_parameter_manager_parameter", "//parametermanager.googleapis.com/projects/p/locations/global/parameters/flags",
			"https://parametermanager.googleapis.com/v1/projects/p/locations/global/parameters/flags"},
		{"google_parameter_manager_parameter", "//parametermanager.googleapis.com/projects/p/locations/europe-west1/parameters/flags",
			"https://parametermanager.europe-west1.rep.googleapis.com/v1/projects/p/locations/europe-west1/parameters/flags"},
		{"google_redis_instance", "//redis.googleapis.com/projects/p/locations/europe-west1/instances/c",
			"https://redis.googleapis.com/v1/projects/p/locations/europe-west1/instances/c"},
	} {
		if got, err := api.url(kind(t, tt.tfType), tt.id); err != nil || got != tt.want {
			t.Errorf("url(%s) = %q, %v, want %q", tt.id, got, err, tt.want)
		}
	}
	for _, id := range []string{
		"//aiplatform.googleapis.com/projects/p/locations/global/endpoints/42",
		"//modelarmor.googleapis.com/projects/p/locations/global/templates/strict",
	} {
		k := kind(t, "google_vertex_ai_endpoint")
		if strings.Contains(id, "modelarmor") {
			k = kind(t, "google_model_armor_template")
		}
		if _, err := api.url(k, id); err == nil || !strings.Contains(err.Error(), "needs a regional location") {
			t.Errorf("url(%s) = %v, want an error: the service has no global host", id, err)
		}
	}
}

func TestRestLabels_ReplaceKeepsTheResource(t *testing.T) {
	// A Cloud Run job whose labels would not change is not written, and a
	// failed write (the etag no longer matches) is returned.
	s := &labelServer{resources: map[string]string{"/v2/projects/p/locations/l/jobs/j": `{"etag":"e","labels":{"owner":"web"}}`}}
	api := newLabelServer(t, s)
	job := kind(t, "google_cloud_run_v2_job")
	if err := api.Update(context.Background(), job, "//run.googleapis.com/projects/p/locations/l/jobs/j", map[string]string{"owner": "web"}, nil); err != nil || len(s.requests) != 0 {
		t.Errorf("unchanged labels: %v, writes %+v", err, s.requests)
	}
	resource := map[string]any{"metadata": map[string]any{"name": "x"}}
	setLabelsAt(resource, "metadata.labels", map[string]string{"a": "1"})
	setLabelsAt(resource, "spec.labels", map[string]string{"b": "2"})
	raw, _ := json.Marshal(resource)
	if string(raw) != `{"metadata":{"labels":{"a":"1"},"name":"x"},"spec":{"labels":{"b":"2"}}}` {
		t.Errorf("setLabelsAt = %s", raw)
	}
}

func TestTagResource_RefusesIDsAPlanCouldCraft(t *testing.T) {
	p, c, s := testProvider()
	labels := &fakeLabels{}
	p.labels = labels
	p.projectNumber = func() (string, error) { return "123456", nil }
	ctx := context.Background()

	for _, tc := range []struct {
		id, resType, want string
	}{
		{"//secretmanager.googleapis.com/projects/my-project/locations/evil.example#/secrets/x", "google_secret_manager_secret", "character"},
		{"//secretmanager.googleapis.com/projects/my-project/locations/evil.example/secrets/x", "google_secret_manager_secret", "not a GCP location"},
		{"//aiplatform.googleapis.com/projects/my-project/locations/x@evil.example/endpoints/e", "google_vertex_ai_endpoint", "character"},
		{"//pubsub.googleapis.com/projects/my-project/topics/../../projects/other/topics/t", "google_pubsub_topic", ".. path segment"},
		{"//pubsub.googleapis.com/projects/my-project/topics/a%2Fb", "google_pubsub_topic", "character"},
		{"//pubsub.evil.example/projects/my-project/topics/t", "google_pubsub_topic", "not a Google API"},
		{"//pubsub.googleapis.com/projects/999999/topics/t", "google_pubsub_topic", "not in project my-project"},
		{"//cloudresourcemanager.googleapis.com/projects/999999", "google_project", "not in project my-project"},
		{"//pubsub.googleapis.com/topics/t", "google_pubsub_topic", "want a resource under projects/my-project"},
		{"//compute.googleapis.com/projects/other-project/zones/europe-west1-b/instances/web-1", ResourceTypeInstance, "not in project my-project"},
	} {
		err := p.TagResource(ctx, typesResource(tc.id, tc.resType), map[string]string{"owner": "web"})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("TagResource(%s) = %v, want an error containing %q", tc.id, err, tc.want)
		}
	}
	if len(labels.updates)+len(c.sets)+len(s.patches) != 0 {
		t.Errorf("a refused id was written: %v %v %v", labels.updates, c.sets, s.patches)
	}
}

func TestTagResource_RefusesABucketOfAnotherProject(t *testing.T) {
	p, _, s := testProvider()
	p.projectNumber = func() (string, error) { return "123456", nil }
	s.buckets[0].ProjectNumber = "999"
	err := p.TagResource(context.Background(), typesResource(bucketID(s.buckets[0].Name), ResourceTypeBucket), map[string]string{"owner": "web"})
	if err == nil || !strings.Contains(err.Error(), "not in project my-project") || len(s.patches) != 0 {
		t.Errorf("TagResource(bucket of another project) = %v, patches %v", err, s.patches)
	}
}

func TestRESTLabelsURL_StaysOnGoogleHosts(t *testing.T) {
	kind, _ := kindOfType("google_secret_manager_secret")
	got, err := restLabels{}.url(kind, "//secretmanager.googleapis.com/projects/p/locations/europe-west1/secrets/s")
	if err != nil || got != "https://secretmanager.europe-west1.rep.googleapis.com/v1/projects/p/locations/europe-west1/secrets/s" {
		t.Errorf("url = %q, %v", got, err)
	}
	if _, err = (restLabels{}).url(kind, "//secretmanager.googleapis.com/projects/p/locations/a.b/secrets/s"); err == nil {
		t.Error("a location with a dot was accepted")
	}
}

func TestGoogleOnlyClient(t *testing.T) {
	var sent []string
	c := googleOnlyClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.URL.Host)
		return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
	})})
	for _, u := range []string{"https://evil.example/x", "http://pubsub.googleapis.com/x", "https://googleapis.com.evil.example/x"} {
		if resp, err := c.Get(u); err == nil {
			_ = resp.Body.Close()
			t.Errorf("GET %s was sent", u)
		}
	}
	resp, err := c.Get("https://pubsub.googleapis.com/v1/x")
	if err != nil {
		t.Fatalf("GET to a Google API = %v", err)
	}
	_ = resp.Body.Close()
	if len(sent) != 1 || sent[0] != "pubsub.googleapis.com" || c.Timeout == 0 {
		t.Errorf("sent = %v, timeout %v", sent, c.Timeout)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

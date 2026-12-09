package azure

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"
)

const testSubscription = "00000000-0000-0000-0000-000000000001"

// localOptions points the ARM clients at a local TLS server.
func localOptions(server *httptest.Server) *arm.ClientOptions {
	return &arm.ClientOptions{
		ClientOptions: policy.ClientOptions{
			Transport: server.Client(),
			Cloud: cloud.Configuration{
				ActiveDirectoryAuthorityHost: server.URL,
				Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
					cloud.ResourceManager: {Endpoint: server.URL, Audience: "https://management.azure.com"},
				},
			},
			Retry: policy.RetryOptions{MaxRetries: -1},
		},
		DisableRPRegistration: true,
	}
}

func newLocalARM(t *testing.T, handler http.HandlerFunc) *restARM {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := newRestARM(testSubscription, fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com"})}, localOptions(server))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestRestARM_ListResourcesFollowsNextLink(t *testing.T) {
	var server string
	client := newLocalARM(t, func(w http.ResponseWriter, r *http.Request) {
		server = "https://" + r.Host
		if r.URL.Path != "/subscriptions/"+testSubscription+"/resources" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") == "" {
			t.Error("request sent without a token")
		}
		if r.URL.Query().Get("page") == "" {
			if r.URL.Query().Get("$expand") != "createdTime" {
				t.Errorf("$expand = %q, want createdTime", r.URL.Query().Get("$expand"))
			}
			_, _ = io.WriteString(w, `{"value":[{"id":"/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm1","name":"vm1",
				"type":"Microsoft.Compute/virtualMachines","location":"West Europe","tags":{"owner":"web"},"createdTime":"2026-01-02T03:04:05Z"}],
				"nextLink":"`+server+`/subscriptions/`+testSubscription+`/resources?page=2&api-version=2021-04-01"}`)
			return
		}
		_, _ = io.WriteString(w, `{"value":[{"id":"/subscriptions/s/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/st1","name":"st1",
			"type":"Microsoft.Storage/storageAccounts","location":"eastus"}]}`)
	})

	var got []armResource
	if err := client.ListResources(context.Background(), "", func(r armResource) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "vm1" || got[0].Location != "westeurope" || got[0].Tags["owner"] != "web" ||
		got[0].Created == nil || got[0].Created.Year() != 2026 || got[1].Name != "st1" || len(got[1].Tags) != 0 {
		t.Errorf("resources = %+v", got)
	}
}

func TestRestARM_ListByGroupAndGroups(t *testing.T) {
	client := newLocalARM(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subscriptions/" + testSubscription + "/resourceGroups/rg-web/resources":
			_, _ = io.WriteString(w, `{"value":[{"id":"/x/vm","name":"vm","type":"Microsoft.Compute/virtualMachines","location":"westeurope"}]}`)
		case "/subscriptions/" + testSubscription + "/resourcegroups":
			_, _ = io.WriteString(w, `{"value":[{"id":"/subscriptions/s/resourceGroups/rg-web","name":"rg-web","location":"westeurope","tags":{"env":"prod"}}]}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	var resources, groups []armResource
	if err := client.ListResources(context.Background(), "rg-web", func(r armResource) { resources = append(resources, r) }); err != nil {
		t.Fatal(err)
	}
	if err := client.ListResourceGroups(context.Background(), func(r armResource) { groups = append(groups, r) }); err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 || resources[0].Name != "vm" {
		t.Errorf("resources = %+v", resources)
	}
	if len(groups) != 1 || groups[0].Type != "Microsoft.Resources/resourceGroups" || groups[0].Tags["env"] != "prod" {
		t.Errorf("groups = %+v", groups)
	}
}

func TestRestARM_Tags(t *testing.T) {
	const scope = "/subscriptions/" + testSubscription + "/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm1"
	var patched map[string]any
	client := newLocalARM(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != scope+"/providers/Microsoft.Resources/tags/default" {
			t.Errorf("path = %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"properties":{"tags":{"owner":"web"}}}`)
		case http.MethodPatch:
			if err := json.NewDecoder(r.Body).Decode(&patched); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"properties":{"tags":{}}}`)
		}
	})

	tags, err := client.GetTags(context.Background(), scope)
	if err != nil || tags["owner"] != "web" {
		t.Fatalf("GetTags() = %v, %v", tags, err)
	}
	if err = client.UpdateTags(context.Background(), scope, armresources.TagsPatchOperationMerge, map[string]string{"env": "prod", "owner": "a@b.c"}); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(patched)
	if !strings.Contains(string(body), `"operation":"Merge"`) || !strings.Contains(string(body), `"env":"prod"`) || !strings.Contains(string(body), `"owner":"a@b.c"`) {
		t.Errorf("patch body = %s", body)
	}
}

func TestRestARM_ErrorsAreReturned(t *testing.T) {
	client := newLocalARM(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed","message":"does not have authorization"}}`)
	})
	err := client.ListResources(context.Background(), "", func(armResource) {})
	if err == nil || !strings.Contains(err.Error(), "AuthorizationFailed") {
		t.Errorf("error = %v", err)
	}
	if _, err = client.GetTags(context.Background(), "/subscriptions/x"); err == nil {
		t.Error("GetTags() = nil error on 403")
	}
}

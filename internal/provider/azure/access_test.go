package azure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/provider"
)

type fakePermissions struct {
	granted []rolePermission
	err     error
	scope   string
}

func (f *fakePermissions) Permissions(_ context.Context, scope string) ([]rolePermission, error) {
	f.scope = scope
	return f.granted, f.err
}

func TestAllows(t *testing.T) {
	reader := []rolePermission{{Actions: []string{"*/read"}}}
	tagContributor := []rolePermission{{Actions: []string{"Microsoft.Resources/subscriptions/resources/read", "Microsoft.Resources/tags/*"}}}
	owner := []rolePermission{{Actions: []string{"*"}, NotActions: []string{"Microsoft.Resources/tags/write"}}}
	tests := []struct {
		granted []rolePermission
		action  string
		want    bool
	}{
		{reader, actionListResources, true},
		{reader, actionWriteTags, false},
		{tagContributor, actionWriteTags, true},
		{tagContributor, strings.ToLower(actionReadTags), true},
		{tagContributor, actionListGroups, false},
		{owner, actionListGroups, true},
		{owner, actionWriteTags, false},
		{append(owner, tagContributor...), actionWriteTags, true},
		{nil, actionListResources, false},
	}
	for _, tt := range tests {
		if got := allows(tt.granted, tt.action); got != tt.want {
			t.Errorf("allows(%+v, %s) = %v, want %v", tt.granted, tt.action, got, tt.want)
		}
	}
}

func TestCheckAccess(t *testing.T) {
	perms := &fakePermissions{granted: []rolePermission{{Actions: []string{"*/read"}}}}
	p := NewWithClient(sub, nil, nil, testARM())
	p.permissions = perms

	report, err := p.CheckAccess(context.Background(), false)
	if err != nil || report.Checked != 3 || len(report.Denied) != 0 || perms.scope != "/subscriptions/"+sub {
		t.Errorf("scan = %+v, %v (scope %s)", report, err, perms.scope)
	}

	report, err = p.CheckAccess(context.Background(), true)
	if err != nil || report.Checked != 5 || !slices.Equal(report.Denied, []string{actionWriteTags}) ||
		!slices.Equal(report.Impact, []string{"apply fails for: every resource"}) {
		t.Errorf("apply = %+v, %v", report, err)
	}

	p = NewWithClient(sub, nil, []string{"rg-web"}, testARM())
	p.permissions = &fakePermissions{granted: []rolePermission{{Actions: []string{actionReadSubscription, actionListResources}}}}
	report, _ = p.CheckAccess(context.Background(), false)
	if !slices.Equal(report.Denied, []string{actionListGroups, actionListGroupResources}) || len(report.Impact) != 2 {
		t.Errorf("resource groups = %+v, want the group actions denied", report)
	}

	p.permissions = &fakePermissions{err: errors.New("AuthorizationFailed")}
	if _, err = p.CheckAccess(context.Background(), false); err == nil {
		t.Error("CheckAccess() = nil error, want the API's")
	}
	p.permissions = nil
	if report, _ = p.CheckAccess(context.Background(), false); report.Unchecked == "" {
		t.Error("without a lister the report must say it is unchecked")
	}
	var _ provider.AccessChecker = p
}

func TestRestPermissions(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/subscriptions/"+sub+"/providers/Microsoft.Authorization/permissions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("page") == "" {
			if r.URL.Query().Get("api-version") != permissionsAPIVersion {
				t.Errorf("api-version = %q", r.URL.Query().Get("api-version"))
			}
			_, _ = io.WriteString(w, `{"value":[{"actions":["*/read"],"notActions":[]}],"nextLink":"`+server.URL+r.URL.Path+`?page=2"}`)
			return
		}
		_, _ = io.WriteString(w, `{"value":[{"actions":["Microsoft.Resources/tags/*"],"notActions":["Microsoft.Resources/tags/delete"]}]}`)
	}))
	t.Cleanup(server.Close)

	api, err := newRestPermissions(fakeCred{token: fakeToken(map[string]string{})}, localOptions(server))
	if err != nil {
		t.Fatal(err)
	}
	got, err := api.Permissions(context.Background(), "/subscriptions/"+sub)
	if err != nil || len(got) != 2 || got[1].NotActions[0] != "Microsoft.Resources/tags/delete" {
		t.Errorf("Permissions() = %+v, %v", got, err)
	}

	denied := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed"}}`)
	}))
	t.Cleanup(denied.Close)
	api, _ = newRestPermissions(fakeCred{token: fakeToken(map[string]string{})}, localOptions(denied))
	if _, err = api.Permissions(context.Background(), "/subscriptions/"+sub); err == nil || !strings.Contains(err.Error(), "AuthorizationFailed") {
		t.Errorf("error = %v", err)
	}
}

func TestAccessImpact_EveryAction(t *testing.T) {
	for _, action := range slices.Concat(scanActions, applyActions) {
		if actionImpact[action] == "" {
			t.Errorf("%s has no impact line", action)
		}
	}
}

func readRole(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "permissions", "azure", file))
	if err != nil {
		t.Fatal(err)
	}
	var role struct {
		Name             string   `json:"Name"`
		IsCustom         bool     `json:"IsCustom"`
		Actions          []string `json:"Actions"`
		NotActions       []string `json:"NotActions"`
		DataActions      []string `json:"DataActions"`
		AssignableScopes []string `json:"AssignableScopes"`
	}
	if err = json.Unmarshal(raw, &role); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	if role.Name == "" || !role.IsCustom || len(role.AssignableScopes) == 0 || len(role.NotActions)+len(role.DataActions) != 0 {
		t.Errorf("%s: %+v", file, role)
	}
	return role.Actions
}

// TestPermissionRoles_CoverProvider keeps the shipped custom roles equal to
// the actions the provider declares, so neither drifts.
func TestPermissionRoles_CoverProvider(t *testing.T) {
	for file, want := range map[string][]string{
		"tagctl-scan-role.json":  scanActions,
		"tagctl-apply-role.json": applyActions,
	} {
		got := slices.Sorted(slices.Values(readRole(t, file)))
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s grants %v, the provider needs %v", file, got, want)
		}
	}
}

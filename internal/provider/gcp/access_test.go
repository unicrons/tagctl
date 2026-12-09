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

	crm "google.golang.org/api/cloudresourcemanager/v3"
	"google.golang.org/api/option"
)

// fakeTester allows every permission but the denied ones.
type fakeTester struct {
	denied []string
	asked  []string
	err    error
}

func (f *fakeTester) TestPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	f.asked = permissions
	if f.err != nil {
		return nil, f.err
	}
	var allowed []string
	for _, p := range permissions {
		if !slices.Contains(f.denied, p) {
			allowed = append(allowed, p)
		}
	}
	return allowed, nil
}

func TestCheckAccess(t *testing.T) {
	p, _, _ := testProvider()
	tester := &fakeTester{}
	p.permissions = tester

	report, err := p.CheckAccess(context.Background(), false)
	if err != nil || report.Checked != len(scanPermissions) || len(report.Denied) != 0 || len(tester.asked) != len(scanPermissions) {
		t.Errorf("scan check = %+v, %v (asked %v)", report, err, tester.asked)
	}

	tester.denied = []string{"storage.buckets.list", "compute.disks.setLabels", "storage.buckets.update"}
	report, err = p.CheckAccess(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if report.Checked != len(scanPermissions)+len(applyPermissions) {
		t.Errorf("Checked = %d, want scan and apply permissions", report.Checked)
	}
	if !slices.Equal(report.Denied, []string{"compute.disks.setLabels", "storage.buckets.list", "storage.buckets.update"}) {
		t.Errorf("Denied = %v", report.Denied)
	}
	want := []string{"scan skips: google_storage_bucket", "apply fails for: google_compute_disk, google_storage_bucket"}
	if !slices.Equal(report.Impact, want) {
		t.Errorf("Impact = %v, want %v", report.Impact, want)
	}
}

func TestCheckAccess_Errors(t *testing.T) {
	p, _, _ := testProvider()
	if report, err := p.CheckAccess(context.Background(), false); err != nil || report.Unchecked == "" {
		t.Errorf("without a tester = %+v, %v, want unchecked", report, err)
	}
	p.permissions = &fakeTester{err: errors.New("googleapi: Error 403: Cloud Resource Manager API has not been used")}
	if _, err := p.CheckAccess(context.Background(), false); err == nil || !strings.Contains(err.Error(), "Cloud Resource Manager API") {
		t.Errorf("CheckAccess() error = %v", err)
	}
}

func TestPermissionTypes_CoverEveryPermission(t *testing.T) {
	for _, perm := range append(slices.Clone(scanPermissions), applyPermissions...) {
		if permissionTypes[perm] == "" {
			t.Errorf("%s has no entry in permissionTypes, so its denial has no impact line", perm)
		}
	}
}

func TestRestResourceManager(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v3/projects/my-project:testIamPermissions") {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"permissions":["compute.instances.list"]}`)
	}))
	defer server.Close()
	svc, err := crm.NewService(context.Background(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := restResourceManager{svc: svc}.TestPermissions(context.Background(), "my-project", []string{"compute.instances.list", "compute.disks.list"})
	if err != nil || !slices.Equal(got, []string{"compute.instances.list"}) {
		t.Errorf("TestPermissions() = %v, %v", got, err)
	}
}

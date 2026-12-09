package gcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	crm "google.golang.org/api/cloudresourcemanager/v3"
	"google.golang.org/api/option"

	"github.com/unicrons/tagctl/internal/config"
)

// fakeHierarchy serves a resource hierarchy from memory.
type fakeHierarchy struct {
	projects map[string][]DiscoveredProject
	folders  map[string][]string
	failOn   string
	asked    []string
}

func (f *fakeHierarchy) Children(_ context.Context, parent string) ([]DiscoveredProject, []string, error) {
	f.asked = append(f.asked, parent)
	if parent == f.failOn {
		return nil, nil, errors.New("googleapi: Error 403: The caller does not have permission")
	}
	return f.projects[parent], f.folders[parent], nil
}

func testHierarchy() *fakeHierarchy {
	return &fakeHierarchy{
		projects: map[string][]DiscoveredProject{
			"organizations/111": {{ID: "root-project", Name: "Root"}},
			"folders/200":       {{ID: "prod-api"}, {ID: "prod-web"}},
			"folders/210":       {{ID: "prod-data"}},
			"folders/300":       {{ID: "sandbox-1"}},
		},
		folders: map[string][]string{
			"organizations/111": {"folders/200", "folders/300"},
			"folders/200":       {"folders/210"},
		},
	}
}

func discoveredIDs(projects []DiscoveredProject) string {
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	return strings.Join(ids, ",")
}

func TestDiscoverProjects(t *testing.T) {
	tests := []struct {
		name string
		org  config.GCPOrganization
		want string
	}{
		{"whole organization, sorted", config.GCPOrganization{OrganizationID: "111"}, "prod-api,prod-data,prod-web,root-project,sandbox-1"},
		{"one folder and its subfolders", config.GCPOrganization{FolderID: "200"}, "prod-api,prod-data,prod-web"},
		{"excluded folder", config.GCPOrganization{OrganizationID: "111", ExcludeFolders: []string{"300"}}, "prod-api,prod-data,prod-web,root-project"},
		{"excluded nested folder", config.GCPOrganization{OrganizationID: "111", ExcludeFolders: []string{"210"}}, "prod-api,prod-web,root-project,sandbox-1"},
		{"excluded projects", config.GCPOrganization{OrganizationID: "111", ExcludeProjects: []string{"root-project", "prod-web"}}, "prod-api,prod-data,sandbox-1"},
		{"allow list", config.GCPOrganization{OrganizationID: "111", Projects: []string{"prod-data", "missing-project"}}, "prod-data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := discoverProjects(context.Background(), testHierarchy(), tt.org)
			if err != nil {
				t.Fatal(err)
			}
			if ids := discoveredIDs(got); ids != tt.want {
				t.Errorf("projects = %s, want %s", ids, tt.want)
			}
		})
	}
}

func TestDiscoverProjects_ExcludedFolderIsNotListed(t *testing.T) {
	h := testHierarchy()
	if _, err := discoverProjects(context.Background(), h, config.GCPOrganization{OrganizationID: "111", ExcludeFolders: []string{"200"}}); err != nil {
		t.Fatal(err)
	}
	for _, parent := range h.asked {
		if parent == "folders/200" || parent == "folders/210" {
			t.Errorf("listed %s below an excluded folder", parent)
		}
	}
}

func TestDiscoverProjects_Denied(t *testing.T) {
	h := testHierarchy()
	h.failOn = "folders/210"
	_, err := discoverProjects(context.Background(), h, config.GCPOrganization{OrganizationID: "111"})
	if err == nil || !strings.Contains(err.Error(), "folders/210") || !strings.Contains(err.Error(), "resourcemanager.folders.list and resourcemanager.projects.list on organizations/111") {
		t.Errorf("error = %v, want the folder and the missing permissions named", err)
	}
}

func TestRestHierarchy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("parent") != "folders/200" {
			t.Errorf("parent = %s", r.URL.Query().Get("parent"))
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/v3/projects"):
			if r.URL.Query().Get("pageToken") == "" {
				_, _ = io.WriteString(w, `{"projects":[{"projectId":"prod-api","displayName":"API","state":"ACTIVE"},{"projectId":"old","state":"DELETE_REQUESTED"}],"nextPageToken":"t"}`)
				return
			}
			_, _ = io.WriteString(w, `{"projects":[{"projectId":"prod-web","state":"ACTIVE"}]}`)
		case strings.HasSuffix(r.URL.Path, "/v3/folders"):
			_, _ = io.WriteString(w, `{"folders":[{"name":"folders/210","state":"ACTIVE"},{"name":"folders/299","state":"DELETE_REQUESTED"}]}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	svc, err := crm.NewService(context.Background(), option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication(), option.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}

	projects, folders, err := restHierarchy{svc: svc}.Children(context.Background(), "folders/200")
	if err != nil {
		t.Fatal(err)
	}
	if discoveredIDs(projects) != "prod-api,prod-web" || projects[0].Name != "API" || len(folders) != 1 || folders[0] != "folders/210" {
		t.Errorf("projects = %+v, folders = %v, want only the active ones", projects, folders)
	}
}

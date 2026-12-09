package gcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	crm "google.golang.org/api/cloudresourcemanager/v3"
	"google.golang.org/api/option"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
)

// stateActive is the lifecycle state of a usable project or folder.
const stateActive = "ACTIVE"

// DiscoveredProject is an active project found below an organization or folder.
type DiscoveredProject struct {
	ID   string
	Name string
}

// hierarchyAPI lists the direct children of an organization or folder;
// restHierarchy implements it, tests fake it.
type hierarchyAPI interface {
	// Children returns the active projects and folders directly below parent.
	Children(ctx context.Context, parent string) (projects []DiscoveredProject, folders []string, err error)
}

// restHierarchy implements hierarchyAPI with Resource Manager v3.
type restHierarchy struct {
	svc *crm.Service
}

func (h restHierarchy) Children(ctx context.Context, parent string) ([]DiscoveredProject, []string, error) {
	var projects []DiscoveredProject
	err := h.svc.Projects.List().Parent(parent).Context(ctx).Pages(ctx, func(page *crm.ListProjectsResponse) error {
		for _, p := range page.Projects {
			if p.State == stateActive {
				projects = append(projects, DiscoveredProject{ID: p.ProjectId, Name: p.DisplayName})
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list projects of %s: %w", parent, err)
	}
	var folders []string
	err = h.svc.Folders.List().Parent(parent).Context(ctx).Pages(ctx, func(page *crm.ListFoldersResponse) error {
		for _, f := range page.Folders {
			if f.State == stateActive {
				folders = append(folders, f.Name)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list folders of %s: %w", parent, err)
	}
	return projects, folders, nil
}

// DiscoverProjects lists the active projects below the organization or folder
// of org, nested folders included, with the credentials of org.
func DiscoverProjects(ctx context.Context, org config.GCPOrganization) ([]DiscoveredProject, error) {
	creds, err := findCredentials(ctx, org.Account(""))
	if err != nil {
		return nil, err
	}
	svc, err := crm.NewService(ctx, option.WithTokenSource(creds.tokens), option.WithUserAgent("tagctl"))
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_resource_manager_client", org.Parent(), err)
	}
	return discoverProjects(ctx, restHierarchy{svc: svc}, org)
}

func discoverProjects(ctx context.Context, h hierarchyAPI, org config.GCPOrganization) ([]DiscoveredProject, error) {
	excludedFolders := map[string]bool{}
	for _, id := range org.ExcludeFolders {
		excludedFolders["folders/"+id] = true
	}

	var found []DiscoveredProject
	queue := []string{org.Parent()}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		projects, folders, err := h.Children(ctx, parent)
		if err != nil {
			return nil, provider.NewProviderError(providerName, "discover_projects", parent,
				wrapHint(err, "the identity needs "+strings.Join(discoveryPermissions, " and ")+" on "+org.Parent()))
		}
		found = append(found, projects...)
		for _, folder := range folders {
			if excludedFolders[folder] {
				log.Debug("GCP: Skipping excluded folder %s", folder)
				continue
			}
			queue = append(queue, folder)
		}
	}

	var selected []DiscoveredProject
	for _, p := range found {
		switch {
		case slices.Contains(org.ExcludeProjects, p.ID):
		case len(org.Projects) > 0 && !slices.Contains(org.Projects, p.ID):
		default:
			selected = append(selected, p)
		}
	}
	for _, id := range org.Projects {
		if !slices.ContainsFunc(selected, func(p DiscoveredProject) bool { return p.ID == id }) && !slices.Contains(org.ExcludeProjects, id) {
			log.Error("GCP: Project %s is listed in projects but is not an active project below %s", id, org.Parent())
		}
	}
	slices.SortFunc(selected, func(a, b DiscoveredProject) int { return strings.Compare(a.ID, b.ID) })
	log.Info("GCP: %d project(s) selected below %s", len(selected), org.Parent())
	return selected, nil
}

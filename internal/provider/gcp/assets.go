package gcp

import (
	"context"
	"path"

	cloudasset "google.golang.org/api/cloudasset/v1"
)

// asset is a resource as Cloud Asset Inventory reports it.
type asset struct {
	Name        string // full resource name, //service.googleapis.com/...
	AssetType   string
	DisplayName string
	Location    string
	Labels      map[string]string
	Created     string
}

// assetAPI searches the resources of a project; restAssets implements it,
// tests fake it.
type assetAPI interface {
	Search(ctx context.Context, project string, assetTypes []string, each func(asset)) error
}

// searchPageSize is the largest page searchAllResources returns.
const searchPageSize = 500

// searchFields are the fields tagctl reads of each result.
const searchFields = "name,assetType,displayName,location,labels,createTime"

// restAssets implements assetAPI with cloudasset searchAllResources.
type restAssets struct {
	svc *cloudasset.Service
}

func (a restAssets) Search(ctx context.Context, project string, assetTypes []string, each func(asset)) error {
	call := a.svc.V1.SearchAllResources("projects/" + project).
		AssetTypes(assetTypes...).
		PageSize(searchPageSize).
		ReadMask(searchFields).
		Context(ctx)
	return call.Pages(ctx, func(page *cloudasset.SearchAllResourcesResponse) error {
		for _, r := range page.Results {
			each(asset{
				Name: r.Name, AssetType: r.AssetType, DisplayName: r.DisplayName,
				Location: r.Location, Labels: r.Labels, Created: r.CreateTime,
			})
		}
		return nil
	})
}

// shortName is the last segment of a full resource name.
func shortName(name string) string { return path.Base(name) }

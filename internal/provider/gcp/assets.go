package gcp

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	cloudasset "google.golang.org/api/cloudasset/v1"
	"google.golang.org/api/googleapi"

	"github.com/unicrons/tagctl/internal/log"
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
	found := 0
	count := func(r asset) { found++; each(r) }
	err := a.search(ctx, project, assetTypes, count)
	if found > 0 || len(assetTypes) < 2 || !refused(err) {
		return err
	}
	// One type the API does not search (not offered in every organization,
	// or retired) refuses the whole request: search the types one by one and
	// leave out those refused.
	log.Debug("GCP: Asset search refused (%v), searching type by type", err)
	var skipped []string
	for _, assetType := range assetTypes {
		if typeErr := a.search(ctx, project, []string{assetType}, each); typeErr != nil {
			if !refused(typeErr) {
				return typeErr
			}
			skipped = append(skipped, assetType)
		}
	}
	if len(skipped) > 0 {
		log.Info("GCP: Cloud Asset Inventory does not search %s in project %s; those types are not scanned", strings.Join(skipped, ", "), project)
	}
	return nil
}

// refused reports whether err is a 400, the answer to an asset type the
// search does not support.
func refused(err error) bool {
	var apiErr *googleapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusBadRequest
}

func (a restAssets) search(ctx context.Context, project string, assetTypes []string, each func(asset)) error {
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

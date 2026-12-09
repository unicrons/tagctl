// Package gcp provides Google Cloud resource discovery and labelling. Labels
// are the tags.
package gcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	crm "google.golang.org/api/cloudresourcemanager/v3"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
	storage "google.golang.org/api/storage/v1"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// providerName identifies this provider in resources and errors.
const providerName = "gcp"

// Supported resource types, named as in the Terraform google provider.
const (
	ResourceTypeInstance = config.GCPComputeInstance
	ResourceTypeDisk     = config.GCPComputeDisk
	ResourceTypeBucket   = config.GCPStorageBucket
)

// computeKinds maps the Compute Engine types to the kind the API lists.
var computeKinds = map[string]string{
	ResourceTypeInstance: kindInstances,
	ResourceTypeDisk:     kindDisks,
}

// Provider implements provider.Provider for one Google Cloud project.
type Provider struct {
	project string
	regions []string
	compute computeAPI
	storage storageAPI

	// permissions backs CheckAccess.
	permissions permissionTester

	// identity and via describe the credentials in use, for Target.
	identity string
	via      string
}

// New connects to one project with Application Default Credentials.
func New(ctx context.Context, account config.GCPAccount) (*Provider, error) {
	creds, err := findCredentials(ctx, account)
	if err != nil {
		return nil, err
	}
	project := resolveProject(account.Project, creds.project)
	if project == "" {
		return nil, provider.NewProviderError(providerName, "resolve_project", "",
			errors.New("no project: set project in clouds.gcp, or GOOGLE_CLOUD_PROJECT, or 'gcloud config set project'"))
	}

	opts := []option.ClientOption{option.WithTokenSource(creds.tokens), option.WithUserAgent("tagctl")}
	computeSvc, err := compute.NewService(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_compute_client", project, err)
	}
	storageSvc, err := storage.NewService(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_storage_client", project, err)
	}
	crmSvc, err := crm.NewService(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_resource_manager_client", project, err)
	}
	p := NewWithClients(project, account.Regions, restCompute{svc: computeSvc}, restStorage{svc: storageSvc})
	p.permissions = restResourceManager{svc: crmSvc}
	p.identity, p.via = creds.identity, creds.via
	log.Info("GCP: Connected to project %s as %s (%s)", project, creds.identity, creds.via)
	return p, nil
}

// NewWithClients builds a provider over the given API clients, for tests.
func NewWithClients(project string, regions []string, computeClient computeAPI, storageClient storageAPI) *Provider {
	return &Provider{project: project, regions: regions, compute: computeClient, storage: storageClient}
}

// Name returns "gcp".
func (p *Provider) Name() string { return providerName }

// AccountID returns the project id, so apply routes changes to this project.
func (p *Provider) AccountID() string { return p.project }

// Target describes the identity and the regions covered.
func (p *Provider) Target() provider.Target {
	return provider.Target{
		Provider:  providerName,
		Account:   p.project,
		Identity:  p.identity,
		Via:       p.via,
		Scope:     p.regions,
		ScopeKind: provider.ScopeRegions,
	}
}

// ListResources lists the labelled resource types of the project. A type or
// location that cannot be read makes the result partial; the others are
// still returned.
func (p *Provider) ListResources(ctx context.Context) ([]types.Resource, error) {
	var resources []types.Resource
	var errs []error
	for _, resourceType := range slices.Sorted(maps.Keys(computeKinds)) {
		unreachable, err := p.compute.List(ctx, p.project, computeKinds[resourceType], func(l labeled) {
			if p.inScope(l.Ref.region()) {
				resources = append(resources, p.computeResource(resourceType, l))
			}
		})
		switch {
		case err != nil:
			errs = append(errs, provider.NewProviderError(providerName, "list_"+computeKinds[resourceType], p.project, err))
		case len(unreachable) > 0:
			slices.Sort(unreachable)
			errs = append(errs, provider.NewProviderError(providerName, "list_"+computeKinds[resourceType], p.project,
				fmt.Errorf("locations not read: %s", strings.Join(unreachable, ", "))))
		}
	}

	err := p.storage.ListBuckets(ctx, p.project, func(b bucket) {
		if p.inScope(b.Location) {
			resources = append(resources, p.bucketResource(b))
		}
	})
	if err != nil {
		errs = append(errs, provider.NewProviderError(providerName, "list_buckets", p.project, err))
	}
	log.Debug("GCP: %d resource(s) in project %s", len(resources), p.project)
	return resources, errors.Join(errs...)
}

// inScope reports whether a region is one of the configured regions. A
// multi-region or dual-region bucket location (eu, nam4) matches none.
func (p *Provider) inScope(region string) bool {
	return len(p.regions) == 0 || slices.Contains(p.regions, region)
}

func (p *Provider) computeResource(resourceType string, l labeled) types.Resource {
	return p.resource(resourceType, l.Ref.String(), l.Ref.Name, l.Ref.Location, l.Labels, l.Created)
}

func (p *Provider) bucketResource(b bucket) types.Resource {
	return p.resource(ResourceTypeBucket, bucketID(b.Name), b.Name, b.Location, b.Labels, b.Created)
}

func (p *Provider) resource(resourceType, id, name, location string, labels map[string]string, created string) types.Resource {
	r := types.Resource{
		ID:       id,
		Name:     name,
		Type:     resourceType,
		Region:   location,
		Account:  p.project,
		Provider: providerName,
		Tags:     maps.Clone(labels),
	}
	if r.Tags == nil {
		r.Tags = map[string]string{}
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		r.CreatedAt = &t
	}
	return r
}

// bucketID is the resource id of a bucket: buckets/<name>.
func bucketID(name string) string { return "buckets/" + name }

// parseBucketID splits a bucketID.
func parseBucketID(id string) (string, error) {
	name, ok := strings.CutPrefix(id, "buckets/")
	if !ok || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("invalid bucket id %q, want buckets/<name>", id)
	}
	return name, nil
}

// resourceTypeOf infers the type from an id, for ApplyTags.
func resourceTypeOf(id string) string {
	switch {
	case strings.HasPrefix(id, "buckets/"):
		return ResourceTypeBucket
	case strings.Contains(id, "/"+kindDisks+"/"):
		return ResourceTypeDisk
	default:
		return ResourceTypeInstance
	}
}

// ApplyTags sets labels on the resource with that id.
func (p *Provider) ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error {
	return p.TagResource(ctx, types.Resource{ID: resourceID, Type: resourceTypeOf(resourceID)}, tags)
}

// TagResource sets labels on a resource, keeping the others.
func (p *Provider) TagResource(ctx context.Context, r types.Resource, tags map[string]string) error {
	if err := validateLabels(tags); err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	return p.updateLabels(ctx, r, tags, nil)
}

// RemoveTags deletes labels from a resource; a missing key is not an error.
func (p *Provider) RemoveTags(ctx context.Context, r types.Resource, keys []string) error {
	return p.updateLabels(ctx, r, nil, keys)
}

// updateLabels reads the current labels with their fingerprint or
// metageneration, merges the change, validates the result and writes it. A
// concurrent edit makes the write fail instead of being lost.
func (p *Provider) updateLabels(ctx context.Context, r types.Resource, set map[string]string, remove []string) error {
	var err error
	switch {
	case r.Type == ResourceTypeBucket:
		err = p.updateBucketLabels(ctx, r.ID, set, remove)
	case computeKinds[r.Type] != "":
		err = p.updateComputeLabels(ctx, r.ID, computeKinds[r.Type], set, remove)
	default:
		err = fmt.Errorf("resource type %q cannot be labelled by tagctl", r.Type)
	}
	if err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	return nil
}

func (p *Provider) updateComputeLabels(ctx context.Context, id, kind string, set map[string]string, remove []string) error {
	ref, err := parseComputeRef(id, kind)
	if err != nil {
		return err
	}
	current, err := p.compute.Get(ctx, p.project, ref)
	if err != nil {
		return err
	}
	merged := mergeLabels(current.Labels, set, remove)
	if err = validateLabels(merged); err != nil {
		return err
	}
	if maps.Equal(merged, current.Labels) {
		return nil
	}
	return p.compute.SetLabels(ctx, p.project, ref, merged, current.Fingerprint)
}

func (p *Provider) updateBucketLabels(ctx context.Context, id string, set map[string]string, remove []string) error {
	name, err := parseBucketID(id)
	if err != nil {
		return err
	}
	current, err := p.storage.GetBucket(ctx, name)
	if err != nil {
		return err
	}
	merged := mergeLabels(current.Labels, set, remove)
	if err = validateLabels(merged); err != nil {
		return err
	}
	if maps.Equal(merged, current.Labels) {
		return nil
	}
	// Send only what changes, and delete only the keys the bucket has.
	changed := map[string]string{}
	for k, v := range set {
		if old, ok := current.Labels[k]; !ok || old != v {
			changed[k] = v
		}
	}
	var gone []string
	for _, k := range remove {
		if _, ok := current.Labels[k]; ok {
			gone = append(gone, k)
		}
	}
	return p.storage.PatchBucketLabels(ctx, name, changed, gone, current.Metageneration)
}

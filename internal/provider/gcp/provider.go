// Package gcp provides Google Cloud resource discovery and labelling. Labels
// are the tags.
package gcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/oauth2"
	cloudasset "google.golang.org/api/cloudasset/v1"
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

	// assets lists every catalog type in one search; without it (tests) the
	// Compute Engine and Cloud Storage listings are used.
	assets assetAPI

	// labels writes the catalog types without a client of their own.
	labels labelAPI

	// permissions backs CheckAccess.
	permissions permissionTester

	// identity and via describe the credentials in use, for Target.
	identity string
	via      string

	// projectNumber resolves the number of the project, which addresses its
	// own labels and owns its buckets; nil (tests) knows no number.
	projectNumber func() (string, error)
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
	assetSvc, err := cloudasset.NewService(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_asset_client", project, err)
	}
	crmSvc, err := crm.NewService(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_resource_manager_client", project, err)
	}
	p := NewWithClients(project, account.Regions, restCompute{svc: computeSvc}, restStorage{svc: storageSvc})
	p.permissions = restResourceManager{svc: crmSvc}
	p.assets = restAssets{svc: assetSvc}
	p.labels = restLabels{client: googleOnlyClient(oauth2.NewClient(ctx, creds.tokens))}
	p.projectNumber = sync.OnceValues(func() (string, error) {
		got, getErr := crmSvc.Projects.Get("projects/" + project).Context(ctx).Do()
		if getErr != nil {
			return "", fmt.Errorf("resolving the number of project %s: %w", project, getErr)
		}
		return strings.TrimPrefix(got.Name, "projects/"), nil
	})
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

// ListResources lists every catalog type of the project with Cloud Asset
// Inventory. When the search fails (the API is disabled, the permission is
// missing) it falls back to listing Compute Engine instances and disks and
// Cloud Storage buckets directly, and the result is partial.
func (p *Provider) ListResources(ctx context.Context) ([]types.Resource, error) {
	if p.assets == nil {
		return p.listDirect(ctx)
	}
	var resources []types.Resource
	err := p.assets.Search(ctx, p.project, assetTypes(), func(a asset) {
		kind, ok := kindOfAsset(a.AssetType)
		if ok && p.inScope(locationRegion(a.Location)) {
			name := a.DisplayName
			if name == "" {
				name = shortName(a.Name)
			}
			resources = append(resources, p.resource(kind.Type, a.Name, name, a.Location, a.Labels, a.Created))
		}
	})
	if err == nil {
		links := newParentLinks()
		p.findParents(ctx, resources, links)
		linkParents(resources, links)
		log.Debug("GCP: %d resource(s) in project %s", len(resources), p.project)
		return resources, nil
	}
	log.Error("GCP: Cloud Asset Inventory search failed in project %s, listing instances, disks and buckets only: %v", p.project, err)
	direct, directErr := p.listDirect(ctx)
	searchErr := provider.NewProviderError(providerName, "search_all_resources", p.project,
		fmt.Errorf("%w (enable cloudasset.googleapis.com and grant cloudasset.assets.searchAllResources; only instances, disks and buckets were scanned)", err))
	return direct, errors.Join(searchErr, directErr)
}

// listDirect lists the Compute Engine instances and disks and the Cloud
// Storage buckets with their own APIs. A type or location that cannot be read
// makes the result partial; the others are still returned.
func (p *Provider) listDirect(ctx context.Context) ([]types.Resource, error) {
	var resources []types.Resource
	var errs []error
	links := newParentLinks()
	for _, resourceType := range slices.Sorted(maps.Keys(computeKinds)) {
		unreachable, err := p.compute.List(ctx, p.project, computeKinds[resourceType], func(l labeled) {
			if p.inScope(l.Ref.region()) {
				resources = append(resources, p.computeResource(resourceType, l))
				if l.Ref.Kind == kindDisks {
					links.addDisk(p.project, l)
				}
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
	linkParents(resources, links)
	log.Debug("GCP: %d resource(s) in project %s", len(resources), p.project)
	return resources, errors.Join(errs...)
}

// locationRegion is the region of a location: the region of a zone, else the
// location itself (a region, global, or a multi-region such as eu).
func locationRegion(location string) string {
	if zonePattern.MatchString(location) {
		return zoneRegion(location)
	}
	return location
}

var zonePattern = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]+-[a-z]$`)

// inScope reports whether a region is one of the configured regions. A
// multi-region or dual-region location (eu, nam4) or global matches none.
func (p *Provider) inScope(region string) bool {
	return len(p.regions) == 0 || slices.Contains(p.regions, region)
}

func (p *Provider) computeResource(resourceType string, l labeled) types.Resource {
	return p.resource(resourceType, computeID(p.project, l.Ref), l.Ref.Name, l.Ref.Location, l.Labels, l.Created)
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

// Hosts of the full resource names tagctl writes through their own APIs.
const (
	computeHost = "compute.googleapis.com"
	storageHost = "storage.googleapis.com"
)

// bucketID is the full resource name of a bucket: //storage.googleapis.com/<name>.
func bucketID(name string) string { return "//" + storageHost + "/" + name }

// parseBucketID splits a bucketID.
func parseBucketID(id string) (string, error) {
	host, name, ok := fullName(id)
	if !ok || host != storageHost || strings.Contains(name, "/") {
		return "", fmt.Errorf("invalid bucket id %q, want //%s/<name>", id, storageHost)
	}
	return name, nil
}

// computeID is the full resource name of a Compute Engine resource:
// //compute.googleapis.com/projects/<project>/zones/<zone>/instances/<name>.
func computeID(project string, ref computeRef) string {
	return "//" + computeHost + "/projects/" + project + "/" + ref.String()
}

// resourceTypeOf infers the type from a full resource name, for ApplyTags.
func resourceTypeOf(id string) string {
	host, rest, ok := fullName(id)
	switch {
	case !ok:
		return ""
	case host == storageHost:
		return ResourceTypeBucket
	case host == computeHost && strings.Contains(rest, "/"+kindDisks+"/"):
		return ResourceTypeDisk
	case host == computeHost && strings.Contains(rest, "/"+kindInstances+"/"):
		return ResourceTypeInstance
	default:
		return ""
	}
}

// ApplyTags sets labels on the resource with that id.
func (p *Provider) ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error {
	resourceType := resourceTypeOf(resourceID)
	if resourceType == "" {
		return provider.NewProviderError(providerName, "set_labels", resourceID,
			fmt.Errorf("invalid id %q, want the full resource name of an instance, disk or bucket", resourceID))
	}
	return p.TagResource(ctx, types.Resource{ID: resourceID, Type: resourceType}, tags)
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
		err = p.updateOtherLabels(ctx, r, set, remove)
	}
	if err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	return nil
}

// updateOtherLabels writes the labels of a catalog type through its REST API.
func (p *Provider) updateOtherLabels(ctx context.Context, r types.Resource, set map[string]string, remove []string) error {
	kind, ok := kindOfType(r.Type)
	if !ok || p.labels == nil {
		return fmt.Errorf("resource type %q cannot be labelled by tagctl", r.Type)
	}
	if err := checkWritableName(r.ID); err != nil {
		return err
	}
	if err := p.checkProject(r.ID); err != nil {
		return err
	}
	return p.labels.Update(ctx, kind, r.ID, set, remove)
}

// checkProject refuses a resource of another project, so a plan cannot
// write somewhere the scan did not look. The resource must sit under
// projects/<project>; a project is addressed by its number, which must be
// this project's.
func (p *Provider) checkProject(id string) error {
	_, path, ok := fullName(id)
	if !ok {
		return fmt.Errorf("invalid id %q, want a full resource name", id)
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] != "projects" {
		return fmt.Errorf("invalid id %q, want a resource under projects/%s", id, p.project)
	}
	if parts[1] == p.project {
		return nil
	}
	if numericProject.MatchString(parts[1]) {
		if number, err := p.number(); err != nil {
			return err
		} else if number != "" && parts[1] == number {
			return nil
		}
	}
	return fmt.Errorf("%s is not in project %s", id, p.project)
}

// number is the project's number, "" when the provider cannot resolve one.
func (p *Provider) number() (string, error) {
	if p.projectNumber == nil {
		return "", nil
	}
	return p.projectNumber()
}

var numericProject = regexp.MustCompile(`^[0-9]+$`)

// checkWritableName refuses a resource name that could change where a write
// goes once it is put in a URL: characters that end the path or carry
// credentials (? # % @ \), whitespace and control characters, and empty, "."
// or ".." segments. Names tagctl scans never hold them; a crafted plan might.
func checkWritableName(id string) error {
	host, rest, ok := fullName(id)
	if !ok {
		return fmt.Errorf("invalid id %q, want a full resource name", id)
	}
	if strings.ContainsAny(id, "?#%@\\") || strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("invalid id %q: it holds a character no resource name has", id)
	}
	if !strings.HasSuffix(host, ".googleapis.com") || strings.ContainsAny(host, ":") {
		return fmt.Errorf("invalid id %q: the service %q is not a Google API", id, host)
	}
	for seg := range strings.SplitSeq(rest, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid id %q: empty, . or .. path segment", id)
		}
	}
	// Regional services put the location in the host name.
	if location := locationOf(rest); location != "" && !locationPattern.MatchString(location) {
		return fmt.Errorf("invalid id %q: location %q is not a GCP location", id, location)
	}
	return nil
}
func (p *Provider) updateComputeLabels(ctx context.Context, id, kind string, set map[string]string, remove []string) error {
	ref, err := parseComputeRef(id, kind)
	if err != nil {
		return err
	}
	// The calls address p.project: an id of another project would write to
	// the resource of the same name here.
	if err = p.checkProject(id); err != nil {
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
	// Bucket names are global: the id names no project, so the bucket's own
	// project number is checked against this project's.
	number, err := p.number()
	if err != nil {
		return err
	}
	if number != "" && current.ProjectNumber != "" && current.ProjectNumber != number {
		return fmt.Errorf("bucket %s is in project number %s, not in project %s", name, current.ProjectNumber, p.project)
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

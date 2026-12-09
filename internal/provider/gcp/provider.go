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

	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/option"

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
)

// Provider implements provider.Provider for one Google Cloud project.
type Provider struct {
	project string
	regions []string
	compute computeAPI

	// identity and via describe the credentials in use, for Target.
	identity string
	via      string
}

// New connects to one project with Application Default Credentials.
func New(ctx context.Context, account config.GCPAccount) (*Provider, error) {
	creds, err := findCredentials(ctx)
	if err != nil {
		return nil, err
	}
	project := resolveProject(account.Project, creds.project)
	if project == "" {
		return nil, provider.NewProviderError(providerName, "resolve_project", "",
			errors.New("no project: set project in clouds.gcp, or GOOGLE_CLOUD_PROJECT, or 'gcloud config set project'"))
	}

	svc, err := compute.NewService(ctx, option.WithTokenSource(creds.tokens), option.WithUserAgent("tagctl"))
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_compute_client", project, err)
	}
	p := NewWithClients(project, account.Regions, restCompute{svc: svc})
	p.identity, p.via = creds.identity, creds.via
	log.Info("GCP: Connected to project %s as %s (%s)", project, creds.identity, creds.via)
	return p, nil
}

// NewWithClients builds a provider over the given API clients, for tests.
func NewWithClients(project string, regions []string, computeClient computeAPI) *Provider {
	return &Provider{project: project, regions: regions, compute: computeClient}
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

// ListResources lists the labelled resource types of the project. Zones the
// API could not read make the result partial.
func (p *Provider) ListResources(ctx context.Context) ([]types.Resource, error) {
	var resources []types.Resource
	unreachable, err := p.compute.ListInstances(ctx, p.project, func(inst instance) {
		if p.inScope(inst.Zone) {
			resources = append(resources, p.instanceResource(inst))
		}
	})
	if err != nil {
		return resources, provider.NewProviderError(providerName, "list_instances", p.project, err)
	}
	if len(unreachable) > 0 {
		slices.Sort(unreachable)
		return resources, provider.NewProviderError(providerName, "list_instances", p.project,
			fmt.Errorf("zones not read: %s", strings.Join(unreachable, ", ")))
	}
	log.Debug("GCP: %d resource(s) in project %s", len(resources), p.project)
	return resources, nil
}

// inScope reports whether a zone is in one of the configured regions.
func (p *Provider) inScope(zone string) bool {
	return len(p.regions) == 0 || slices.Contains(p.regions, zoneRegion(zone))
}

func (p *Provider) instanceResource(inst instance) types.Resource {
	r := types.Resource{
		ID:       instanceID(inst.Zone, inst.Name),
		Name:     inst.Name,
		Type:     ResourceTypeInstance,
		Region:   inst.Zone,
		Account:  p.project,
		Provider: providerName,
		Tags:     maps.Clone(inst.Labels),
	}
	if r.Tags == nil {
		r.Tags = map[string]string{}
	}
	if created, err := time.Parse(time.RFC3339, inst.Created); err == nil {
		r.CreatedAt = &created
	}
	return r
}

// instanceID is the resource id of an instance: zones/<zone>/instances/<name>.
func instanceID(zone, name string) string { return "zones/" + zone + "/instances/" + name }

// parseInstanceID splits an instanceID.
func parseInstanceID(id string) (zone, name string, err error) {
	parts := strings.Split(id, "/")
	if len(parts) != 4 || parts[0] != "zones" || parts[2] != "instances" || parts[1] == "" || parts[3] == "" {
		return "", "", fmt.Errorf("invalid instance id %q, want zones/<zone>/instances/<name>", id)
	}
	return parts[1], parts[3], nil
}

// ApplyTags sets labels on the resource with that id.
func (p *Provider) ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error {
	return p.TagResource(ctx, types.Resource{ID: resourceID, Type: ResourceTypeInstance}, tags)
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

// updateLabels reads the current labels and their fingerprint, merges the
// change and writes the result. GCP replaces the whole label map and rejects
// a stale fingerprint, so a concurrent edit fails instead of being lost.
func (p *Provider) updateLabels(ctx context.Context, r types.Resource, set map[string]string, remove []string) error {
	if r.Type != ResourceTypeInstance {
		return provider.NewProviderError(providerName, "set_labels", r.ID,
			fmt.Errorf("resource type %q cannot be labelled by tagctl", r.Type))
	}
	zone, name, err := parseInstanceID(r.ID)
	if err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	current, err := p.compute.GetInstance(ctx, p.project, zone, name)
	if err != nil {
		return provider.NewProviderError(providerName, "get_instance", r.ID, err)
	}
	merged := mergeLabels(current.Labels, set, remove)
	if err = validateLabels(merged); err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	if maps.Equal(merged, current.Labels) {
		return nil
	}
	if err = p.compute.SetInstanceLabels(ctx, p.project, zone, name, merged, current.Fingerprint); err != nil {
		return provider.NewProviderError(providerName, "set_labels", r.ID, err)
	}
	return nil
}

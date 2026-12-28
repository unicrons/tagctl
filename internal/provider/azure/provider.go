// Package azure provides Azure resource discovery and tagging through Azure
// Resource Manager: one listing call returns every resource type with its
// tags, and the Tags API writes them on any resource.
package azure

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// providerName identifies this provider in resources and errors.
const providerName = "azure"

// Provider implements provider.Provider for one Azure subscription.
type Provider struct {
	subscription   string
	locations      []string
	resourceGroups []string
	arm            armAPI

	// permissions backs CheckAccess.
	permissions permissionLister

	// identity and via describe the credentials in use, for Target.
	identity string
	via      string
}

// clientOptions are the options every ARM client is built with; tests point
// them at a local server.
var clientOptions = func() *arm.ClientOptions {
	return &arm.ClientOptions{ClientOptions: policy.ClientOptions{Telemetry: policy.TelemetryOptions{ApplicationID: "tagctl"}}}
}

// New connects to one subscription with the Azure credential chain.
func New(ctx context.Context, account config.AzureAccount) (*Provider, error) {
	subscription, err := resolveSubscription(account.Subscription)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "resolve_subscription", "", err)
	}
	creds, err := findCredentials(ctx, account)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "authenticate", subscription, err)
	}
	client, err := newRestARM(subscription, creds.cred, clientOptions())
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_client", subscription, err)
	}
	permissions, err := newRestPermissions(creds.cred, clientOptions())
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_client", subscription, err)
	}
	p := NewWithClient(subscription, account.Locations, account.ResourceGroups, client)
	p.permissions = permissions
	p.identity, p.via = creds.identity, creds.via
	log.Info("Azure: Connected to subscription %s as %s (%s)", subscription, creds.identity, creds.via)
	return p, nil
}

// NewWithClient builds a provider over the given ARM client, for tests.
func NewWithClient(subscription string, locations, resourceGroups []string, client armAPI) *Provider {
	return &Provider{subscription: subscription, locations: locations, resourceGroups: resourceGroups, arm: client}
}

// Name returns "azure".
func (p *Provider) Name() string { return providerName }

// AccountID returns the subscription id, so apply routes changes to this
// subscription.
func (p *Provider) AccountID() string { return p.subscription }

// Target describes the identity and the locations covered.
func (p *Provider) Target() provider.Target {
	return provider.Target{
		Provider:  providerName,
		Account:   p.subscription,
		Identity:  p.identity,
		Via:       p.via,
		Scope:     p.locations,
		ScopeKind: provider.ScopeRegions,
	}
}

// ListResources lists the resource groups and every resource of the
// subscription, or of the configured resource groups, with their tags. A
// call that fails makes the result partial; what was listed is still returned.
func (p *Provider) ListResources(ctx context.Context) ([]types.Resource, error) {
	var resources []types.Resource
	var errs []error
	managedBy := map[string]string{}
	add := func(r armResource) {
		if r.ID != "" && p.inScope(r.Location) {
			resources = append(resources, p.resource(r))
			if r.ManagedBy != "" {
				managedBy[strings.ToLower(r.ID)] = r.ManagedBy
			}
		}
	}

	found := map[string]bool{}
	err := p.arm.ListResourceGroups(ctx, func(g armResource) {
		if p.wantGroup(g.Name) {
			found[strings.ToLower(g.Name)] = true
			add(g)
		}
	})
	if err != nil {
		errs = append(errs, provider.NewProviderError(providerName, "list_resource_groups", p.subscription, err))
	}

	if len(p.resourceGroups) == 0 {
		if err = p.arm.ListResources(ctx, "", add); err != nil {
			errs = append(errs, provider.NewProviderError(providerName, "list_resources", p.subscription, err))
		}
	}
	for _, group := range p.resourceGroups {
		if err == nil && !found[strings.ToLower(group)] {
			errs = append(errs, provider.NewProviderError(providerName, "list_resources", p.subscription,
				fmt.Errorf("resource group %q not found", group)))
			continue
		}
		if listErr := p.arm.ListResources(ctx, group, add); listErr != nil {
			errs = append(errs, provider.NewProviderError(providerName, "list_resources", group, listErr))
		}
	}
	linkParents(resources, managedBy)
	log.Debug("Azure: %d resource(s) in subscription %s", len(resources), p.subscription)
	return resources, errors.Join(errs...)
}

// inScope reports whether a location is one of the configured locations.
// Resources without a location (global) match only when none is configured.
func (p *Provider) inScope(location string) bool {
	return len(p.locations) == 0 || slices.Contains(p.locations, location)
}

// wantGroup reports whether a resource group is one of the configured ones;
// Azure compares their names ignoring case.
func (p *Provider) wantGroup(name string) bool {
	return len(p.resourceGroups) == 0 || slices.ContainsFunc(p.resourceGroups, func(g string) bool { return strings.EqualFold(g, name) })
}

func (p *Provider) resource(r armResource) types.Resource {
	tags := maps.Clone(r.Tags)
	if tags == nil {
		tags = map[string]string{}
	}
	return types.Resource{
		ID:        r.ID,
		Name:      r.Name,
		Type:      resourceType(r.Type),
		Region:    r.Location,
		Account:   p.subscription,
		Provider:  providerName,
		Tags:      tags,
		CreatedAt: r.Created,
	}
}

// ApplyTags sets tags on the resource with that ARM id.
func (p *Provider) ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error {
	return p.TagResource(ctx, types.Resource{ID: resourceID}, tags)
}

// TagResource sets tags on a resource, keeping the others. A name that only
// differs in case from an existing tag replaces it, since Azure compares tag
// names ignoring case and a merge would keep the old spelling.
func (p *Provider) TagResource(ctx context.Context, r types.Resource, tags map[string]string) error {
	if err := validateTags(tags); err != nil {
		return provider.NewProviderError(providerName, "set_tags", r.ID, err)
	}
	if err := p.checkScope(r.ID); err != nil {
		return provider.NewProviderError(providerName, "set_tags", r.ID, err)
	}
	current, err := p.arm.GetTags(ctx, r.ID)
	if err != nil {
		return provider.NewProviderError(providerName, "get_tags", r.ID, err)
	}
	change, err := planSet(current, tags)
	if err != nil {
		return provider.NewProviderError(providerName, "set_tags", r.ID, err)
	}
	switch {
	case change == nil:
		return nil
	case change.replace != nil:
		err = p.arm.UpdateTags(ctx, r.ID, armresources.TagsPatchOperationReplace, change.replace)
	default:
		err = p.arm.UpdateTags(ctx, r.ID, armresources.TagsPatchOperationMerge, change.merge)
	}
	if err != nil {
		return provider.NewProviderError(providerName, "set_tags", r.ID, err)
	}
	return nil
}

// RemoveTags deletes tags from a resource; a missing name is not an error.
func (p *Provider) RemoveTags(ctx context.Context, r types.Resource, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	if err := p.checkScope(r.ID); err != nil {
		return provider.NewProviderError(providerName, "remove_tags", r.ID, err)
	}
	current, err := p.arm.GetTags(ctx, r.ID)
	if err != nil {
		return provider.NewProviderError(providerName, "get_tags", r.ID, err)
	}
	gone := planRemove(current, keys)
	if len(gone) == 0 {
		return nil
	}
	if err = p.arm.UpdateTags(ctx, r.ID, armresources.TagsPatchOperationDelete, gone); err != nil {
		return provider.NewProviderError(providerName, "remove_tags", r.ID, err)
	}
	return nil
}

// checkScope refuses an id outside this subscription, or outside the
// configured resource groups, so a plan cannot write somewhere the scan did
// not look. The id goes into the request path unescaped, so one that could
// move the path (.., ?, #, %, empty segments, whitespace) is refused before
// it is parsed.
func (p *Provider) checkScope(id string) error {
	if strings.ContainsAny(id, "?#%\\") || strings.Contains(id, "//") ||
		strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("invalid resource id %q", id)
	}
	for seg := range strings.SplitSeq(strings.TrimPrefix(id, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid resource id %q", id)
		}
	}
	parsed, err := arm.ParseResourceID(id)
	if err != nil {
		return fmt.Errorf("invalid resource id %q: %w", id, err)
	}
	if !strings.EqualFold(parsed.SubscriptionID, p.subscription) {
		return fmt.Errorf("not a resource of subscription %s", p.subscription)
	}
	if parsed.ResourceGroupName != "" && !p.wantGroup(parsed.ResourceGroupName) {
		return fmt.Errorf("not in the resource groups configured for subscription %s", p.subscription)
	}
	return nil
}

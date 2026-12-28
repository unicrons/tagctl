package azure

import (
	"context"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"
)

// armResource is what tagctl reads of a resource or a resource group.
type armResource struct {
	ID       string
	Name     string
	Type     string
	Location string
	Tags     map[string]string
	Created  *time.Time
	// ManagedBy is the id of the resource that manages this one: the VM of
	// an attached managed disk.
	ManagedBy string
}

// armAPI is the part of Azure Resource Manager tagctl uses, for one
// subscription; restARM implements it, tests fake it.
type armAPI interface {
	// ListResources calls each for every resource of the subscription, or of
	// one resource group when group is set.
	ListResources(ctx context.Context, group string, each func(armResource)) error
	// ListResourceGroups calls each for every resource group.
	ListResourceGroups(ctx context.Context, each func(armResource)) error
	// GetTags returns the tags of the resource or group with that id.
	GetTags(ctx context.Context, scope string) (map[string]string, error)
	// UpdateTags patches the tags of a scope with a Merge, Replace or Delete.
	UpdateTags(ctx context.Context, scope string, op armresources.TagsPatchOperation, tags map[string]string) error
}

// restARM implements armAPI with the armresources clients.
type restARM struct {
	resources *armresources.Client
	groups    *armresources.ResourceGroupsClient
	tags      *armresources.TagsClient
}

func newRestARM(subscription string, cred azcore.TokenCredential, opts *arm.ClientOptions) (*restARM, error) {
	factory, err := armresources.NewClientFactory(subscription, cred, opts)
	if err != nil {
		return nil, err
	}
	return &restARM{resources: factory.NewClient(), groups: factory.NewResourceGroupsClient(), tags: factory.NewTagsClient()}, nil
}

// createdTime asks ARM for the creation time, which it leaves out otherwise.
var createdTime = "createdTime"

func (r *restARM) ListResources(ctx context.Context, group string, each func(armResource)) error {
	if group != "" {
		pager := r.resources.NewListByResourceGroupPager(group, &armresources.ClientListByResourceGroupOptions{Expand: &createdTime})
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, res := range page.Value {
				each(fromGeneric(res))
			}
		}
		return nil
	}
	pager := r.resources.NewListPager(&armresources.ClientListOptions{Expand: &createdTime})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, res := range page.Value {
			each(fromGeneric(res))
		}
	}
	return nil
}

func (r *restARM) ListResourceGroups(ctx context.Context, each func(armResource)) error {
	pager := r.groups.NewListPager(nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, g := range page.Value {
			if g == nil {
				continue
			}
			each(armResource{
				ID: deref(g.ID), Name: deref(g.Name), Type: "Microsoft.Resources/resourceGroups",
				Location: normalizeLocation(deref(g.Location)), Tags: tagValues(g.Tags),
			})
		}
	}
	return nil
}

func (r *restARM) GetTags(ctx context.Context, scope string) (map[string]string, error) {
	resp, err := r.tags.GetAtScope(ctx, scope, nil)
	if err != nil {
		return nil, err
	}
	if resp.Properties == nil {
		return map[string]string{}, nil
	}
	return tagValues(resp.Properties.Tags), nil
}

func (r *restARM) UpdateTags(ctx context.Context, scope string, op armresources.TagsPatchOperation, tags map[string]string) error {
	body := make(map[string]*string, len(tags))
	for name, value := range tags {
		body[name] = &value
	}
	_, err := r.tags.UpdateAtScope(ctx, scope, armresources.TagsPatchResource{
		Operation:  &op,
		Properties: &armresources.Tags{Tags: body},
	}, nil)
	return err
}

func fromGeneric(res *armresources.GenericResourceExpanded) armResource {
	if res == nil {
		return armResource{}
	}
	return armResource{
		ID: deref(res.ID), Name: deref(res.Name), Type: deref(res.Type),
		Location: normalizeLocation(deref(res.Location)), Tags: tagValues(res.Tags), Created: res.CreatedTime,
		ManagedBy: deref(res.ManagedBy),
	}
}

// normalizeLocation turns "West Europe" into westeurope, the form ARM ids and
// the CLI use.
func normalizeLocation(location string) string {
	return strings.ToLower(strings.ReplaceAll(location, " ", ""))
}

func tagValues(tags map[string]*string) map[string]string {
	out := make(map[string]string, len(tags))
	for name, value := range tags {
		out[name] = deref(value)
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

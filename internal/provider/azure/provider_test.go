package azure

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

const sub = testSubscription

func rid(group, kind, name string) string {
	return "/subscriptions/" + sub + "/resourceGroups/" + group + "/providers/" + kind + "/" + name
}

func gid(group string) string { return "/subscriptions/" + sub + "/resourceGroups/" + group }

// update is one UpdateTags call.
type update struct {
	scope string
	op    armresources.TagsPatchOperation
	tags  map[string]string
}

// fakeARM serves resources and tags from memory.
type fakeARM struct {
	groups    []armResource
	resources map[string][]armResource // by group name
	tags      map[string]map[string]string
	listErr   error
	groupErr  error
	updateErr error
	updates   []update
	listed    []string
}

func (f *fakeARM) ListResources(_ context.Context, group string, each func(armResource)) error {
	f.listed = append(f.listed, group)
	if f.listErr != nil {
		return f.listErr
	}
	for _, g := range slices.Sorted(maps.Keys(f.resources)) {
		if group == "" || strings.EqualFold(g, group) {
			for _, r := range f.resources[g] {
				each(r)
			}
		}
	}
	return nil
}

func (f *fakeARM) ListResourceGroups(_ context.Context, each func(armResource)) error {
	if f.groupErr != nil {
		return f.groupErr
	}
	for _, g := range f.groups {
		each(g)
	}
	return nil
}

func (f *fakeARM) GetTags(_ context.Context, scope string) (map[string]string, error) {
	tags, ok := f.tags[scope]
	if !ok {
		return nil, errors.New("ResourceNotFound")
	}
	return maps.Clone(tags), nil
}

func (f *fakeARM) UpdateTags(_ context.Context, scope string, op armresources.TagsPatchOperation, tags map[string]string) error {
	f.updates = append(f.updates, update{scope, op, maps.Clone(tags)})
	return f.updateErr
}

var vmID = rid("rg-web", "Microsoft.Compute/virtualMachines", "vm-web")

func testARM() *fakeARM {
	return &fakeARM{
		groups: []armResource{
			{ID: gid("rg-web"), Name: "rg-web", Type: "Microsoft.Resources/resourceGroups", Location: "westeurope", Tags: map[string]string{"env": "prod"}},
			{ID: gid("rg-data"), Name: "rg-data", Type: "Microsoft.Resources/resourceGroups", Location: "eastus"},
		},
		resources: map[string][]armResource{
			"rg-web": {
				{ID: vmID, Name: "vm-web", Type: "Microsoft.Compute/virtualMachines", Location: "westeurope", Tags: map[string]string{"owner": "web"}},
				{ID: rid("rg-web", "Microsoft.Network/dnsZones", "example.com"), Name: "example.com", Type: "Microsoft.Network/dnsZones", Location: "global"},
			},
			"rg-data": {
				{ID: rid("rg-data", "Microsoft.Storage/storageAccounts", "stdata"), Name: "stdata", Type: "Microsoft.Storage/storageAccounts", Location: "eastus"},
			},
		},
		tags: map[string]map[string]string{vmID: {"owner": "web", "env": "prod"}},
	}
}

func ids(resources []types.Resource) []string {
	out := make([]string, len(resources))
	for i, r := range resources {
		out[i] = r.Name + ":" + r.Type
	}
	slices.Sort(out)
	return out
}

func TestListResources(t *testing.T) {
	tests := []struct {
		name              string
		locations, groups []string
		want              []string
	}{
		{"whole subscription", nil, nil, []string{
			"example.com:azurerm_dns_zone", "rg-data:azurerm_resource_group", "rg-web:azurerm_resource_group",
			"stdata:azurerm_storage_account", "vm-web:azurerm_virtual_machine",
		}},
		{"one location", []string{"westeurope"}, nil, []string{"rg-web:azurerm_resource_group", "vm-web:azurerm_virtual_machine"}},
		{"one resource group, any case", nil, []string{"RG-DATA"}, []string{"rg-data:azurerm_resource_group", "stdata:azurerm_storage_account"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewWithClient(sub, tt.locations, tt.groups, testARM())
			resources, err := p.ListResources(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(resources); !slices.Equal(got, tt.want) {
				t.Errorf("resources = %v\nwant        %v", got, tt.want)
			}
			for _, r := range resources {
				if r.Provider != providerName || r.Account != sub || r.Tags == nil || !strings.HasPrefix(r.ID, "/subscriptions/") {
					t.Errorf("resource = %+v", r)
				}
			}
		})
	}
}

func TestListResources_MissingGroupAndErrorsArePartial(t *testing.T) {
	p := NewWithClient(sub, nil, []string{"rg-web", "rg-gone"}, testARM())
	resources, err := p.ListResources(context.Background())
	if err == nil || !strings.Contains(err.Error(), `resource group "rg-gone" not found`) {
		t.Errorf("error = %v", err)
	}
	if len(resources) != 3 {
		t.Errorf("resources = %v, want rg-web and its two resources next to the error", ids(resources))
	}

	f := testARM()
	f.listErr = errors.New("AuthorizationFailed")
	resources, err = NewWithClient(sub, nil, nil, f).ListResources(context.Background())
	if !errors.Is(err, f.listErr) || len(resources) != 2 {
		t.Errorf("ListResources() = %v, %v, want the groups and the error", ids(resources), err)
	}
	var perr *provider.ProviderError
	if !errors.As(err, &perr) || perr.Provider != providerName {
		t.Errorf("error = %v, want a ProviderError", err)
	}
}

func TestTagResource(t *testing.T) {
	tests := []struct {
		name string
		set  map[string]string
		want []update
	}{
		{"merge only the difference", map[string]string{"owner": "platform@company.com", "env": "prod"},
			[]update{{vmID, armresources.TagsPatchOperationMerge, map[string]string{"owner": "platform@company.com"}}}},
		{"nothing to change", map[string]string{"owner": "web"}, nil},
		{"a new spelling replaces", map[string]string{"Env": "prod"},
			[]update{{vmID, armresources.TagsPatchOperationReplace, map[string]string{"owner": "web", "Env": "prod"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testARM()
			if err := NewWithClient(sub, nil, nil, f).ApplyTags(context.Background(), vmID, tt.set); err != nil {
				t.Fatal(err)
			}
			if len(f.updates) != len(tt.want) {
				t.Fatalf("updates = %+v, want %+v", f.updates, tt.want)
			}
			for i, u := range tt.want {
				if f.updates[i].scope != u.scope || f.updates[i].op != u.op || !maps.Equal(f.updates[i].tags, u.tags) {
					t.Errorf("update %d = %+v, want %+v", i, f.updates[i], u)
				}
			}
		})
	}
}

func TestTagResource_Refusals(t *testing.T) {
	for name, tt := range map[string]struct {
		id   string
		tags map[string]string
		want string
	}{
		"invalid name":          {vmID, map[string]string{"a/b": "x"}, "Azure refuses"},
		"other subscription":    {"/subscriptions/99999999-0000-0000-0000-000000000000/resourceGroups/x", map[string]string{"a": "b"}, "not a resource of subscription"},
		"resource not readable": {rid("rg-web", "Microsoft.Compute/disks", "gone"), map[string]string{"a": "b"}, "ResourceNotFound"},
	} {
		t.Run(name, func(t *testing.T) {
			f := testARM()
			err := NewWithClient(sub, nil, nil, f).ApplyTags(context.Background(), tt.id, tt.tags)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if len(f.updates) != 0 {
				t.Errorf("updates = %+v, want none", f.updates)
			}
		})
	}

	f := testARM()
	f.updateErr = errors.New("Conflict")
	if err := NewWithClient(sub, nil, nil, f).ApplyTags(context.Background(), vmID, map[string]string{"x": "y"}); !errors.Is(err, f.updateErr) {
		t.Errorf("error = %v, want the API error", err)
	}
}

func TestRemoveTags(t *testing.T) {
	f := testARM()
	p := NewWithClient(sub, nil, nil, f)
	if err := p.RemoveTags(context.Background(), types.Resource{ID: vmID}, []string{"env", "Owner", "missing"}); err != nil {
		t.Fatal(err)
	}
	if len(f.updates) != 1 || f.updates[0].op != armresources.TagsPatchOperationDelete || !maps.Equal(f.updates[0].tags, map[string]string{"env": "prod"}) {
		t.Errorf("updates = %+v, want one Delete of env=prod", f.updates)
	}

	f = testARM()
	if err := NewWithClient(sub, nil, nil, f).RemoveTags(context.Background(), types.Resource{ID: vmID}, []string{"missing"}); err != nil || len(f.updates) != 0 {
		t.Errorf("RemoveTags() = %v, updates %+v, want nothing sent", err, f.updates)
	}
	if err := p.RemoveTags(context.Background(), types.Resource{ID: vmID}, nil); err != nil {
		t.Error(err)
	}
}

func TestProviderBasics(t *testing.T) {
	p := NewWithClient(sub, []string{"westeurope"}, nil, testARM())
	p.identity, p.via = "ana@contoso.com", "test chain"
	if p.Name() != "azure" || p.AccountID() != sub {
		t.Errorf("Name/AccountID = %s/%s", p.Name(), p.AccountID())
	}
	target := p.Target()
	if target.Identity != "ana@contoso.com" || target.Account != sub || target.Scope[0] != "westeurope" || target.ScopeKind != provider.ScopeRegions {
		t.Errorf("Target() = %+v", target)
	}
	var _ provider.Describer = p
	var _ provider.ResourceTagger = p
	var _ provider.TagRemover = p
}

func TestNew(t *testing.T) {
	useCredential(t, fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com"})}, nil)
	t.Setenv(subscriptionEnv, "")
	if _, err := New(context.Background(), configAccount("")); err == nil || !strings.Contains(err.Error(), "no subscription") {
		t.Errorf("New() without a subscription = %v", err)
	}
	p, err := New(context.Background(), configAccount(sub))
	if err != nil || p.identity != "ana@contoso.com" || p.AccountID() != sub {
		t.Errorf("New() = %+v, %v", p, err)
	}
	useCredential(t, fakeCred{err: errors.New("expired")}, nil)
	if _, err = New(context.Background(), configAccount(sub)); err == nil || !strings.Contains(err.Error(), "az login") {
		t.Errorf("New() with a failing credential = %v", err)
	}
}

func configAccount(subscription string) config.AzureAccount {
	return config.AzureAccount{Subscription: subscription}
}

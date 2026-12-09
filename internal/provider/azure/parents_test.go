package azure

import (
	"context"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func identity(r types.Resource) string { return r.Identity() }

func TestListResources_Parents(t *testing.T) {
	f := testARM()
	diskID := rid("rg-web", "Microsoft.Compute/disks", "vm-web_os")
	f.resources["rg-web"] = append(f.resources["rg-web"],
		armResource{ID: diskID, Name: "vm-web_os", Type: "Microsoft.Compute/disks", Location: "westeurope", ManagedBy: strings.ToUpper(vmID)},
		armResource{ID: rid("rg-web", "Microsoft.Compute/disks", "spare"), Name: "spare", Type: "Microsoft.Compute/disks", Location: "westeurope"},
	)
	got, err := NewWithClient(sub, nil, nil, f).ListResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := map[string]types.Resource{}
	for _, res := range got {
		r[res.Name] = res
	}
	group := identity(r["rg-web"])
	if r["vm-web"].Parents[types.RelationResourceGroup] != group || r["vm-web_os"].Parents[types.RelationResourceGroup] != group {
		t.Errorf("resource group parents: %v %v, want %s", r["vm-web"].Parents, r["vm-web_os"].Parents, group)
	}
	if r["vm-web_os"].Parents[types.RelationAttachedInstance] != identity(r["vm-web"]) {
		t.Errorf("disk parents = %v, want the VM", r["vm-web_os"].Parents)
	}
	if _, ok := r["spare"].Parents[types.RelationAttachedInstance]; ok {
		t.Error("an unattached disk has no attached instance")
	}
	if len(r["rg-web"].Parents) != 0 {
		t.Errorf("a resource group has parents %v", r["rg-web"].Parents)
	}
	if r["stdata"].Parents[types.RelationResourceGroup] != identity(r["rg-data"]) {
		t.Errorf("stdata parents = %v", r["stdata"].Parents)
	}
}

func TestResourceGroupID(t *testing.T) {
	for id, want := range map[string]string{
		vmID:                    "/subscriptions/" + sub + "/resourceGroups/rg-web",
		gid("rg"):               "",
		"/subscriptions/" + sub: "",
		"":                      "",
	} {
		if got := resourceGroupID(id); got != want {
			t.Errorf("resourceGroupID(%q) = %q, want %q", id, got, want)
		}
	}
}

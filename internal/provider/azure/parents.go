package azure

import (
	"strings"

	"github.com/unicrons/tagctl/internal/types"
)

// diskType is the type of a managed disk.
const diskType = "azurerm_managed_disk"

// linkParents records in each resource the Identity of its parents that the
// scan also found: the resource group it lives in, and for a managed disk the
// VM it is attached to (its managedBy). ARM ids are compared ignoring case.
func linkParents(resources []types.Resource, managedBy map[string]string) {
	byID := make(map[string]int, len(resources))
	for i, r := range resources {
		byID[strings.ToLower(r.ID)] = i
	}
	link := func(i int, relation, parentID string) {
		j, ok := byID[strings.ToLower(parentID)]
		if !ok || j == i {
			return
		}
		if resources[i].Parents == nil {
			resources[i].Parents = map[string]string{}
		}
		resources[i].Parents[relation] = resources[j].Identity()
	}
	for i, r := range resources {
		if group := resourceGroupID(r.ID); group != "" {
			link(i, types.RelationResourceGroup, group)
		}
		if r.Type == diskType {
			if vm, ok := managedBy[strings.ToLower(r.ID)]; ok {
				link(i, types.RelationAttachedInstance, vm)
			}
		}
	}
}

// resourceGroupID is the id of the resource group an ARM id lives in, or ""
// for a resource group itself or an id outside one.
func resourceGroupID(id string) string {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	if len(parts) <= 4 || !strings.EqualFold(parts[0], "subscriptions") || !strings.EqualFold(parts[2], "resourceGroups") {
		return ""
	}
	return "/" + strings.Join(parts[:4], "/")
}

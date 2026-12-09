package gcp

import "slices"

// permissionSearchAssets searches the resources of a project with Cloud
// Asset Inventory.
const permissionSearchAssets = "cloudasset.assets.searchAllResources"

// Permissions each command needs. permissions/gcp ships them as custom
// roles; TestPermissionRoles_CoverProvider keeps the two in step.
var (
	// scanPermissions search every resource type with Cloud Asset
	// Inventory, and list instances, disks and buckets directly when the
	// search is not available.
	scanPermissions = []string{
		permissionSearchAssets,
		"compute.instances.list",
		"compute.disks.list",
		"storage.buckets.list",
		// The source disk of each snapshot, for rules.inherit.
		"compute.snapshots.list",
	}

	// discoveryPermissions list the projects and folders below an
	// organization or folder; they are granted there, not in a project.
	discoveryPermissions = []string{
		"resourcemanager.folders.list",
		"resourcemanager.projects.list",
	}

	// applyPermissions read the current labels of every catalog type and
	// write them, and wait for Compute Engine operations.
	applyPermissions = catalogApplyPermissions()
)

// operationPermissions wait for the Compute Engine label operations.
var operationPermissions = []string{
	"compute.zoneOperations.get",
	"compute.regionOperations.get",
	"compute.globalOperations.get",
}

// catalogApplyPermissions lists the get and update permission of every
// catalog type, and the operation permissions, sorted.
func catalogApplyPermissions() []string {
	perms := slices.Clone(operationPermissions)
	for _, k := range catalog {
		perms = append(perms, k.Get, k.Update)
	}
	slices.Sort(perms)
	return slices.Compact(perms)
}

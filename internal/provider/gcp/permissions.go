package gcp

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
	}

	// discoveryPermissions list the projects and folders below an
	// organization or folder; they are granted there, not in a project.
	discoveryPermissions = []string{
		"resourcemanager.folders.list",
		"resourcemanager.projects.list",
	}

	// applyPermissions read the current labels and fingerprint, write
	// them, and wait for the operation.
	applyPermissions = []string{
		"compute.instances.get",
		"compute.instances.setLabels",
		"compute.disks.get",
		"compute.disks.setLabels",
		"compute.zoneOperations.get",
		"compute.regionOperations.get",
		"storage.buckets.get",
		"storage.buckets.update",
	}
)

package gcp

// Permissions each command needs. permissions/gcp ships them as custom
// roles; TestPermissionRoles_CoverProvider keeps the two in step.
var (
	// scanPermissions lists the resources and their labels.
	scanPermissions = []string{
		"compute.instances.list",
		"compute.disks.list",
		"storage.buckets.list",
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

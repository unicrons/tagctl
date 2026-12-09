package gcp

// Permissions each command needs. permissions/gcp ships them as custom
// roles; TestPermissionRoles_CoverProvider keeps the two in step.
var (
	// scanPermissions lists the resources and their labels.
	scanPermissions = []string{
		"compute.instances.list",
	}

	// applyPermissions read the current labels and fingerprint, write
	// them, and wait for the operation.
	applyPermissions = []string{
		"compute.instances.get",
		"compute.instances.setLabels",
		"compute.zoneOperations.get",
	}
)

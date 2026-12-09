package azure

// Actions each command needs. permissions/azure ships them as custom roles;
// TestPermissionRoles_CoverProvider keeps the two in step.
var (
	// scanActions list the resources and resource groups with their tags,
	// and the subscription itself for an entry without one.
	scanActions = []string{
		actionReadSubscription,
		actionListResources,
		actionListGroups,
		actionListGroupResources,
	}

	// applyActions read the current tags and write them.
	applyActions = []string{
		actionReadTags,
		actionWriteTags,
	}
)

const (
	actionReadSubscription   = "Microsoft.Resources/subscriptions/read"
	actionListResources      = "Microsoft.Resources/subscriptions/resources/read"
	actionListGroups         = "Microsoft.Resources/subscriptions/resourceGroups/read"
	actionListGroupResources = "Microsoft.Resources/subscriptions/resourceGroups/resources/read"
	actionReadTags           = "Microsoft.Resources/tags/read"
	actionWriteTags          = "Microsoft.Resources/tags/write"
)

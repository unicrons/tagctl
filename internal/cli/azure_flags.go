package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
)

const (
	flagSubscriptionID = "subscription-id"
	flagAzureLocation  = "location"
	flagResourceGroup  = "resource-group"
)

// addAzureFlags registers the Azure flags of scan azure and apply azure.
func addAzureFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringSlice(flagSubscriptionID, nil, "Azure subscription(s) to use instead of clouds.azure (repeatable)")
}

// addAzureScopeFlags registers the flags that narrow scan azure.
func addAzureScopeFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringSlice(flagAzureLocation, nil, "Azure location(s) to scan, such as westeurope (default: every location)")
	f.StringSlice(flagResourceGroup, nil, "resource group(s) to scan (default: the whole subscription)")
}

// azureFlags are the Azure fields set through flags.
type azureFlags struct {
	subscriptions  []string
	locations      []string
	resourceGroups []string
}

func (f azureFlags) set() bool {
	return len(f.subscriptions) > 0 || len(f.locations) > 0 || len(f.resourceGroups) > 0
}

func readAzureFlags(cmd *cobra.Command) azureFlags {
	var flags azureFlags
	f := cmd.Flags()
	flags.subscriptions, _ = f.GetStringSlice(flagSubscriptionID)
	if f.Lookup(flagAzureLocation) != nil {
		flags.locations, _ = f.GetStringSlice(flagAzureLocation)
		flags.resourceGroups, _ = f.GetStringSlice(flagResourceGroup)
	}
	return flags
}

// applyAzureFlags overrides clouds.azure. --subscription-id replaces the
// subscriptions: each gets the settings of the only configured entry, if
// there is one. --location and --resource-group apply to every subscription.
func applyAzureFlags(cfg *config.Config, flags azureFlags) error {
	if !flags.set() {
		return nil
	}
	if len(flags.subscriptions) > 0 {
		var template config.AzureAccount
		switch len(cfg.Clouds.Azure) {
		case 0:
		case 1:
			template = cfg.Clouds.Azure[0]
		default:
			return fmt.Errorf("--%s replaces the subscriptions, but tagctl.yaml configures %d with their own settings; pass the subscriptions there, or use one entry",
				flagSubscriptionID, len(cfg.Clouds.Azure))
		}
		subscriptions := make([]config.AzureAccount, 0, len(flags.subscriptions))
		for _, id := range flags.subscriptions {
			entry := template
			entry.Subscription = id
			entry.Locations = slices.Clone(template.Locations)
			entry.ResourceGroups = slices.Clone(template.ResourceGroups)
			subscriptions = append(subscriptions, entry)
		}
		cfg.Clouds.Azure = subscriptions
	}
	if len(cfg.Clouds.Azure) == 0 {
		// Scope flags alone describe the subscription in AZURE_SUBSCRIPTION_ID.
		cfg.Clouds.Azure = []config.AzureAccount{{}}
	}
	for i := range cfg.Clouds.Azure {
		entry := &cfg.Clouds.Azure[i]
		if len(flags.locations) > 0 {
			entry.Locations = slices.Clone(flags.locations)
		}
		if len(flags.resourceGroups) > 0 {
			entry.ResourceGroups = slices.Clone(flags.resourceGroups)
		}
	}
	return cfg.Validate()
}

// azureLabel names a subscription before connecting.
func azureLabel(account config.AzureAccount) string {
	if account.Subscription == "" {
		return providerAzure + " (default subscription)"
	}
	return providerAzure + " " + account.Subscription
}

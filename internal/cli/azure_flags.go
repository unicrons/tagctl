package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
)

const (
	flagSubscriptionID      = "subscription-id"
	flagAzureLocation       = "location"
	flagResourceGroup       = "resource-group"
	flagTenantID            = "tenant-id"
	flagAzCLIAuth           = "az-cli-auth"
	flagSPEnvAuth           = "sp-env-auth"
	flagBrowserAuth         = "browser-auth"
	flagManagedIdentityAuth = "managed-identity-auth"
)

// azureAuthFlags maps each auth flag to its mode.
var azureAuthFlags = map[string]string{
	flagAzCLIAuth:           config.AzureAuthCLI,
	flagSPEnvAuth:           config.AzureAuthServicePrincipalEnv,
	flagBrowserAuth:         config.AzureAuthBrowser,
	flagManagedIdentityAuth: config.AzureAuthManagedIdentity,
}

// addAzureFlags registers the Azure identity flags.
func addAzureFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringSlice(flagSubscriptionID, nil, "Azure subscription(s) to use instead of clouds.azure (repeatable; default: every subscription the identity can read)")
	f.String(flagTenantID, "", "Entra ID tenant to sign in to (a GUID or a domain); required with --browser-auth")
	f.Bool(flagAzCLIAuth, false, "authenticate with the az login session")
	f.Bool(flagSPEnvAuth, false, "authenticate as the service principal in AZURE_TENANT_ID, AZURE_CLIENT_ID and AZURE_CLIENT_SECRET")
	f.Bool(flagBrowserAuth, false, "authenticate with an interactive login in the browser (needs --tenant-id)")
	f.Bool(flagManagedIdentityAuth, false, "authenticate as the managed identity of the VM, App Service or container")
	cmd.MarkFlagsMutuallyExclusive(flagAzCLIAuth, flagSPEnvAuth, flagBrowserAuth, flagManagedIdentityAuth)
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
	auth           string
	tenantID       string
}

func (f azureFlags) set() bool {
	return len(f.subscriptions) > 0 || len(f.locations) > 0 || len(f.resourceGroups) > 0 || f.auth != "" || f.tenantID != ""
}

func readAzureFlags(cmd *cobra.Command) azureFlags {
	var flags azureFlags
	f := cmd.Flags()
	flags.subscriptions, _ = f.GetStringSlice(flagSubscriptionID)
	flags.tenantID, _ = f.GetString(flagTenantID)
	for name, mode := range azureAuthFlags {
		if on, _ := f.GetBool(name); on {
			flags.auth = mode
		}
	}
	if f.Lookup(flagAzureLocation) != nil {
		flags.locations, _ = f.GetStringSlice(flagAzureLocation)
		flags.resourceGroups, _ = f.GetStringSlice(flagResourceGroup)
	}
	return flags
}

// applyAzureFlags overrides clouds.azure. --subscription-id replaces the
// subscriptions: each gets the settings of the only configured entry, if
// there is one. The other flags apply to every entry: an auth flag replaces
// the mode, and the tenant and managed identity of the entry with it.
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
		// The other flags alone describe every subscription the identity can read.
		cfg.Clouds.Azure = []config.AzureAccount{{}}
	}
	for i := range cfg.Clouds.Azure {
		entry := &cfg.Clouds.Azure[i]
		if flags.auth != "" {
			entry.Auth, entry.TenantID = flags.auth, ""
			if flags.auth != config.AzureAuthManagedIdentity {
				entry.ManagedIdentityClientID = ""
			}
		}
		if flags.tenantID != "" {
			entry.TenantID = flags.tenantID
		}
		if entry.Auth == config.AzureAuthBrowser && entry.TenantID == "" {
			return fmt.Errorf("--%s needs --%s (or tenant_id in the clouds.azure entry)", flagBrowserAuth, flagTenantID)
		}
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
		return providerAzure + " (every subscription)"
	}
	return providerAzure + " " + account.Subscription
}

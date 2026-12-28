package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	azureprovider "github.com/unicrons/tagctl/internal/provider/azure"
	"github.com/unicrons/tagctl/internal/types"
)

const flagCostScope = "scope"

var costAzureCmd = &cobra.Command{
	Use:     "azure",
	Aliases: []string{"az"},
	Short:   "Report the spend your tags fail to account for, from Azure Cost Management",
	Long: `Cost azure reports, per required tag, the actual cost it does and does not
account for, from the Azure Cost Management query API.

The scope is --scope, else cost.azure.scope, else the subscription of the
first clouds.azure entry (or --subscription-id). It can be a subscription, a
resource group, a management group or a billing account. The identity needs
Cost Management Reader (or Reader) there.

Cost Management records the tags a resource carried when the cost was
incurred, and with tag inheritance turned on in Cost Management, those of its
resource group and subscription too.

Examples:
  tagctl cost azure
  tagctl cost azure --scope /providers/Microsoft.Management/managementGroups/platform --trend
  tagctl cost azure --subscription-id 00000000-0000-0000-0000-000000000000 --days 90`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error { return runCostFrom(cmd, azureCost) },
}

func init() {
	addCostFlags(costAzureCmd)
	addAzureFlags(costAzureCmd)
	costAzureCmd.Flags().String(flagCostScope, "", "Cost Management scope, such as /subscriptions/<id> or a management group (default: cost.azure.scope, else the subscription)")
	costCmd.AddCommand(costAzureCmd)
}

// azureCost reads spend from Cost Management.
var azureCost = costSource{cloud: "Azure", changedFlag: changedAzureCostFlag, report: azureCostReport}

// newAzureCostReader is a seam for tests.
var newAzureCostReader = func(ctx context.Context, account config.AzureAccount, scope string) (costReporter, error) {
	return azureprovider.NewCostReader(ctx, account, scope)
}

func azureCostReport(ctx context.Context, cmd *cobra.Command, cfg *config.Config, tags []string, start, end time.Time, granularity types.CostGranularity) (*types.CostReport, error) {
	if err := applyAzureFlags(cfg, readAzureFlags(cmd)); err != nil {
		return nil, err
	}
	scope, _ := cmd.Flags().GetString(flagCostScope)
	if scope == "" {
		scope = cfg.Cost.Azure.Scope
	}
	if scope != "" && !config.ValidAzureCostScope(scope) {
		return nil, fmt.Errorf("--%s %q is not a subscription, resource group, management group or billing account scope", flagCostScope, scope)
	}
	var account config.AzureAccount
	if len(cfg.Clouds.Azure) > 0 {
		account = cfg.Clouds.Azure[0]
	}
	reader, err := newAzureCostReader(ctx, account, scope)
	if err != nil {
		return nil, err
	}
	return reader.CostReport(ctx, tags, start, end, granularity)
}

// changedAzureCostFlag returns the first Azure flag set on the command, or "".
func changedAzureCostFlag(cmd *cobra.Command) string {
	for _, name := range []string{flagSubscriptionID, flagTenantID, flagAzCLIAuth, flagSPEnvAuth, flagBrowserAuth, flagManagedIdentityAuth, flagCostScope} {
		if cmd.Flags().Changed(name) {
			return name
		}
	}
	return ""
}

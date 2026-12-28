package cli

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider/azure"
	"github.com/unicrons/tagctl/internal/types"
)

// discoverAzureSubscriptions lists the subscriptions an entry without one
// stands for; tests replace it.
var discoverAzureSubscriptions = azure.DiscoverSubscriptions

// azureMember is one discovered subscription and the entry to connect with.
type azureMember struct {
	azure.Subscription
	account config.AzureAccount
}

// azureEntries splits clouds.azure into the entries that name a subscription
// and those that stand for every subscription their identity can read.
func azureEntries(cfg *config.Config) (named, every []config.AzureAccount) {
	for _, account := range cfg.Clouds.Azure {
		if account.Subscription == "" {
			every = append(every, account)
		} else {
			named = append(named, account)
		}
	}
	return named, every
}

// azureMembers lists the subscriptions of the entries without one, leaving
// out those another entry names.
func azureMembers(ctx context.Context, cfg *config.Config) ([]azureMember, error) {
	named, every := azureEntries(cfg)
	var members []azureMember
	for _, template := range every {
		subscriptions, err := discoverAzureSubscriptions(ctx, template)
		if err != nil {
			return nil, fmt.Errorf("listing the Azure subscriptions: %w", err)
		}
		for _, s := range subscriptions {
			if slices.ContainsFunc(named, func(acc config.AzureAccount) bool { return strings.EqualFold(acc.Subscription, s.ID) }) {
				log.Info("Providers: Subscription %s is already configured in clouds.azure", s.ID)
				continue
			}
			account := template
			account.Subscription = s.ID
			members = append(members, azureMember{Subscription: s, account: account})
		}
	}
	return members, nil
}

// connectAzureMembers connects to every discovered subscription, a bounded
// number at once; a subscription that fails is returned with its error.
func connectAzureMembers(ctx context.Context, members []azureMember) []connection {
	return connectBounded(len(members), func(i int) connection {
		m := members[i]
		p, err := newAzureProvider(ctx, m.account)
		return connection{label: memberLabel(providerAzure, m.ID, m.Name), providerName: providerAzure, account: m.ID, provider: p, err: err}
	})
}

// limitAzureToPlan turns the entries without a subscription into the
// subscriptions a plan writes to that no entry names, so apply lists no
// subscription and connects to no other. A plan names subscriptions only as
// data: one that is not a GUID is dropped, and with AZURE_SUBSCRIPTION_ID set
// (which limits the scan to it) only that one is kept. The changes of a
// dropped subscription fail, as no provider is connected for them.
func limitAzureToPlan(cfg *config.Config, plan *types.Plan) {
	named, every := azureEntries(cfg)
	if len(every) == 0 {
		return
	}
	only := os.Getenv("AZURE_SUBSCRIPTION_ID")
	var planned []string
	for _, change := range plan.Changes {
		id := change.Resource.Account
		if change.Resource.Provider != providerAzure || id == "" || slices.Contains(planned, id) ||
			slices.ContainsFunc(named, func(acc config.AzureAccount) bool { return strings.EqualFold(acc.Subscription, id) }) {
			continue
		}
		if !config.ValidAzureSubscription(id) || (only != "" && !strings.EqualFold(id, only)) {
			log.Error("Azure: the plan names subscription %q, which this run does not scan; its changes are skipped", id)
			continue
		}
		planned = append(planned, id)
	}
	for _, id := range planned {
		account := every[0]
		account.Subscription = id
		named = append(named, account)
	}
	cfg.Clouds.Azure = named
}

package azure

import (
	"context"
	"os"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armsubscriptions"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
)

// Subscription is one subscription an identity can read.
type Subscription struct {
	ID     string
	Name   string
	Tenant string
}

// subscriptionAPI lists the subscriptions an identity can read; tests fake it.
type subscriptionAPI interface {
	List(ctx context.Context, each func(Subscription)) error
}

// newSubscriptionAPI builds the lister over a credential; tests replace it.
var newSubscriptionAPI = func(cred azcore.TokenCredential) (subscriptionAPI, error) {
	client, err := armsubscriptions.NewClient(cred, clientOptions())
	if err != nil {
		return nil, err
	}
	return restSubscriptions{client: client}, nil
}

// readableStates are the states whose resources can still be read.
var readableStates = []armsubscriptions.SubscriptionState{
	armsubscriptions.SubscriptionStateEnabled,
	armsubscriptions.SubscriptionStateWarned,
	armsubscriptions.SubscriptionStatePastDue,
}

type restSubscriptions struct{ client *armsubscriptions.Client }

func (r restSubscriptions) List(ctx context.Context, each func(Subscription)) error {
	pager := r.client.NewListPager(nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, s := range page.Value {
			if s == nil || s.SubscriptionID == nil {
				continue
			}
			if s.State != nil && !slices.Contains(readableStates, *s.State) {
				log.Debug("Azure: Skipping subscription %s, its state is %s", *s.SubscriptionID, *s.State)
				continue
			}
			each(Subscription{ID: *s.SubscriptionID, Name: deref(s.DisplayName), Tenant: deref(s.TenantID)})
		}
	}
	return nil
}

// DiscoverSubscriptions returns the subscriptions an entry without a
// subscription stands for: the one in AZURE_SUBSCRIPTION_ID when it is set,
// else every enabled subscription the identity can read, sorted by id.
func DiscoverSubscriptions(ctx context.Context, account config.AzureAccount) ([]Subscription, error) {
	if env := os.Getenv(subscriptionEnv); env != "" {
		return []Subscription{{ID: env}}, nil
	}
	creds, err := findCredentials(ctx, account)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "authenticate", "", err)
	}
	api, err := newSubscriptionAPI(creds.cred)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_subscriptions_client", "", err)
	}
	var subscriptions []Subscription
	if err = api.List(ctx, func(s Subscription) { subscriptions = append(subscriptions, s) }); err != nil {
		return nil, provider.NewProviderError(providerName, "list_subscriptions", "", err)
	}
	slices.SortFunc(subscriptions, func(a, b Subscription) int { return strings.Compare(a.ID, b.ID) })
	log.Info("Azure: %s can read %d subscription(s)", creds.identity, len(subscriptions))
	return subscriptions, nil
}

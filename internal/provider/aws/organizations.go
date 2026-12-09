package aws

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
)

// OrganizationAccount is an active member account of an AWS Organization.
type OrganizationAccount struct {
	ID        string
	Name      string
	Partition string
}

// organizationsAPI is the Organizations API OrganizationAccounts uses.
type organizationsAPI interface {
	organizations.ListAccountsAPIClient
	organizations.ListChildrenAPIClient
}

// OrganizationAccounts lists the active accounts of the organization the
// base credentials of org can read (the management account or a delegated
// administrator), filtered by its accounts, exclude_accounts and exclude_ous.
func OrganizationAccounts(ctx context.Context, org cfgpkg.AWSOrganization) ([]OrganizationAccount, error) {
	var opts []func(*config.LoadOptions) error
	if org.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(org.Profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "load_config", "", err)
	}
	cfg = withRetryDefaults(cfg, org.RetriesMaxAttempts)
	cfg.Region = initialRegion(cfg.Region, org.Regions)
	return organizationAccountsFrom(ctx, organizations.NewFromConfig(cfg), org)
}

func organizationAccountsFrom(ctx context.Context, client organizationsAPI, org cfgpkg.AWSOrganization) ([]OrganizationAccount, error) {
	excluded, err := accountsUnder(ctx, client, org.ExcludeOUs)
	if err != nil {
		return nil, err
	}
	for _, id := range org.ExcludeAccounts {
		excluded[id] = true
	}

	var accounts []OrganizationAccount
	paginator := organizations.NewListAccountsPaginator(client, &organizations.ListAccountsInput{})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, provider.NewProviderError(providerName, "list_accounts", "",
				fmt.Errorf("%w (the base identity needs organizations:ListAccounts in the management or a delegated administrator account)", err))
		}
		for _, acc := range page.Accounts {
			id := aws.ToString(acc.Id)
			switch {
			case !accountActive(acc):
				log.Debug("AWS: Skipping organization account %s in state %s", id, acc.State)
			case excluded[id]:
				log.Debug("AWS: Skipping excluded organization account %s", id)
			case len(org.Accounts) > 0 && !slices.Contains(org.Accounts, id):
			default:
				accounts = append(accounts, OrganizationAccount{ID: id, Name: aws.ToString(acc.Name), Partition: arnPartition(aws.ToString(acc.Arn))})
			}
		}
	}

	for _, id := range org.Accounts {
		if !slices.ContainsFunc(accounts, func(a OrganizationAccount) bool { return a.ID == id }) && !excluded[id] {
			log.Error("AWS: Account %s is listed in accounts but is not an active member of the organization", id)
		}
	}
	slices.SortFunc(accounts, func(a, b OrganizationAccount) int { return cmp.Compare(a.ID, b.ID) })
	log.Info("AWS: %d organization account(s) selected", len(accounts))
	return accounts, nil
}

// accountActive reports a member account that can be scanned. State replaced
// the deprecated Status; older answers only carry Status.
func accountActive(acc orgtypes.Account) bool {
	if acc.State != "" {
		return acc.State == orgtypes.AccountStateActive
	}
	return acc.Status == orgtypes.AccountStatusActive
}

// accountsUnder collects every account below the given OUs, nested OUs included.
func accountsUnder(ctx context.Context, client organizationsAPI, ous []string) (map[string]bool, error) {
	accounts := map[string]bool{}
	queue := slices.Clone(ous)
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, childType := range []orgtypes.ChildType{orgtypes.ChildTypeAccount, orgtypes.ChildTypeOrganizationalUnit} {
			paginator := organizations.NewListChildrenPaginator(client, &organizations.ListChildrenInput{ParentId: aws.String(parent), ChildType: childType})
			for paginator.HasMorePages() {
				page, err := paginator.NextPage(ctx)
				if err != nil {
					return nil, provider.NewProviderError(providerName, "list_children", parent, err)
				}
				for _, child := range page.Children {
					if childType == orgtypes.ChildTypeAccount {
						accounts[aws.ToString(child.Id)] = true
					} else {
						queue = append(queue, aws.ToString(child.Id))
					}
				}
			}
		}
	}
	return accounts, nil
}

// arnPartition is the partition of an ARN, the commercial one when it has none.
func arnPartition(s string) string {
	if parsed, err := arn.Parse(s); err == nil {
		return parsed.Partition
	}
	return partitionAWS
}

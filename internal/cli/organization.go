package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/provider/aws"
	"github.com/unicrons/tagctl/internal/types"
)

const (
	flagOrgRole        = "org-role"
	flagAccount        = "account"
	flagExcludeAccount = "exclude-account"
	flagExcludeOU      = "exclude-ou"

	// maxConcurrentAccountInits bounds the member accounts connected at once.
	maxConcurrentAccountInits = 8
)

// organizationAccounts lists the selected member accounts; tests replace it.
var organizationAccounts = aws.OrganizationAccounts

// addOrganizationFlags registers the AWS Organization flags.
func addOrganizationFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.String(flagOrgRole, "", "scan every active account of the AWS Organization through this role name in each")
	f.StringSlice(flagAccount, nil, "with an organization: only these account ids")
	f.StringSlice(flagExcludeAccount, nil, "with an organization: leave these account ids out")
	f.StringSlice(flagExcludeOU, nil, "with an organization: leave out the accounts below these OUs (ou-...)")
}

// organizationFlags are the organization fields set through flags.
type organizationFlags struct {
	roleName                             string
	accounts, excludeAccounts, excludeOU []string
}

func readOrganizationFlags(cmd *cobra.Command) organizationFlags {
	f := cmd.Flags()
	var flags organizationFlags
	flags.roleName, _ = f.GetString(flagOrgRole)
	flags.accounts, _ = f.GetStringSlice(flagAccount)
	flags.excludeAccounts, _ = f.GetStringSlice(flagExcludeAccount)
	flags.excludeOU, _ = f.GetStringSlice(flagExcludeOU)
	return flags
}

// applyOrganizationFlags creates or updates the organization block from the
// flags. With an organization, the AWS identity flags describe its base
// credentials and role instead of a single account: --profile selects the
// base profile and --external-id and friends refine the role of every member;
// --role and --mfa are rejected, the role being named by --org-role.
// It reports whether the organization took the identity flags.
func applyOrganizationFlags(cfg *config.Config, flags organizationFlags, identity config.AWSAccount) (bool, error) {
	filters := len(flags.accounts) > 0 || len(flags.excludeAccounts) > 0 || len(flags.excludeOU) > 0
	if flags.roleName == "" && cfg.Clouds.AWSOrganization == nil {
		if filters {
			return false, fmt.Errorf("--%s, --%s and --%s need an organization: pass --%s or add aws_organization to tagctl.yaml",
				flagAccount, flagExcludeAccount, flagExcludeOU, flagOrgRole)
		}
		return false, nil
	}
	if identity.RoleARN != "" {
		return false, fmt.Errorf("--role names one account; with an organization the role is --%s or aws_organization.role_name", flagOrgRole)
	}
	if identity.MFA {
		return false, errors.New("--mfa cannot find a device for every member account; pass --mfa-serial")
	}

	if cfg.Clouds.AWSOrganization == nil {
		cfg.Clouds.AWSOrganization = &config.AWSOrganization{}
	}
	org := cfg.Clouds.AWSOrganization
	if flags.roleName != "" {
		org.RoleName = flags.roleName
	}
	if len(flags.accounts) > 0 {
		org.Accounts = flags.accounts
	}
	org.ExcludeAccounts = appendNew(org.ExcludeAccounts, flags.excludeAccounts)
	org.ExcludeOUs = appendNew(org.ExcludeOUs, flags.excludeOU)
	if identity.Profile != "" {
		org.Profile = identity.Profile
	}
	if identity.ExternalID != "" {
		org.ExternalID = identity.ExternalID
	}
	if identity.SessionDuration != 0 {
		org.SessionDuration = identity.SessionDuration
	}
	if identity.RoleSessionName != "" {
		org.RoleSessionName = identity.RoleSessionName
	}
	if identity.MFASerial != "" {
		org.MFASerial = identity.MFASerial
	}
	if identity.RetriesMaxAttempts > 0 {
		org.RetriesMaxAttempts = identity.RetriesMaxAttempts
	}
	return true, cfg.Validate()
}

func appendNew(list, add []string) []string {
	for _, v := range add {
		if !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

// limitOrganizationToPlan keeps the member accounts a plan writes to, so
// apply connects to no other account. Without one, the organization is dropped.
func limitOrganizationToPlan(cfg *config.Config, plan *types.Plan) {
	org := cfg.Clouds.AWSOrganization
	if org == nil {
		return
	}
	var accounts []string
	for _, change := range plan.Changes {
		id := change.Resource.Account
		if change.Resource.Provider != providerAWS || slices.Contains(accounts, id) {
			continue
		}
		if len(org.Accounts) == 0 || slices.Contains(org.Accounts, id) {
			accounts = append(accounts, id)
		}
	}
	if len(accounts) == 0 {
		cfg.Clouds.AWSOrganization = nil
		return
	}
	org.Accounts = accounts
}

// member is one account of the organization and its account entry.
type member struct {
	aws.OrganizationAccount
	account config.AWSAccount
}

// organizationMembers lists the member accounts to connect to, leaving out
// those clouds.aws already names through a role.
func organizationMembers(ctx context.Context, cfg *config.Config, regionOverride []string) ([]member, error) {
	org := cfg.Clouds.AWSOrganization
	if org == nil {
		return nil, nil
	}
	accounts, err := organizationAccounts(ctx, *org)
	if err != nil {
		return nil, fmt.Errorf("listing the accounts of the organization: %w", err)
	}

	configured := map[string]bool{}
	for _, acc := range cfg.Clouds.AWS {
		if parts := strings.Split(acc.RoleARN, ":"); len(parts) > 4 {
			configured[parts[4]] = true
		}
	}

	members := make([]member, 0, len(accounts))
	for _, a := range accounts {
		if configured[a.ID] {
			log.Info("Providers: Organization account %s is already configured in clouds.aws", a.ID)
			continue
		}
		entry := org.Account(a.Partition, a.ID)
		if len(regionOverride) > 0 {
			entry.Regions = regionOverride
		}
		members = append(members, member{OrganizationAccount: a, account: entry})
	}
	return members, nil
}

// connectMembers connects to every member account, at most
// maxConcurrentAccountInits at once. A member that cannot be reached is
// returned with its error, so one missing role does not stop the others.
func connectMembers(ctx context.Context, members []member) []connection {
	return connectBounded(len(members), func(i int) connection {
		m := members[i]
		p, err := newAWSProvider(ctx, m.account)
		return connection{label: memberLabel(providerAWS, m.ID, m.Name), providerName: providerAWS, account: m.ID, provider: p, err: err}
	})
}

// memberLabel names a discovered account or project: "aws 1111 (prod)".
func memberLabel(providerName, id, name string) string {
	label := providerName + " " + id
	if name != "" && name != id {
		label += " (" + name + ")"
	}
	return label
}

// connectBounded runs connect for 0..n-1, at most maxConcurrentAccountInits
// at once, and returns the connections in order.
func connectBounded(n int, connect func(int) connection) []connection {
	conns := make([]connection, n)
	slots := make(chan struct{}, maxConcurrentAccountInits)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			conns[i] = connect(i)
		})
	}
	wg.Wait()
	return conns
}

// unreachableOf turns the failed connections into unreachableAccounts and
// returns them with the providers of the others.
func unreachableOf(conns []connection) []provider.Provider {
	providers := make([]provider.Provider, 0, len(conns))
	for _, conn := range conns {
		if conn.err != nil {
			log.Error("Providers: Failed to initialize %s, its resources will be missing: %v", conn.label, conn.err)
			providers = append(providers, unreachableAccount{providerName: conn.providerName, account: conn.account, err: conn.err})
			continue
		}
		providers = append(providers, conn.provider)
	}
	return providers
}

// unreachableAccount stands for a member account or project tagctl could not
// connect to: listing it fails, so the scan is partial, and so does tagging it.
type unreachableAccount struct {
	providerName string
	account      string
	err          error
}

func (u unreachableAccount) Name() string      { return u.providerName }
func (u unreachableAccount) AccountID() string { return u.account }
func (u unreachableAccount) ListResources(context.Context) ([]types.Resource, error) {
	return nil, fmt.Errorf("account %s: %w", u.account, u.err)
}
func (u unreachableAccount) ApplyTags(context.Context, string, map[string]string) error {
	return fmt.Errorf("account %s: %w", u.account, u.err)
}
func (u unreachableAccount) Target() provider.Target {
	return provider.Target{Provider: u.providerName, Account: u.account, Identity: "-", Via: "unreachable", Scope: []string{"-"}, ScopeKind: provider.ScopeRegions}
}

package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/provider/aws"
	"github.com/unicrons/tagctl/internal/provider/azure"
	"github.com/unicrons/tagctl/internal/provider/gcp"
	"github.com/unicrons/tagctl/internal/provider/k8s"
)

// Provider names resources and config entries carry.
const (
	providerAWS        = "aws"
	providerGCP        = "gcp"
	providerAzure      = "azure"
	providerKubernetes = "kubernetes"
)

// newGCPProvider builds the provider for one project; tests replace it.
var newGCPProvider = func(ctx context.Context, project config.GCPAccount) (provider.Provider, error) {
	p, err := gcp.New(ctx, project)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// newAzureProvider builds the provider for one subscription; tests replace it.
var newAzureProvider = func(ctx context.Context, account config.AzureAccount) (provider.Provider, error) {
	p, err := azure.New(ctx, account)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// newAWSProvider builds the provider for one account; tests replace it.
var newAWSProvider = func(ctx context.Context, account config.AWSAccount) (provider.Provider, error) {
	p, err := aws.New(ctx, account)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// newKubernetesProvider builds the provider for one cluster; tests replace it.
var newKubernetesProvider = func(ctx context.Context, cluster config.KubernetesCluster) (provider.Provider, error) {
	p, err := k8s.New(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// loadConfig loads the config file viper located, or an empty config when none was found.
func loadConfig() (*config.Config, error) {
	path := viper.ConfigFileUsed()
	if path == "" {
		log.Debug("Config: No config file found, using defaults")
		return &config.Config{}, nil
	}

	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	log.Debug("Config: Loaded from file: %s", path)
	return cfg, nil
}

// loadConfigWithFlags loads the config and applies the AWS and Kubernetes
// flags cmd has to it. A provider subcommand keeps only its provider's
// entries, adding the default one when there is none.
func loadConfigWithFlags(cmd *cobra.Command) (*config.Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	applyFlags := func() error {
		if cmd.Flags().Lookup(flagOrgRole) != nil {
			taken, orgErr := applyOrganizationFlags(cfg, readOrganizationFlags(cmd), readAWSAuthFlags(cmd))
			if orgErr != nil || taken {
				return orgErr
			}
		}
		if cmd.Flags().Lookup(flagRole) != nil {
			if flagErr := applyAWSAuthFlags(cfg, readAWSAuthFlags(cmd)); flagErr != nil {
				return flagErr
			}
		}
		if cmd.Flags().Lookup(flagImpersonateAccount) != nil {
			taken, flagErr := applyGCPOrganizationFlags(cfg, readGCPOrganizationFlags(cmd), readGCPFlags(cmd))
			if flagErr == nil && !taken {
				flagErr = applyGCPFlags(cfg, readGCPFlags(cmd))
			}
			if flagErr != nil {
				return flagErr
			}
		}
		if cmd.Flags().Lookup(flagSubscriptionID) != nil {
			if flagErr := applyAzureFlags(cfg, readAzureFlags(cmd)); flagErr != nil {
				return flagErr
			}
		}
		if cmd.Flags().Lookup(flagKubeconfig) != nil {
			return applyKubernetesFlags(cfg, readKubernetesFlags(cmd))
		}
		return nil
	}
	if err = restrictToProvider(cfg, providerOf(cmd), applyFlags); err != nil {
		return nil, err
	}
	return cfg, nil
}

// initProviders initializes cloud providers from configuration.
// If regionOverride is provided, it overrides the regions of the AWS accounts.
func initProviders(ctx context.Context, cfg *config.Config, regionOverride []string) ([]provider.Provider, error) {
	providers := make([]provider.Provider, 0, len(cfg.Clouds.AWS)+len(cfg.Clouds.Kubernetes))

	log.Debug("Providers: Found %d AWS account(s), %d Kubernetes cluster(s)", len(cfg.Clouds.AWS), len(cfg.Clouds.Kubernetes))

	if len(regionOverride) > 0 {
		log.Info("Providers: Using region override: %v", regionOverride)
	}

	// Initialize AWS providers
	for i, account := range cfg.Clouds.AWS {
		// Apply region override if specified
		if len(regionOverride) > 0 {
			account.Regions = regionOverride
		}

		log.Info("Providers: Initializing AWS provider %d/%d (profile=%s, regions=%v)",
			i+1, len(cfg.Clouds.AWS), account.Profile, account.Regions)
		p, err := newAWSProvider(ctx, account)
		if err != nil {
			log.Error("Providers: Failed to initialize AWS provider for profile '%s': %v",
				account.Profile, err)
			return nil, fmt.Errorf("failed to initialize AWS provider for profile '%s': %w",
				account.Profile, err)
		}
		providers = append(providers, p)
	}

	members, err := organizationMembers(ctx, cfg, regionOverride)
	if err != nil {
		return nil, err
	}
	providers = append(providers, unreachableOf(connectMembers(ctx, members))...)

	for i, project := range cfg.Clouds.GCP {
		log.Info("Providers: Initializing GCP provider %d/%d (project=%s)", i+1, len(cfg.Clouds.GCP), project.Project)
		p, gcpErr := newGCPProvider(ctx, project)
		if gcpErr != nil {
			return nil, fmt.Errorf("failed to initialize GCP provider for project '%s': %w", project.Project, gcpErr)
		}
		providers = append(providers, p)
	}
	projects, err := gcpMembers(ctx, cfg)
	if err != nil {
		return nil, err
	}
	providers = append(providers, unreachableOf(connectGCPMembers(ctx, projects))...)

	named, _ := azureEntries(cfg)
	for i, account := range named {
		log.Info("Providers: Initializing Azure provider %d/%d (subscription=%s)", i+1, len(named), account.Subscription)
		p, azureErr := newAzureProvider(ctx, account)
		if azureErr != nil {
			return nil, fmt.Errorf("failed to initialize Azure provider for %s: %w", azureLabel(account), azureErr)
		}
		providers = append(providers, p)
	}
	subscriptions, err := azureMembers(ctx, cfg)
	if err != nil {
		return nil, err
	}
	providers = append(providers, unreachableOf(connectAzureMembers(ctx, subscriptions))...)

	for i, cluster := range cfg.Clouds.Kubernetes {
		log.Info("Providers: Initializing Kubernetes provider %d/%d (cluster=%s, context=%s)",
			i+1, len(cfg.Clouds.Kubernetes), cluster.Name, cluster.Context)
		p, err := newKubernetesProvider(ctx, cluster)
		if err != nil {
			log.Error("Providers: Failed to initialize Kubernetes provider for cluster '%s': %v",
				cluster.Name, err)
			return nil, fmt.Errorf("failed to initialize Kubernetes provider for cluster '%s': %w",
				cluster.Name, err)
		}
		providers = append(providers, p)
	}

	log.Debug("Providers: Successfully initialized %d provider(s)", len(providers))
	return providers, nil
}

// hasConfiguredProviders reports whether the config has an account, project,
// subscription or cluster to scan.
func hasConfiguredProviders(cfg *config.Config) bool {
	has := len(cfg.Clouds.AWS) > 0 || len(cfg.Clouds.Kubernetes) > 0 || cfg.Clouds.AWSOrganization != nil ||
		len(cfg.Clouds.GCP) > 0 || cfg.Clouds.GCPOrganization != nil || len(cfg.Clouds.Azure) > 0
	log.Debug("Config: hasConfiguredProviders=%v (AWS=%d, Kubernetes=%d)", has, len(cfg.Clouds.AWS), len(cfg.Clouds.Kubernetes))
	return has
}

// signalContext is cancelled on Ctrl-C or SIGTERM so in-flight cloud calls
// stop instead of being killed half-way.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

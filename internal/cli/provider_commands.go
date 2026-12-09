package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

// annotationProvider marks a provider subcommand with the provider it selects.
const annotationProvider = "tagctl/provider"

// providerOf returns the provider a subcommand selects, "" for every one.
func providerOf(cmd *cobra.Command) string {
	return cmd.Annotations[annotationProvider]
}

// newProviderCommand builds the `<parent> aws` or `<parent> k8s` subcommand.
// addCommon registers the flags it shares with its parent; addOwn the flags
// of its provider.
func newProviderCommand(providerName, use string, aliases []string, short, examples string,
	run func(*cobra.Command, []string) error, addCommon, addOwn func(*cobra.Command)) *cobra.Command {
	cmd := &cobra.Command{
		Use:         use,
		Aliases:     aliases,
		Short:       short,
		Long:        short + ".\n\nEntries of other providers in tagctl.yaml are ignored; the policy, rules and\nignore sections still apply. " + defaultEntryNote(providerName) + "\n\nExamples:\n" + examples,
		Args:        cobra.NoArgs,
		RunE:        run,
		Annotations: map[string]string{annotationProvider: providerName},
	}
	addCommon(cmd)
	addOwn(cmd)
	return cmd
}

func defaultEntryNote(providerName string) string {
	switch providerName {
	case providerAWS:
		return "Without an AWS account in the file, the SDK default chain\n(AWS_PROFILE, exported keys, SSO, instance role) identifies one."
	case providerGCP:
		return "Without a project in the file, Application Default Credentials\nand their project (or GOOGLE_CLOUD_PROJECT) are used."
	default:
		return "Without a cluster in the file, the kubeconfig's current context\nis used."
	}
}

// deprecateProviderFlags hides the provider flags of a bare command, kept for
// one release, and points their users to the subcommand.
func deprecateProviderFlags(cmd *cobra.Command, register func(*cobra.Command), subcommand string) {
	before := map[string]bool{}
	cmd.Flags().VisitAll(func(f *pflag.Flag) { before[f.Name] = true })
	register(cmd)
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !before[f.Name] {
			_ = cmd.Flags().MarkDeprecated(f.Name, fmt.Sprintf("use 'tagctl %s %s --%s'", cmd.Name(), subcommand, f.Name))
		}
	})
}

// restrictToProvider drops the config entries of every provider but the one
// selected. With no entry left for it, it adds the default one: the SDK chain
// for AWS, the kubeconfig's current context for Kubernetes. The provider
// flags of the command are applied in between, so they can create the entry.
func restrictToProvider(cfg *config.Config, providerName string, applyFlags func() error) error {
	switch providerName {
	case providerAWS:
		cfg.Clouds.Kubernetes = nil
		cfg.Clouds.GCP = nil
		cfg.Clouds.GCPOrganization = nil
	case providerGCP:
		cfg.Clouds.AWS = nil
		cfg.Clouds.AWSOrganization = nil
		cfg.Clouds.Kubernetes = nil
	case providerKubernetes:
		cfg.Clouds.AWS = nil
		cfg.Clouds.AWSOrganization = nil
		cfg.Clouds.GCP = nil
		cfg.Clouds.GCPOrganization = nil
	}
	if err := applyFlags(); err != nil {
		return err
	}

	switch providerName {
	case providerAWS:
		if len(cfg.Clouds.AWS) == 0 && cfg.Clouds.AWSOrganization == nil {
			cfg.Clouds.AWS = []config.AWSAccount{{}}
		}
	case providerGCP:
		if len(cfg.Clouds.GCP) == 0 && cfg.Clouds.GCPOrganization == nil {
			cfg.Clouds.GCP = []config.GCPAccount{{}}
		}
	case providerKubernetes:
		if len(cfg.Clouds.Kubernetes) == 0 {
			clusters, err := clustersFromFlags(kubernetesFlags{})
			if err != nil {
				return err
			}
			cfg.Clouds.Kubernetes = clusters
		}
	default:
		return nil
	}
	return cfg.Validate()
}

// onlyProviderChanges keeps the plan changes of one provider and counts the
// others; with no provider selected the plan is returned whole.
func onlyProviderChanges(plan *types.Plan, providerName string) (*types.Plan, int) {
	if providerName == "" {
		return plan, 0
	}
	kept := *plan
	kept.Changes = make([]types.TagChange, 0, len(plan.Changes))
	for _, change := range plan.Changes {
		if change.Resource.Provider == providerName {
			kept.Changes = append(kept.Changes, change)
		}
	}
	return &kept, len(plan.Changes) - len(kept.Changes)
}

// printOtherProviderChanges says on stderr how many plan changes a provider
// subcommand leaves alone.
func printOtherProviderChanges(skipped int, providerName string) {
	if skipped == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "Skipping %d change(s) for providers other than %s; run 'tagctl apply' to apply the whole plan\n\n", skipped, providerName)
}

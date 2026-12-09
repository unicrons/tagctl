package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
)

const (
	flagProjectID          = "project-id"
	flagCredentialsFile    = "credentials-file"
	flagImpersonateAccount = "impersonate-service-account"
	flagGCPRegion          = "region"
)

// addGCPFlags registers the GCP identity flags.
func addGCPFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringSlice(flagProjectID, nil, "GCP project(s) to use instead of clouds.gcp (repeatable)")
	f.String(flagCredentialsFile, "", "service account key file to use instead of Application Default Credentials")
	f.String(flagImpersonateAccount, "", "service account e-mail to act as; the base identity needs roles/iam.serviceAccountTokenCreator on it")
}

// addGCPRegionFlag registers --region on scan gcp.
func addGCPRegionFlag(cmd *cobra.Command) {
	cmd.Flags().StringSlice(flagGCPRegion, nil, "GCP region(s) to scan, such as europe-west1 (default: every region)")
}

// gcpFlags are the GCP fields set through flags.
type gcpFlags struct {
	projects        []string
	credentialsFile string
	impersonate     string
	regions         []string
}

func (f gcpFlags) set() bool {
	return len(f.projects) > 0 || f.credentialsFile != "" || f.impersonate != "" || len(f.regions) > 0
}

func readGCPFlags(cmd *cobra.Command) gcpFlags {
	var flags gcpFlags
	f := cmd.Flags()
	flags.projects, _ = f.GetStringSlice(flagProjectID)
	flags.credentialsFile, _ = f.GetString(flagCredentialsFile)
	flags.impersonate, _ = f.GetString(flagImpersonateAccount)
	if providerOf(cmd) == providerGCP {
		flags.regions, _ = f.GetStringSlice(flagGCPRegion)
	}
	return flags
}

// applyGCPFlags overrides clouds.gcp. --project-id replaces the projects: each
// gets the settings of the only configured entry, if there is one. The other
// flags apply to every project.
func applyGCPFlags(cfg *config.Config, flags gcpFlags) error {
	if !flags.set() {
		return nil
	}
	if len(flags.projects) > 0 {
		var template config.GCPAccount
		switch len(cfg.Clouds.GCP) {
		case 0:
		case 1:
			template = cfg.Clouds.GCP[0]
		default:
			return fmt.Errorf("--%s replaces the projects, but tagctl.yaml configures %d with their own settings; pass the projects there, or use one entry",
				flagProjectID, len(cfg.Clouds.GCP))
		}
		projects := make([]config.GCPAccount, 0, len(flags.projects))
		for _, id := range flags.projects {
			entry := template
			entry.Project = id
			entry.Regions = slices.Clone(template.Regions)
			projects = append(projects, entry)
		}
		cfg.Clouds.GCP = projects
	}
	if len(cfg.Clouds.GCP) == 0 {
		// Identity flags alone describe the default project.
		cfg.Clouds.GCP = []config.GCPAccount{{}}
	}
	for i := range cfg.Clouds.GCP {
		entry := &cfg.Clouds.GCP[i]
		if flags.credentialsFile != "" {
			entry.CredentialsFile = flags.credentialsFile
		}
		if flags.impersonate != "" {
			entry.ImpersonateServiceAccount = flags.impersonate
		}
		if len(flags.regions) > 0 {
			entry.Regions = slices.Clone(flags.regions)
		}
	}
	return cfg.Validate()
}

package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider/gcp"
	"github.com/unicrons/tagctl/internal/types"
)

const (
	flagOrganizationID = "organization-id"
	flagFolderID       = "folder-id"
	flagExcludeProject = "exclude-project"
	flagExcludeFolder  = "exclude-folder"
)

// discoverGCPProjects lists the projects below an organization or folder;
// tests replace it.
var discoverGCPProjects = gcp.DiscoverProjects

// addGCPDiscoveryFlags registers the flags that scan every project below an
// organization or folder.
func addGCPDiscoveryFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.String(flagOrganizationID, "", "scan every active project of this GCP organization (numeric id)")
	f.String(flagFolderID, "", "scan every active project below this GCP folder (numeric id)")
	f.StringSlice(flagExcludeProject, nil, "with an organization or folder: leave these projects out")
	f.StringSlice(flagExcludeFolder, nil, "with an organization or folder: leave out the projects below these folders (numeric ids)")
	cmd.MarkFlagsMutuallyExclusive(flagOrganizationID, flagFolderID)
}

// gcpOrganizationFlags are the discovery fields set through flags.
type gcpOrganizationFlags struct {
	organizationID, folderID        string
	excludeProjects, excludeFolders []string
}

func readGCPOrganizationFlags(cmd *cobra.Command) gcpOrganizationFlags {
	var flags gcpOrganizationFlags
	f := cmd.Flags()
	flags.organizationID, _ = f.GetString(flagOrganizationID)
	flags.folderID, _ = f.GetString(flagFolderID)
	flags.excludeProjects, _ = f.GetStringSlice(flagExcludeProject)
	flags.excludeFolders, _ = f.GetStringSlice(flagExcludeFolder)
	return flags
}

// applyGCPOrganizationFlags creates or updates clouds.gcp_organization. With
// one, the GCP flags describe it: --project-id keeps only those projects and
// the identity and region flags apply to the discovery and every project. It
// reports whether the organization took the GCP flags.
func applyGCPOrganizationFlags(cfg *config.Config, flags gcpOrganizationFlags, identity gcpFlags) (bool, error) {
	start := flags.organizationID != "" || flags.folderID != ""
	if !start && cfg.Clouds.GCPOrganization == nil {
		if len(flags.excludeProjects) > 0 || len(flags.excludeFolders) > 0 {
			return false, fmt.Errorf("--%s and --%s need an organization or folder: pass --%s or --%s, or add gcp_organization to tagctl.yaml",
				flagExcludeProject, flagExcludeFolder, flagOrganizationID, flagFolderID)
		}
		return false, nil
	}

	if cfg.Clouds.GCPOrganization == nil {
		cfg.Clouds.GCPOrganization = &config.GCPOrganization{}
	}
	org := cfg.Clouds.GCPOrganization
	if start {
		org.OrganizationID, org.FolderID = flags.organizationID, flags.folderID
	}
	if len(identity.projects) > 0 {
		org.Projects = identity.projects
	}
	org.ExcludeProjects = appendNew(org.ExcludeProjects, flags.excludeProjects)
	org.ExcludeFolders = appendNew(org.ExcludeFolders, flags.excludeFolders)
	if identity.credentialsFile != "" {
		org.CredentialsFile = identity.credentialsFile
	}
	if identity.impersonate != "" {
		org.ImpersonateServiceAccount = identity.impersonate
	}
	if len(identity.regions) > 0 {
		org.Regions = slices.Clone(identity.regions)
	}
	return true, cfg.Validate()
}

// gcpMember is one discovered project and its clouds.gcp entry.
type gcpMember struct {
	gcp.DiscoveredProject
	account config.GCPAccount
}

// gcpMembers lists the discovered projects to connect to, leaving out those
// clouds.gcp already names.
func gcpMembers(ctx context.Context, cfg *config.Config) ([]gcpMember, error) {
	org := cfg.Clouds.GCPOrganization
	if org == nil {
		return nil, nil
	}
	projects, err := discoverGCPProjects(ctx, *org)
	if err != nil {
		return nil, fmt.Errorf("listing the projects below %s: %w", org.Parent(), err)
	}
	members := make([]gcpMember, 0, len(projects))
	for _, p := range projects {
		if slices.ContainsFunc(cfg.Clouds.GCP, func(acc config.GCPAccount) bool { return acc.Project == p.ID }) {
			log.Info("Providers: Project %s is already configured in clouds.gcp", p.ID)
			continue
		}
		members = append(members, gcpMember{DiscoveredProject: p, account: org.Account(p.ID)})
	}
	return members, nil
}

// connectGCPMembers connects to every discovered project, a bounded number
// at once; a project that fails is returned with its error.
func connectGCPMembers(ctx context.Context, members []gcpMember) []connection {
	return connectBounded(len(members), func(i int) connection {
		m := members[i]
		p, err := newGCPProvider(ctx, m.account)
		return connection{label: memberLabel(providerGCP, m.ID, m.Name), providerName: providerGCP, account: m.ID, provider: p, err: err}
	})
}

// limitGCPOrganizationToPlan keeps the discovered projects a plan writes to,
// so apply connects to no other. Without one, discovery is skipped.
func limitGCPOrganizationToPlan(cfg *config.Config, plan *types.Plan) {
	org := cfg.Clouds.GCPOrganization
	if org == nil {
		return
	}
	var projects []string
	for _, change := range plan.Changes {
		id := change.Resource.Account
		if change.Resource.Provider != providerGCP || slices.Contains(projects, id) {
			continue
		}
		if len(org.Projects) == 0 || slices.Contains(org.Projects, id) {
			projects = append(projects, id)
		}
	}
	if len(projects) == 0 {
		cfg.Clouds.GCPOrganization = nil
		return
	}
	org.Projects = projects
}

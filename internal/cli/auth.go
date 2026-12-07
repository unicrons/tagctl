package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
)

// addAWSAuthFlags registers the AWS authentication flags shared by the
// commands that talk to AWS. They mirror the account fields in tagctl.yaml.
func addAWSAuthFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringP("profile", "p", "", "AWS profile from ~/.aws/config (default: SDK credential chain)")
	f.String(flagRole, "", "IAM role ARN to assume")
	f.String("external-id", "", "external ID for --role")
	f.Int("session-duration", 0, "assumed-role session duration in seconds (default 3600)")
	f.String("role-session-name", "", "session name for --role (default tagctl)")
	f.String("mfa-serial", "", "MFA device ARN for --role; the code is read from stdin")
	f.Bool(flagMFA, false, "find the MFA device for --role with iam:ListMFADevices instead of --mfa-serial")
	f.Int(flagRetries, 0, "attempts per AWS call, the first included, for every account (default: AWS_MAX_ATTEMPTS, the profile's max_attempts, else 7)")
}

const (
	flagRole    = "role"
	flagMFA     = "mfa"
	flagRetries = "aws-retries-max-attempts"
)

// readAWSAuthFlags returns the account fields set through flags.
func readAWSAuthFlags(cmd *cobra.Command) config.AWSAccount {
	f := cmd.Flags()
	profile, _ := f.GetString("profile")
	role, _ := f.GetString("role")
	externalID, _ := f.GetString("external-id")
	duration, _ := f.GetInt("session-duration")
	sessionName, _ := f.GetString("role-session-name")
	mfaSerial, _ := f.GetString("mfa-serial")
	mfa, _ := f.GetBool(flagMFA)
	retries, _ := f.GetInt(flagRetries)
	return config.AWSAccount{
		Profile: profile, RoleARN: role, ExternalID: externalID,
		SessionDuration: duration, RoleSessionName: sessionName, MFASerial: mfaSerial, MFA: mfa,
		RetriesMaxAttempts: retries,
	}
}

// applyAWSAuthFlags overrides the single configured AWS account with the
// flag values, creating it when the config has none. --aws-retries-max-attempts
// applies to every account instead.
func applyAWSAuthFlags(cfg *config.Config, flags config.AWSAccount) error {
	if flags.RetriesMaxAttempts < 0 {
		return fmt.Errorf("--%s must be at least 1", flagRetries)
	}
	if err := applySingleAccountFlags(cfg, flags); err != nil {
		return err
	}
	if flags.RetriesMaxAttempts > 0 {
		for i := range cfg.Clouds.AWS {
			cfg.Clouds.AWS[i].RetriesMaxAttempts = flags.RetriesMaxAttempts
		}
	}
	return cfg.Validate()
}

// applySingleAccountFlags applies the identity flags, which select one account.
func applySingleAccountFlags(cfg *config.Config, flags config.AWSAccount) error {
	if flags.Profile == "" && flags.RoleARN == "" && flags.ExternalID == "" &&
		flags.SessionDuration == 0 && flags.RoleSessionName == "" && flags.MFASerial == "" && !flags.MFA {
		return nil
	}
	if len(cfg.Clouds.AWS) > 1 {
		return fmt.Errorf("--profile and --role apply to a single account; tagctl.yaml configures %d", len(cfg.Clouds.AWS))
	}
	if len(cfg.Clouds.AWS) == 0 {
		cfg.Clouds.AWS = []config.AWSAccount{{}}
	}
	acc := &cfg.Clouds.AWS[0]
	if flags.Profile != "" {
		acc.Profile = flags.Profile
	}
	if flags.RoleARN != "" {
		acc.RoleARN = flags.RoleARN
	}
	if flags.ExternalID != "" {
		acc.ExternalID = flags.ExternalID
	}
	if flags.SessionDuration != 0 {
		acc.SessionDuration = flags.SessionDuration
	}
	if flags.RoleSessionName != "" {
		acc.RoleSessionName = flags.RoleSessionName
	}
	if flags.MFASerial != "" {
		acc.MFASerial = flags.MFASerial
	}
	if flags.MFA {
		acc.MFA = true
	}
	return nil
}

// applyRegionFlags replaces the regions of every AWS account with --region
// and adds --exclude-region to their exclusions. A region in both flags is
// rejected; the config is validated again.
func applyRegionFlags(cfg *config.Config, regions, excluded []string) error {
	for _, region := range excluded {
		if slices.Contains(regions, region) {
			return fmt.Errorf("region %q is in both --region and --exclude-region", region)
		}
	}
	if len(regions) == 0 && len(excluded) == 0 {
		return nil
	}
	if org := cfg.Clouds.AWSOrganization; org != nil {
		if len(regions) > 0 {
			org.Regions = slices.Clone(regions)
		}
		org.ExcludeRegions = appendNew(org.ExcludeRegions, excluded)
	}
	for i := range cfg.Clouds.AWS {
		acc := &cfg.Clouds.AWS[i]
		if len(regions) > 0 {
			acc.Regions = slices.Clone(regions)
		}
		for _, region := range excluded {
			if !slices.Contains(acc.ExcludeRegions, region) {
				acc.ExcludeRegions = append(acc.ExcludeRegions, region)
			}
		}
	}
	return cfg.Validate()
}

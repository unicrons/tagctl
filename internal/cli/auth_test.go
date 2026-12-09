package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

func authFlagsFrom(t *testing.T, args ...string) config.AWSAccount {
	t.Helper()
	cmd := &cobra.Command{}
	addAWSAuthFlags(cmd)
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return readAWSAuthFlags(cmd)
}

func TestApplyAWSAuthFlags_NoFlagsKeepsConfig(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{{Profile: "a"}, {Profile: "b"}}}}
	if err := applyAWSAuthFlags(cfg, authFlagsFrom(t)); err != nil {
		t.Fatalf("applyAWSAuthFlags() = %v", err)
	}
	if len(cfg.Clouds.AWS) != 2 {
		t.Errorf("accounts = %+v, want the two configured ones untouched", cfg.Clouds.AWS)
	}
}

func TestApplyAWSAuthFlags_CreatesAccountWhenConfigHasNone(t *testing.T) {
	cfg := &config.Config{}
	if err := applyAWSAuthFlags(cfg, authFlagsFrom(t, "-p", "dev")); err != nil {
		t.Fatalf("applyAWSAuthFlags() = %v", err)
	}
	if len(cfg.Clouds.AWS) != 1 || cfg.Clouds.AWS[0].Profile != "dev" {
		t.Errorf("accounts = %+v", cfg.Clouds.AWS)
	}
}

func TestApplyAWSAuthFlags_OverridesSingleAccount(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{{Profile: "from-config", Regions: []string{"eu-west-1"}}}}}
	flags := authFlagsFrom(t,
		"--profile", "base", "--role", "arn:aws:iam::111111111111:role/Audit", "--external-id", "ext",
		"--session-duration", "1800", "--role-session-name", "audit", "--mfa-serial", "arn:aws:iam::111111111111:mfa/pedro")
	if err := applyAWSAuthFlags(cfg, flags); err != nil {
		t.Fatalf("applyAWSAuthFlags() = %v", err)
	}
	acc := cfg.Clouds.AWS[0]
	if acc.Profile != "base" || acc.RoleARN != "arn:aws:iam::111111111111:role/Audit" || acc.ExternalID != "ext" ||
		acc.SessionDuration != 1800 || acc.RoleSessionName != "audit" || acc.MFASerial != "arn:aws:iam::111111111111:mfa/pedro" {
		t.Errorf("account = %+v", acc)
	}
	if len(acc.Regions) != 1 || acc.Regions[0] != "eu-west-1" {
		t.Errorf("regions = %v, want the configured ones kept", acc.Regions)
	}
}

func TestApplyAWSAuthFlags_RejectsSeveralAccounts(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{{Profile: "a"}, {Profile: "b"}}}}
	err := applyAWSAuthFlags(cfg, authFlagsFrom(t, "--profile", "c"))
	if err == nil || !strings.Contains(err.Error(), "single account") {
		t.Fatalf("applyAWSAuthFlags() = %v, want the multi-account rejection", err)
	}
}

func TestApplyAWSAuthFlags_ValidatesResult(t *testing.T) {
	err := applyAWSAuthFlags(&config.Config{}, authFlagsFrom(t, "--external-id", "ext"))
	if err == nil || !strings.Contains(err.Error(), "external_id requires role_arn") {
		t.Fatalf("applyAWSAuthFlags() = %v, want the validation error", err)
	}
}

func TestApplyAWSAuthFlags_MFA(t *testing.T) {
	cfg := &config.Config{}
	if err := applyAWSAuthFlags(cfg, authFlagsFrom(t, "--role", "arn:aws:iam::111111111111:role/Audit", "--mfa")); err != nil {
		t.Fatalf("applyAWSAuthFlags() = %v", err)
	}
	if !cfg.Clouds.AWS[0].MFA {
		t.Errorf("account = %+v, want mfa set", cfg.Clouds.AWS[0])
	}

	err := applyAWSAuthFlags(&config.Config{}, authFlagsFrom(t, "--mfa"))
	if err == nil || !strings.Contains(err.Error(), "mfa requires role_arn") {
		t.Errorf("--mfa without --role = %v, want the validation error", err)
	}
}

func TestApplyAWSAuthFlags_RetriesApplyToEveryAccount(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{{Profile: "a"}, {Profile: "b", RetriesMaxAttempts: 3}}}}
	if err := applyAWSAuthFlags(cfg, authFlagsFrom(t, "--aws-retries-max-attempts", "12")); err != nil {
		t.Fatalf("applyAWSAuthFlags() = %v, want retries accepted with several accounts", err)
	}
	for _, acc := range cfg.Clouds.AWS {
		if acc.RetriesMaxAttempts != 12 {
			t.Errorf("account %s retries = %d, want the flag's 12", acc.Profile, acc.RetriesMaxAttempts)
		}
	}

	cfg = &config.Config{}
	if err := applyAWSAuthFlags(cfg, authFlagsFrom(t, "--profile", "dev", "--aws-retries-max-attempts", "4")); err != nil {
		t.Fatal(err)
	}
	if cfg.Clouds.AWS[0].RetriesMaxAttempts != 4 {
		t.Errorf("account created from flags = %+v, want the retries on it too", cfg.Clouds.AWS[0])
	}

	err := applyAWSAuthFlags(&config.Config{}, authFlagsFrom(t, "--aws-retries-max-attempts", "-1"))
	if err == nil || !strings.Contains(err.Error(), "at least 1") {
		t.Errorf("negative retries = %v, want a rejection", err)
	}
}

func TestApplyRegionFlags(t *testing.T) {
	accounts := func() *config.Config {
		return &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{
			{Profile: "a", Regions: []string{"eu-west-1", "ap-east-1"}},
			{Profile: "b", ExcludeRegions: []string{"me-south-1"}},
		}}}
	}

	t.Run("exclusions are added to every account", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{AWS: []config.AWSAccount{{Profile: "a"}, {Profile: "b", ExcludeRegions: []string{"me-south-1"}}}}}
		if err := applyRegionFlags(cfg, nil, []string{"ap-east-1", "me-south-1"}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.Clouds.AWS[0].ExcludeRegions; !slices.Equal(got, []string{"ap-east-1", "me-south-1"}) {
			t.Errorf("account a excludes %v", got)
		}
		if got := cfg.Clouds.AWS[1].ExcludeRegions; !slices.Equal(got, []string{"me-south-1", "ap-east-1"}) {
			t.Errorf("account b excludes %v, want its own exclusion kept once", got)
		}
	})

	t.Run("an excluded region the config scans is rejected", func(t *testing.T) {
		err := applyRegionFlags(accounts(), nil, []string{"ap-east-1"})
		if err == nil || !strings.Contains(err.Error(), "both regions and exclude_regions") {
			t.Errorf("applyRegionFlags() = %v, want the overlap rejected", err)
		}
	})

	t.Run("--region replaces the configured regions first", func(t *testing.T) {
		cfg := accounts()
		if err := applyRegionFlags(cfg, []string{"us-east-1", "eu-west-1"}, []string{"ap-east-1"}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.Clouds.AWS[0].Regions; !slices.Equal(got, []string{"us-east-1", "eu-west-1"}) {
			t.Errorf("regions = %v, want the flag's", got)
		}
	})

	t.Run("a region in both flags is rejected", func(t *testing.T) {
		err := applyRegionFlags(accounts(), []string{"us-east-1"}, []string{"us-east-1"})
		if err == nil || !strings.Contains(err.Error(), "both --region and --exclude-region") {
			t.Errorf("applyRegionFlags() = %v", err)
		}
	})

	t.Run("an invalid code is rejected", func(t *testing.T) {
		err := applyRegionFlags(accounts(), nil, []string{"Moon-1"})
		if err == nil || !strings.Contains(err.Error(), "invalid exclude_regions") {
			t.Errorf("applyRegionFlags() = %v", err)
		}
	})
}

func TestScan_ExcludeRegionReachesTheProviders(t *testing.T) {
	var got []config.AWSAccount
	original := scanProviders
	scanProviders = func(_ context.Context, cfg *config.Config, _ []string) ([]provider.Provider, error) {
		got = cfg.Clouds.AWS
		return nil, nil
	}
	t.Cleanup(func() { scanProviders = original })

	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  aws:\n    - profile: a\n"+demoPolicy)
	run := execute(t, "scan", "--config", cfg, "--no-files", "--exclude-region", "ap-east-1,me-south-1")

	if run.err != nil {
		t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
	}
	if len(got) != 1 || !slices.Equal(got[0].ExcludeRegions, []string{"ap-east-1", "me-south-1"}) {
		t.Errorf("accounts = %+v, want the exclusions on the account", got)
	}
}

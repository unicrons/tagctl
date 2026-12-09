package aws

import (
	"reflect"
	"testing"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

func TestShortIdentity(t *testing.T) {
	tests := map[string]string{
		"arn:aws:sts::123456789012:assumed-role/TagctlScan/tagctl":         "assumed-role/TagctlScan",
		"arn:aws:sts::123456789012:assumed-role/AWSReservedSSO_Admin/me@x": "assumed-role/AWSReservedSSO_Admin",
		"arn:aws:iam::123456789012:user/ci-runner":                         "user/ci-runner",
		"arn:aws:iam::123456789012:user/teams/platform/ci-runner":          "user/ci-runner",
		"arn:aws:iam::123456789012:root":                                   "root",
		"arn:aws:sts::123456789012:federated-user/alice":                   "federated-user/alice",
		"arn:aws-cn:sts::123456789012:assumed-role/Audit/s":                "assumed-role/Audit",
		"not an arn": "not an arn",
	}
	for in, want := range tests {
		if got := shortIdentity(in); got != want {
			t.Errorf("shortIdentity(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCredentialVia(t *testing.T) {
	tests := []struct {
		name       string
		account    cfgpkg.AWSAccount
		source     string
		envProfile string
		want       string
	}{
		{name: "exported keys", source: "EnvConfigCredentials", want: "env"},
		{name: "profile with static keys", account: cfgpkg.AWSAccount{Profile: "prod"}, source: "SharedConfigCredentials: /home/me/.aws/credentials", want: "profile prod"},
		{name: "default profile", source: "SharedConfigCredentials: /home/me/.aws/credentials", want: "profile default"},
		{name: "AWS_PROFILE", source: "SharedConfigCredentials: /x", envProfile: "staging", want: "profile staging"},
		{name: "role profile in ~/.aws/config", account: cfgpkg.AWSAccount{Profile: "audit"}, source: "AssumeRoleProvider", want: "profile audit"},
		{name: "sso", account: cfgpkg.AWSAccount{Profile: "sso-prod"}, source: "SSOProvider", want: "sso sso-prod"},
		{name: "sso without a profile name", source: "SSOProvider", want: "sso"},
		{name: "instance role", source: "EC2RoleProvider", want: "instance role"},
		{name: "container role", source: "CredentialsEndpointProvider", want: "container role"},
		{name: "web identity", source: "WebIdentityCredentials", want: "web identity"},
		{name: "credential process", account: cfgpkg.AWSAccount{Profile: "vault"}, source: "ProcessProvider", want: "credential process vault"},
		{name: "aws login", source: "LoginProvider", envProfile: "dev", want: "login dev"},
		{name: "unknown source", source: "", want: "sdk chain"},
		{name: "unknown source with a profile", account: cfgpkg.AWSAccount{Profile: "x"}, source: "", want: "profile x"},
		{name: "mfa device found through IAM", account: cfgpkg.AWSAccount{Profile: "me", MFA: true}, source: "SharedConfigCredentials: /x", want: "profile me + mfa"},
		{
			name:    "mfa and external id",
			account: cfgpkg.AWSAccount{Profile: "base", RoleARN: "arn:aws:iam::1:role/R", MFASerial: "arn:aws:iam::1:mfa/me", ExternalID: "secret-value"},
			source:  "SharedConfigCredentials: /x",
			want:    "profile base + mfa + external id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AWS_PROFILE", tt.envProfile)
			if got := credentialVia(tt.account, tt.source); got != tt.want {
				t.Errorf("credentialVia() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTarget(t *testing.T) {
	p := &Provider{
		accountID: "123456789012",
		callerARN: "arn:aws:sts::123456789012:assumed-role/TagctlScan/tagctl",
		via:       "profile prod + external id",
		regions:   []string{"eu-west-1", "us-east-1"},
	}
	want := provider.Target{
		Provider: "aws", Account: "123456789012", Identity: "assumed-role/TagctlScan",
		Via: "profile prod + external id", Scope: []string{"eu-west-1", "us-east-1"}, ScopeKind: provider.ScopeRegions,
	}
	got := p.Target()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Target() = %+v, want %+v", got, want)
	}
	got.Scope[0] = "changed"
	if p.regions[0] != "eu-west-1" {
		t.Error("Target() shares the provider's region slice")
	}
}

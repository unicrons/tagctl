package aws

import (
	"os"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/ec2rolecreds"
	"github.com/aws/aws-sdk-go-v2/credentials/endpointcreds"
	"github.com/aws/aws-sdk-go-v2/credentials/logincreds"
	"github.com/aws/aws-sdk-go-v2/credentials/processcreds"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

// Target describes the identity, credential source and regions of the provider.
func (p *Provider) Target() provider.Target {
	return provider.Target{
		Provider:  providerName,
		Account:   p.accountID,
		Identity:  shortIdentity(p.callerARN),
		Via:       p.via,
		Scope:     slices.Clone(p.regions),
		ScopeKind: provider.ScopeRegions,
	}
}

// shortIdentity reduces a caller ARN to the part that names the principal:
// assumed-role/<role> (the session name is dropped), user/<name> without its
// path, root, or the resource segment as is for anything else.
func shortIdentity(callerARN string) string {
	parsed, err := arn.Parse(callerARN)
	if err != nil {
		return callerARN
	}
	kind, rest, found := strings.Cut(parsed.Resource, "/")
	if !found {
		return parsed.Resource
	}
	switch kind {
	case "assumed-role":
		role, _, _ := strings.Cut(rest, "/")
		return kind + "/" + role
	case "user":
		return kind + "/" + rest[strings.LastIndex(rest, "/")+1:]
	default:
		return parsed.Resource
	}
}

// credentialVia says where the credentials of account came from, from the
// Source the SDK recorded on the base credentials (before any role tagctl
// assumes) and the AWS_PROFILE in effect. MFA and an external id are appended
// when the account uses them.
func credentialVia(account cfgpkg.AWSAccount, source string) string {
	profile := account.Profile
	if profile == "" {
		profile = os.Getenv("AWS_PROFILE")
	}

	var via string
	switch {
	case strings.HasPrefix(source, config.CredentialsSourceName):
		via = "env"
	case strings.HasPrefix(source, ssocreds.ProviderName):
		via = withName("sso", profile)
	case strings.HasPrefix(source, ec2rolecreds.ProviderName):
		via = "instance role"
	case strings.HasPrefix(source, endpointcreds.ProviderName):
		via = "container role"
	case strings.HasPrefix(source, stscreds.WebIdentityProviderName):
		via = "web identity"
	case strings.HasPrefix(source, processcreds.ProviderName):
		via = withName("credential process", profile)
	case strings.HasPrefix(source, logincreds.ProviderName):
		via = withName("login", profile)
	case profile != "", strings.HasPrefix(source, "SharedConfigCredentials"), strings.HasPrefix(source, stscreds.ProviderName):
		// A profile with static keys, or one that assumes a role itself
		// (role_arn + source_profile in ~/.aws/config).
		via = "profile " + nameOr(profile, "default")
	default:
		via = "sdk chain"
	}

	if account.MFASerial != "" || account.MFA {
		via += " + mfa"
	}
	if account.ExternalID != "" {
		via += " + external id"
	}
	return via
}

func withName(kind, name string) string {
	if name == "" {
		return kind
	}
	return kind + " " + name
}

func nameOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

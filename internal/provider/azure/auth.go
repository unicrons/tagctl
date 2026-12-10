package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"

	"github.com/unicrons/tagctl/internal/config"
)

// managementScope is the token scope of Azure Resource Manager.
const managementScope = "https://management.azure.com/.default"

// subscriptionEnv names the subscription when the configuration does not.
const subscriptionEnv = "AZURE_SUBSCRIPTION_ID"

// unknownIdentity is shown when the token does not name its caller.
const unknownIdentity = "unknown"

// credentials are the credential tagctl calls Azure with, and how it is
// described in the targets table.
type credentials struct {
	cred     azcore.TokenCredential
	identity string
	tenant   string
	via      string
}

// newCredential builds the credential of an auth mode, and says how it is
// described in the targets table; tests replace it.
var newCredential = func(account config.AzureAccount) (azcore.TokenCredential, string, error) {
	switch account.Auth {
	case config.AzureAuthCLI:
		cred, err := azidentity.NewAzureCLICredential(&azidentity.AzureCLICredentialOptions{TenantID: account.TenantID})
		return cred, "az cli", err
	case config.AzureAuthServicePrincipalEnv:
		cred, err := azidentity.NewEnvironmentCredential(nil)
		return cred, "service principal (environment)", err
	case config.AzureAuthBrowser:
		cred, err := azidentity.NewInteractiveBrowserCredential(&azidentity.InteractiveBrowserCredentialOptions{TenantID: account.TenantID})
		return cred, "browser login", err
	case config.AzureAuthManagedIdentity:
		opts := &azidentity.ManagedIdentityCredentialOptions{}
		via := "managed identity"
		if account.ManagedIdentityClientID != "" {
			opts.ID = azidentity.ClientID(account.ManagedIdentityClientID)
			via = "user-assigned managed identity"
		}
		cred, err := azidentity.NewManagedIdentityCredential(opts)
		return cred, via, err
	default:
		cred, err := azidentity.NewDefaultAzureCredential(&azidentity.DefaultAzureCredentialOptions{TenantID: account.TenantID})
		return cred, "default credential chain", err
	}
}

// credentialKey is what makes two entries share a credential.
type credentialKey struct{ auth, tenant, clientID string }

// credentialEntry holds one credential, built once.
type credentialEntry struct {
	once  sync.Once
	creds credentials
	err   error
}

var (
	credentialsMu    sync.Mutex
	credentialsCache = map[credentialKey]*credentialEntry{}
)

// findCredentials builds the credential of an entry and gets a token, so a
// missing login fails before any listing with a hint on how to log in. Entries
// with the same auth share one credential, so a browser login is asked once
// for every subscription.
func findCredentials(ctx context.Context, account config.AzureAccount) (credentials, error) {
	key := credentialKey{account.Auth, account.TenantID, account.ManagedIdentityClientID}
	credentialsMu.Lock()
	entry, ok := credentialsCache[key]
	if !ok {
		entry = &credentialEntry{}
		credentialsCache[key] = entry
	}
	credentialsMu.Unlock()
	entry.once.Do(func() { entry.creds, entry.err = buildCredentials(ctx, account) })
	return entry.creds, entry.err
}

func buildCredentials(ctx context.Context, account config.AzureAccount) (credentials, error) {
	cred, via, err := newCredential(account)
	if err != nil {
		return credentials{}, wrapHint(err, loginHint(account.Auth))
	}
	token, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{managementScope}, TenantID: account.TenantID})
	if err != nil {
		return credentials{}, wrapHint(err, loginHint(account.Auth))
	}
	identity, tenant := tokenIdentity(token.Token)
	return credentials{cred: cred, identity: identity, tenant: tenant, via: via}, nil
}

// resetCredentials forgets the credentials built so far, for tests.
func resetCredentials() {
	credentialsMu.Lock()
	defer credentialsMu.Unlock()
	credentialsCache = map[credentialKey]*credentialEntry{}
}

// loginHint says how to make an auth mode work.
func loginHint(auth string) string {
	switch auth {
	case config.AzureAuthCLI:
		return "log in with 'az login'"
	case config.AzureAuthServicePrincipalEnv:
		return "set AZURE_TENANT_ID, AZURE_CLIENT_ID and AZURE_CLIENT_SECRET (or AZURE_CLIENT_CERTIFICATE_PATH)"
	case config.AzureAuthBrowser:
		return "the browser login needs a desktop session and the tenant in tenant_id or --tenant-id"
	case config.AzureAuthManagedIdentity:
		return "a managed identity is only available on Azure: a VM, App Service, Functions or Container Apps with an identity assigned"
	default:
		return "log in with 'az login', or set AZURE_CLIENT_ID, AZURE_TENANT_ID and AZURE_CLIENT_SECRET for a service principal"
	}
}

// tokenIdentity reads who a token was issued to from its claims, for display
// only: the token is not verified, Azure does that on every call.
func tokenIdentity(token string) (identity, tenant string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return unknownIdentity, ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return unknownIdentity, ""
	}
	var claims struct {
		UPN               string `json:"upn"`
		UniqueName        string `json:"unique_name"`
		PreferredUsername string `json:"preferred_username"`
		Email             string `json:"email"`
		AppID             string `json:"appid"`
		AzpID             string `json:"azp"`
		OID               string `json:"oid"`
		TID               string `json:"tid"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return unknownIdentity, ""
	}
	for _, name := range []string{claims.UPN, claims.PreferredUsername, claims.UniqueName, claims.Email} {
		if name != "" {
			return name, claims.TID
		}
	}
	switch {
	case claims.AppID != "":
		return "app " + claims.AppID, claims.TID
	case claims.AzpID != "":
		return "app " + claims.AzpID, claims.TID
	case claims.OID != "":
		return "object " + claims.OID, claims.TID
	}
	return unknownIdentity, claims.TID
}

// resolveSubscription picks the configured subscription, else the one in
// AZURE_SUBSCRIPTION_ID.
func resolveSubscription(configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	if env := os.Getenv(subscriptionEnv); env != "" {
		return env, nil
	}
	return "", errors.New("no subscription: set subscription in clouds.azure or " + subscriptionEnv)
}

// hintError adds a hint on how to fix an authentication problem.
type hintError struct {
	err  error
	hint string
}

func (e *hintError) Error() string { return fmt.Sprintf("%v (%s)", e.err, e.hint) }
func (e *hintError) Unwrap() error { return e.err }

func wrapHint(err error, hint string) error {
	if err == nil {
		return nil
	}
	return &hintError{err: err, hint: hint}
}

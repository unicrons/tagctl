package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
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

// newCredential builds the credential; tests replace it.
var newCredential = func() (azcore.TokenCredential, string, error) {
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return nil, "", err
	}
	return cred, "default credential chain", nil
}

// findCredentials builds the credential and gets a token, so a missing login
// fails before any listing with a hint on how to log in.
func findCredentials(ctx context.Context) (credentials, error) {
	cred, via, err := newCredential()
	if err != nil {
		return credentials{}, wrapHint(err, loginHint)
	}
	token, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{managementScope}})
	if err != nil {
		return credentials{}, wrapHint(err, loginHint)
	}
	identity, tenant := tokenIdentity(token.Token)
	return credentials{cred: cred, identity: identity, tenant: tenant, via: via}, nil
}

const loginHint = "log in with 'az login', or set AZURE_CLIENT_ID, AZURE_TENANT_ID and AZURE_CLIENT_SECRET for a service principal"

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

package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"

	"github.com/unicrons/tagctl/internal/config"
)

// fakeToken builds an unsigned JWT carrying the claims.
func fakeToken(claims map[string]string) string {
	payload, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

// fakeCred is an azcore.TokenCredential returning a fixed token or error.
type fakeCred struct {
	token string
	err   error
}

func (f fakeCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: f.token, ExpiresOn: time.Now().Add(time.Hour)}, f.err
}

func useCredential(t *testing.T, cred azcore.TokenCredential, err error) {
	t.Helper()
	original := newCredential
	resetCredentials()
	newCredential = func(config.AzureAccount) (azcore.TokenCredential, string, error) { return cred, "test chain", err }
	t.Cleanup(func() {
		newCredential = original
		resetCredentials()
	})
}

func TestTokenIdentity(t *testing.T) {
	tests := []struct {
		claims       map[string]string
		want, tenant string
	}{
		{map[string]string{"upn": "ana@contoso.com", "tid": "t1"}, "ana@contoso.com", "t1"},
		{map[string]string{"unique_name": "live.com#bob@outlook.com"}, "live.com#bob@outlook.com", ""},
		{map[string]string{"appid": "11111111-2222", "oid": "o"}, "app 11111111-2222", ""},
		{map[string]string{"azp": "33333333"}, "app 33333333", ""},
		{map[string]string{"oid": "abc", "tid": "t2"}, "object abc", "t2"},
		{map[string]string{}, unknownIdentity, ""},
	}
	for _, tt := range tests {
		identity, tenant := tokenIdentity(fakeToken(tt.claims))
		if identity != tt.want || tenant != tt.tenant {
			t.Errorf("tokenIdentity(%v) = %q, %q, want %q, %q", tt.claims, identity, tenant, tt.want, tt.tenant)
		}
	}
	for _, bad := range []string{"", "a.b", "a.!!!.c", "a." + base64.RawURLEncoding.EncodeToString([]byte("not json")) + ".c"} {
		if identity, _ := tokenIdentity(bad); identity != unknownIdentity {
			t.Errorf("tokenIdentity(%q) = %q, want %q", bad, identity, unknownIdentity)
		}
	}
}

func TestResolveSubscription(t *testing.T) {
	t.Setenv(subscriptionEnv, "")
	if _, err := resolveSubscription(""); err == nil || !strings.Contains(err.Error(), subscriptionEnv) {
		t.Errorf("error = %v, want it to name %s", err, subscriptionEnv)
	}
	t.Setenv(subscriptionEnv, "from-env")
	if got, _ := resolveSubscription(""); got != "from-env" {
		t.Errorf("resolveSubscription() = %q", got)
	}
	if got, _ := resolveSubscription("configured"); got != "configured" {
		t.Errorf("resolveSubscription() = %q, want the configured one first", got)
	}
}

func TestFindCredentials(t *testing.T) {
	useCredential(t, fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com", "tid": "tenant"})}, nil)
	creds, err := findCredentials(context.Background(), config.AzureAccount{})
	if err != nil || creds.identity != "ana@contoso.com" || creds.tenant != "tenant" || creds.via != "test chain" {
		t.Errorf("findCredentials() = %+v, %v", creds, err)
	}

	useCredential(t, fakeCred{err: errors.New("no login")}, nil)
	if _, err = findCredentials(context.Background(), config.AzureAccount{}); err == nil || !strings.Contains(err.Error(), "az login") {
		t.Errorf("error = %v, want the login hint", err)
	}

	useCredential(t, nil, errors.New("bad environment"))
	if _, err = findCredentials(context.Background(), config.AzureAccount{}); err == nil || !strings.Contains(err.Error(), "bad environment") {
		t.Errorf("error = %v", err)
	}
}

func TestNewCredential_Modes(t *testing.T) {
	t.Setenv("AZURE_TENANT_ID", "")
	t.Setenv("AZURE_CLIENT_ID", "")
	tests := []struct {
		account config.AzureAccount
		via     string
		wantErr bool
	}{
		{config.AzureAccount{}, "default credential chain", false},
		{config.AzureAccount{Auth: config.AzureAuthCLI, TenantID: "contoso.onmicrosoft.com"}, "az cli", false},
		{config.AzureAccount{Auth: config.AzureAuthBrowser, TenantID: "contoso.onmicrosoft.com"}, "browser login", false},
		{config.AzureAccount{Auth: config.AzureAuthManagedIdentity}, "managed identity", false},
		{config.AzureAccount{Auth: config.AzureAuthManagedIdentity, ManagedIdentityClientID: "11111111-2222-3333-4444-555555555555"}, "user-assigned managed identity", false},
		{config.AzureAccount{Auth: config.AzureAuthServicePrincipalEnv}, "service principal (environment)", true},
	}
	for _, tt := range tests {
		cred, via, err := newCredential(tt.account)
		if via != tt.via || (err != nil) != tt.wantErr || (err == nil && cred == nil) {
			t.Errorf("newCredential(%+v) = %v, %q, %v; want via %q, error %v", tt.account, cred, via, err, tt.via, tt.wantErr)
		}
	}
}

func TestFindCredentials_SharedPerAuth(t *testing.T) {
	calls := 0
	original := newCredential
	resetCredentials()
	newCredential = func(config.AzureAccount) (azcore.TokenCredential, string, error) {
		calls++
		return fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com"})}, "test", nil
	}
	t.Cleanup(func() {
		newCredential = original
		resetCredentials()
	})

	ctx := context.Background()
	for _, account := range []config.AzureAccount{
		{Subscription: "a", Auth: config.AzureAuthCLI},
		{Subscription: "b", Auth: config.AzureAuthCLI},
		{Subscription: "c", Auth: config.AzureAuthCLI, TenantID: "other.onmicrosoft.com"},
	} {
		if _, err := findCredentials(ctx, account); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Errorf("credentials built %d times, want once per auth and tenant (2)", calls)
	}
}

func TestLoginHint(t *testing.T) {
	for auth, want := range map[string]string{
		config.AzureAuthDefault:             "az login",
		config.AzureAuthCLI:                 "az login",
		config.AzureAuthServicePrincipalEnv: "AZURE_CLIENT_SECRET",
		config.AzureAuthBrowser:             "tenant",
		config.AzureAuthManagedIdentity:     "only available on Azure",
	} {
		if got := loginHint(auth); !strings.Contains(got, want) {
			t.Errorf("loginHint(%q) = %q, want %q in it", auth, got, want)
		}
	}
}

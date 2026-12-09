package azure

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"

	"github.com/unicrons/tagctl/internal/config"
)

type fakeSubscriptions struct {
	subscriptions []Subscription
	err           error
}

func (f fakeSubscriptions) List(_ context.Context, each func(Subscription)) error {
	for _, s := range f.subscriptions {
		each(s)
	}
	return f.err
}

func useSubscriptions(t *testing.T, api subscriptionAPI) {
	t.Helper()
	original := newSubscriptionAPI
	newSubscriptionAPI = func(azcore.TokenCredential) (subscriptionAPI, error) { return api, nil }
	t.Cleanup(func() { newSubscriptionAPI = original })
}

func TestDiscoverSubscriptions(t *testing.T) {
	t.Setenv(subscriptionEnv, "")
	useCredential(t, fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com"})}, nil)
	useSubscriptions(t, fakeSubscriptions{subscriptions: []Subscription{{ID: "b", Name: "Prod"}, {ID: "a", Name: "Dev"}}})

	got, err := DiscoverSubscriptions(context.Background(), config.AzureAccount{Auth: config.AzureAuthCLI})
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].Name != "Prod" {
		t.Errorf("DiscoverSubscriptions() = %+v, %v, want both, sorted", got, err)
	}

	t.Setenv(subscriptionEnv, "pinned")
	if got, err = DiscoverSubscriptions(context.Background(), config.AzureAccount{}); err != nil || len(got) != 1 || got[0].ID != "pinned" {
		t.Errorf("DiscoverSubscriptions() = %+v, %v, want only %s", got, err, subscriptionEnv)
	}
}

func TestDiscoverSubscriptions_Errors(t *testing.T) {
	t.Setenv(subscriptionEnv, "")
	useCredential(t, fakeCred{err: errors.New("expired")}, nil)
	if _, err := DiscoverSubscriptions(context.Background(), config.AzureAccount{}); err == nil || !strings.Contains(err.Error(), "az login") {
		t.Errorf("error = %v, want the login hint", err)
	}

	useCredential(t, fakeCred{token: fakeToken(map[string]string{"upn": "ana@contoso.com"})}, nil)
	useSubscriptions(t, fakeSubscriptions{err: errors.New("AuthorizationFailed")})
	if _, err := DiscoverSubscriptions(context.Background(), config.AzureAccount{}); err == nil || !strings.Contains(err.Error(), "AuthorizationFailed") {
		t.Errorf("error = %v", err)
	}
}

func TestRestSubscriptions_SkipsDisabled(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/subscriptions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"value":[
			{"subscriptionId":"a","displayName":"Dev","tenantId":"t","state":"Enabled"},
			{"subscriptionId":"b","displayName":"Old","state":"Disabled"},
			{"subscriptionId":"c","displayName":"Late","state":"PastDue"},
			{"subscriptionId":"d","state":"Deleted"}]}`)
	}))
	t.Cleanup(server.Close)
	original := clientOptions
	clientOptions = func() *arm.ClientOptions { return localOptions(server) }
	t.Cleanup(func() { clientOptions = original })

	api, err := newSubscriptionAPI(fakeCred{token: fakeToken(map[string]string{})})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err = api.List(context.Background(), func(s Subscription) { ids = append(ids, s.ID+":"+s.Name) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{"a:Dev", "c:Late"}) {
		t.Errorf("subscriptions = %v, want the readable ones", ids)
	}
}

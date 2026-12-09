package gcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/oauth2"
	"google.golang.org/api/option"

	"github.com/unicrons/tagctl/internal/config"
)

func TestDescribeCredentials(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		env          string
		wantIdentity string
		wantVia      string
	}{
		{"metadata server", "", "", "", "metadata server"},
		{"gcloud login", `{"type":"authorized_user","client_id":"x","refresh_token":"secret"}`, "", "", "gcloud adc"},
		{"key file from the env", `{"type":"service_account","client_email":"scan@p.iam.gserviceaccount.com","private_key":"secret"}`,
			"/keys/scan.json", "scan@p.iam.gserviceaccount.com", "service account key ($GOOGLE_APPLICATION_CREDENTIALS)"},
		{"impersonation", `{"type":"impersonated_service_account","service_account_impersonation_url":"https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/tagctl@p.iam.gserviceaccount.com:generateAccessToken"}`,
			"", "tagctl@p.iam.gserviceaccount.com", "gcloud adc + impersonation"},
		{"workload identity federation", `{"type":"external_account"}`, "", "", "workload identity federation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity, via := describeCredentials([]byte(tt.raw), tt.env)
			if identity != tt.wantIdentity || via != tt.wantVia {
				t.Errorf("describeCredentials() = %q, %q, want %q, %q", identity, via, tt.wantIdentity, tt.wantVia)
			}
		})
	}
}

func TestTokenEmail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("access_token") {
		case "good":
			_, _ = w.Write([]byte(`{"email":"me@example.com","expires_in":"3599"}`))
		case "no-email":
			_, _ = w.Write([]byte(`{"expires_in":"3599"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	original := tokenInfoURL
	tokenInfoURL = server.URL
	t.Cleanup(func() { tokenInfoURL = original })

	for token, want := range map[string]string{"good": "me@example.com", "no-email": "unknown", "bad": "unknown"} {
		if got := tokenEmail(context.Background(), server.Client(), token); got != want {
			t.Errorf("tokenEmail(%q) = %q, want %q", token, got, want)
		}
	}
}

func TestResolveProject(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("CLOUDSDK_CORE_PROJECT", "from-gcloud")
	if got := resolveProject("configured", "creds"); got != "configured" {
		t.Errorf("configured project = %q", got)
	}
	if got := resolveProject("", "creds"); got != "creds" {
		t.Errorf("credentials project = %q", got)
	}
	if got := resolveProject("", ""); got != "from-gcloud" {
		t.Errorf("environment project = %q", got)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "from-env")
	if got := resolveProject("", ""); got != "from-env" {
		t.Errorf("GOOGLE_CLOUD_PROJECT = %q, want it to win", got)
	}
}

// tokenServer issues OAuth2 tokens for a service account key and, at the IAM
// Credentials path, impersonated tokens; denyImpersonation refuses those.
func tokenServer(t *testing.T, denyImpersonation bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token":
			_, _ = io.WriteString(w, `{"access_token":"base-token","token_type":"Bearer","expires_in":3600}`)
		case strings.HasSuffix(r.URL.Path, ":generateAccessToken"):
			if denyImpersonation {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":{"code":403,"message":"Permission 'iam.serviceAccounts.getAccessToken' denied","status":"PERMISSION_DENIED"}}`)
				return
			}
			if r.Header.Get("Authorization") != "Bearer base-token" {
				t.Errorf("impersonation called with %q, want the base token", r.Header.Get("Authorization"))
			}
			_, _ = io.WriteString(w, `{"accessToken":"impersonated","expireTime":"2099-01-01T00:00:00Z"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// writeKeyFile writes a service account key whose token endpoint is server.
func writeKeyFile(t *testing.T, server *httptest.Server, keyType string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	raw, _ := json.Marshal(map[string]string{
		"type": keyType, "project_id": "key-project", "private_key_id": "k1", "private_key": string(pemKey),
		"client_email": "scan@key-project.iam.gserviceaccount.com", "client_id": "1", "token_uri": server.URL + "/token",
	})
	path := filepath.Join(t.TempDir(), "key.json")
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFindCredentials_KeyFile(t *testing.T) {
	server := tokenServer(t, false)
	creds, err := findCredentials(context.Background(), config.GCPAccount{CredentialsFile: writeKeyFile(t, server, "service_account")})
	if err != nil {
		t.Fatal(err)
	}
	if creds.identity != "scan@key-project.iam.gserviceaccount.com" || creds.via != "credentials file" || creds.project != "key-project" {
		t.Errorf("credentials = %+v", creds)
	}
}

func TestFindCredentials_KeyFileErrors(t *testing.T) {
	server := tokenServer(t, false)
	for name, tt := range map[string]struct{ path, want string }{
		"missing file":          {filepath.Join(t.TempDir(), "none.json"), "no such file"},
		"not a service account": {writeKeyFile(t, server, "external_account"), `not a service account key (type "external_account")`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := findCredentials(context.Background(), config.GCPAccount{CredentialsFile: tt.path})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("findCredentials() = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFindCredentials_Impersonation(t *testing.T) {
	for _, deny := range []bool{false, true} {
		server := tokenServer(t, deny)
		original := impersonationOptions
		impersonationOptions = func(base oauth2.TokenSource) []option.ClientOption {
			return []option.ClientOption{option.WithHTTPClient(&http.Client{Transport: localTransport{server: server, tokens: base}})}
		}
		t.Cleanup(func() { impersonationOptions = original })

		account := config.GCPAccount{
			CredentialsFile:           writeKeyFile(t, server, "service_account"),
			ImpersonateServiceAccount: "tagctl@target-project.iam.gserviceaccount.com",
		}
		creds, err := findCredentials(context.Background(), account)
		if deny {
			if err == nil || !strings.Contains(err.Error(), "roles/iam.serviceAccountTokenCreator on tagctl@target-project.iam.gserviceaccount.com") {
				t.Errorf("denied impersonation error = %v, want the missing grant named", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		token, _ := creds.tokens.Token()
		if creds.identity != account.ImpersonateServiceAccount || creds.via != "credentials file + impersonation" || token.AccessToken != "impersonated" {
			t.Errorf("credentials = %+v, token %q", creds, token.AccessToken)
		}
	}
}

func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := expandHome("~/keys/a.json"); got != filepath.Join(home, "keys/a.json") {
		t.Errorf("expandHome = %q", got)
	}
	if got := expandHome("/abs/a.json"); got != "/abs/a.json" {
		t.Errorf("expandHome(abs) = %q", got)
	}
}

// localTransport sends every request to server, authorised with tokens, so
// no test reaches Google.
type localTransport struct {
	server *httptest.Server
	tokens oauth2.TokenSource
}

func (l localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	target, err := url.Parse(l.server.URL)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = target.Scheme, target.Host, target.Host
	token, err := l.tokens.Token()
	if err != nil {
		return nil, err
	}
	token.SetAuthHeader(r)
	return http.DefaultTransport.RoundTrip(r)
}

package gcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
)

// cloudPlatformScope covers every API tagctl calls.
const cloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

// credentialsEnv is the variable Application Default Credentials read a
// credentials file from.
const credentialsEnv = "GOOGLE_APPLICATION_CREDENTIALS" //nolint:gosec // the variable's name, not a credential

// projectEnvs name the project when the configuration and the credentials do not.
var projectEnvs = []string{"GOOGLE_CLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT"}

// credentials is what Application Default Credentials resolved to.
type credentials struct {
	tokens   oauth2.TokenSource
	project  string
	identity string
	via      string
}

// findCredentials resolves Application Default Credentials: the file in
// GOOGLE_APPLICATION_CREDENTIALS, the gcloud application-default login, or
// the metadata server. It fetches a token, so bad credentials fail here.
var findCredentials = func(ctx context.Context) (credentials, error) {
	creds, err := google.FindDefaultCredentials(ctx, cloudPlatformScope)
	if err != nil {
		return credentials{}, provider.NewProviderError(providerName, "find_credentials", "",
			wrapHint(err, "run 'gcloud auth application-default login' or set "+credentialsEnv))
	}
	token, err := creds.TokenSource.Token()
	if err != nil {
		return credentials{}, provider.NewProviderError(providerName, "get_token", "", err)
	}
	identity, via := describeCredentials(creds.JSON, os.Getenv(credentialsEnv))
	if identity == "" {
		identity = tokenEmail(ctx, http.DefaultClient, token.AccessToken)
	}
	return credentials{tokens: creds.TokenSource, project: creds.ProjectID, identity: identity, via: via}, nil
}

// credentialsFile is the subset of an ADC JSON file tagctl describes.
type credentialsFile struct {
	Type                           string `json:"type"`
	ClientEmail                    string `json:"client_email"`
	ServiceAccountImpersonationURL string `json:"service_account_impersonation_url"`
}

// describeCredentials names the identity, when the file holds it, and where
// the credentials came from. It never returns a secret.
func describeCredentials(raw []byte, envPath string) (identity, via string) {
	if len(raw) == 0 {
		return "", "metadata server"
	}
	var file credentialsFile
	_ = json.Unmarshal(raw, &file)
	identity = file.ClientEmail
	if identity == "" {
		identity = impersonatedEmail(file.ServiceAccountImpersonationURL)
	}

	switch file.Type {
	case "service_account":
		via = "service account key"
	case "authorized_user":
		via = "gcloud adc"
	case "impersonated_service_account":
		via = "gcloud adc + impersonation"
	case "external_account":
		via = "workload identity federation"
	default:
		via = "adc"
	}
	if envPath != "" {
		via += " ($" + credentialsEnv + ")"
	}
	return identity, via
}

// impersonatedEmail extracts the service account of a
// .../serviceAccounts/<email>:generateAccessToken URL.
func impersonatedEmail(u string) string {
	_, rest, ok := strings.Cut(u, "/serviceAccounts/")
	if !ok {
		return ""
	}
	email, _, _ := strings.Cut(rest, ":")
	return email
}

// tokenInfoURL answers with the e-mail a token belongs to; tests replace it.
var tokenInfoURL = "https://oauth2.googleapis.com/tokeninfo" //nolint:gosec // a public endpoint, not a credential

// unknownIdentity is shown when the credentials do not say whose they are.
const unknownIdentity = "unknown"

// tokenEmail asks Google whose token this is. It is best effort: user
// credentials without the e-mail scope and failures give "unknown".
func tokenEmail(ctx context.Context, client *http.Client, token string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenInfoURL,
		strings.NewReader(url.Values{"access_token": {token}}.Encode()))
	if err != nil {
		return unknownIdentity
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		log.Debug("GCP: tokeninfo failed: %v", err)
		return unknownIdentity
	}
	defer func() { _ = resp.Body.Close() }()
	var info struct {
		Email string `json:"email"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&info) != nil || info.Email == "" {
		return unknownIdentity
	}
	return info.Email
}

// resolveProject picks the configured project, else the one the credentials
// carry, else the environment's.
func resolveProject(configured, fromCredentials string) string {
	if configured != "" {
		return configured
	}
	if fromCredentials != "" {
		return fromCredentials
	}
	for _, env := range projectEnvs {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	return ""
}

type hintError struct {
	err  error
	hint string
}

func (e hintError) Error() string { return e.err.Error() + " (" + e.hint + ")" }
func (e hintError) Unwrap() error { return e.err }

func wrapHint(err error, hint string) error { return hintError{err: err, hint: hint} }

package gcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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

package aws

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
)

type mockSTSClient struct {
	input *sts.AssumeRoleInput
}

func (m *mockSTSClient) AssumeRole(ctx context.Context, params *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	m.input = params
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{
		AccessKeyId: aws.String("ASIA"), SecretAccessKey: aws.String("s"), SessionToken: aws.String("t"),
		Expiration: aws.Time(time.Now().Add(time.Hour)),
	}}, nil
}

func TestAssumeRole_Defaults(t *testing.T) {
	mock := &mockSTSClient{}
	cfg := assumeRoleWith(aws.Config{}, mock, cfgpkg.AWSAccount{RoleARN: "arn:aws:iam::111111111111:role/Audit"})

	creds, err := cfg.Credentials.Retrieve(context.Background())
	if err != nil || creds.AccessKeyID != "ASIA" {
		t.Fatalf("creds = %+v, err = %v", creds, err)
	}
	in := mock.input
	if aws.ToString(in.RoleArn) != "arn:aws:iam::111111111111:role/Audit" || aws.ToString(in.RoleSessionName) != defaultRoleSessionName {
		t.Errorf("input = %+v", in)
	}
	if aws.ToInt32(in.DurationSeconds) != 3600 {
		t.Errorf("DurationSeconds = %d, want the one-hour default", aws.ToInt32(in.DurationSeconds))
	}
	if in.ExternalId != nil || in.SerialNumber != nil {
		t.Errorf("unset options must not be sent, got %+v", in)
	}
}

func TestAssumeRole_Options(t *testing.T) {
	mock := &mockSTSClient{}
	cfg := assumeRoleWith(aws.Config{}, mock, cfgpkg.AWSAccount{
		RoleARN: "arn:aws:iam::111111111111:role/Audit", ExternalID: "ext", SessionDuration: 1800, RoleSessionName: "audit",
	})
	if _, err := cfg.Credentials.Retrieve(context.Background()); err != nil {
		t.Fatal(err)
	}
	in := mock.input
	if aws.ToString(in.ExternalId) != "ext" || aws.ToInt32(in.DurationSeconds) != 1800 || aws.ToString(in.RoleSessionName) != "audit" {
		t.Errorf("input = %+v", in)
	}
}

func TestReadMFAToken(t *testing.T) {
	errNoTTY := errors.New("inappropriate ioctl for device")
	cases := []struct {
		name         string
		stdin        string
		isTerminal   bool
		password     string
		passwordErr  error
		want         string
		wantPrompt   string
		wantErr      error
		wantPassword bool
	}{
		{name: "terminal reads without echo", stdin: "leaked\n", isTerminal: true, password: " 123456 ", want: "123456", wantPrompt: "MFA token code: \n", wantPassword: true},
		{name: "terminal error is wrapped", isTerminal: true, passwordErr: errNoTTY, wantPrompt: "MFA token code: \n", wantErr: errNoTTY, wantPassword: true},
		{name: "pipe reads one line", stdin: "654321\nextra\n", want: "654321", wantPrompt: "MFA token code: "},
		{name: "pipe without a line fails", stdin: "", wantPrompt: "MFA token code: ", wantErr: io.EOF},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var prompt bytes.Buffer
			passwordRead := false
			readPassword := func() ([]byte, error) {
				passwordRead = true
				return []byte(tc.password), tc.passwordErr
			}

			got, err := readMFAToken(&prompt, strings.NewReader(tc.stdin), tc.isTerminal, readPassword)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("token = %q, want %q", got, tc.want)
			}
			if prompt.String() != tc.wantPrompt {
				t.Errorf("prompt = %q, want %q", prompt.String(), tc.wantPrompt)
			}
			if passwordRead != tc.wantPassword {
				t.Errorf("no-echo read used = %v, want %v", passwordRead, tc.wantPassword)
			}
		})
	}
}

func TestInitialRegion(t *testing.T) {
	cases := []struct {
		resolved   string
		configured []string
		want       string
	}{
		{"eu-west-1", []string{"us-west-2"}, "eu-west-1"},
		{"", []string{"us-gov-west-1", "us-gov-east-1"}, "us-gov-west-1"},
		{"", nil, defaultRegion},
	}
	for _, tc := range cases {
		if got := initialRegion(tc.resolved, tc.configured); got != tc.want {
			t.Errorf("initialRegion(%q, %v) = %q, want %q", tc.resolved, tc.configured, got, tc.want)
		}
	}
}

type mockMFALister struct {
	serials []string
	err     error
}

func (m mockMFALister) ListMFADevices(context.Context, *iam.ListMFADevicesInput, ...func(*iam.Options)) (*iam.ListMFADevicesOutput, error) {
	if m.err != nil {
		return nil, m.err
	}
	out := &iam.ListMFADevicesOutput{}
	for _, serial := range m.serials {
		out.MFADevices = append(out.MFADevices, iamtypes.MFADevice{SerialNumber: aws.String(serial)})
	}
	return out, nil
}

func TestDiscoverMFASerial(t *testing.T) {
	const (
		phone = "arn:aws:iam::111111111111:mfa/phone"
		key   = "arn:aws:iam::111111111111:u2f/user/me/key"
	)
	tests := []struct {
		name        string
		lister      mockMFALister
		input       string
		interactive bool
		want        string
		wantErr     string
		wantPrompt  string
	}{
		{name: "one device", lister: mockMFALister{serials: []string{phone}}, want: phone, wantPrompt: "Using MFA device " + phone},
		{name: "no device", lister: mockMFALister{}, wantErr: "has no MFA device"},
		{name: "not an IAM user", lister: mockMFALister{err: errors.New("ValidationError: must specify userName")}, wantErr: "--mfa needs IAM user credentials"},
		{name: "several devices on a pipe", lister: mockMFALister{serials: []string{phone, key}}, wantErr: "has 2 MFA devices"},
		{name: "several devices, second chosen", lister: mockMFALister{serials: []string{phone, key}}, input: "2\n", interactive: true, want: key, wantPrompt: "MFA device [1-2]: "},
		{name: "choice out of range", lister: mockMFALister{serials: []string{phone, key}}, input: "3\n", interactive: true, wantErr: "between 1 and 2"},
		{name: "choice not a number", lister: mockMFALister{serials: []string{phone, key}}, input: "phone\n", interactive: true, wantErr: "not a number"},
		{name: "no answer", lister: mockMFALister{serials: []string{phone, key}}, input: "", interactive: true, wantErr: "reading the MFA device choice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var prompt bytes.Buffer
			got, err := discoverMFASerial(context.Background(), tt.lister, &prompt, strings.NewReader(tt.input), tt.interactive)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("discoverMFASerial() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("discoverMFASerial() = %q, %v, want %q", got, err, tt.want)
			}
			if !strings.Contains(prompt.String(), tt.wantPrompt) {
				t.Errorf("prompt = %q, want it to contain %q", prompt.String(), tt.wantPrompt)
			}
		})
	}
}

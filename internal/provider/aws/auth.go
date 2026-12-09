package aws

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"golang.org/x/term"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
)

// AssumeRole defaults: the session name identifies tagctl in CloudTrail and
// the duration matches STS's own default rather than the SDK's 15 minutes.
const (
	defaultRoleSessionName = "tagctl"
	defaultSessionDuration = time.Hour
)

// assumeRole replaces the credentials of cfg with the role in account,
// refreshed automatically before they expire.
func assumeRole(cfg aws.Config, account cfgpkg.AWSAccount) aws.Config {
	return assumeRoleWith(cfg, sts.NewFromConfig(cfg), account)
}

func assumeRoleWith(cfg aws.Config, client stscreds.AssumeRoleAPIClient, account cfgpkg.AWSAccount) aws.Config {
	log.Info("AWS: Assuming role %s", account.RoleARN)
	provider := stscreds.NewAssumeRoleProvider(client, account.RoleARN, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = account.RoleSessionName
		if o.RoleSessionName == "" {
			o.RoleSessionName = defaultRoleSessionName
		}
		if account.ExternalID != "" {
			o.ExternalID = aws.String(account.ExternalID)
		}
		o.Duration = defaultSessionDuration
		if account.SessionDuration > 0 {
			o.Duration = time.Duration(account.SessionDuration) * time.Second
		}
		if account.MFASerial != "" {
			o.SerialNumber = aws.String(account.MFASerial)
			o.TokenProvider = mfaTokenFromStdin
		}
	})
	cfg.Credentials = aws.NewCredentialsCache(provider)
	return cfg
}

// mfaTokenFromStdin prompts on stderr so the code never lands in a report
// redirected from stdout.
func mfaTokenFromStdin() (string, error) {
	fd := int(os.Stdin.Fd())
	return readMFAToken(os.Stderr, os.Stdin, term.IsTerminal(fd), func() ([]byte, error) {
		return term.ReadPassword(fd)
	})
}

// readMFAToken reads the code without echo from a terminal and as a plain
// line from a pipe, where there is nothing to hide and no terminal to configure.
func readMFAToken(prompt io.Writer, in io.Reader, isTerminal bool, readPassword func() ([]byte, error)) (string, error) {
	fmt.Fprint(prompt, "MFA token code: ")
	if isTerminal {
		code, err := readPassword()
		// The typed Enter is not echoed either, so the next line would join the prompt.
		fmt.Fprintln(prompt)
		if err != nil {
			return "", fmt.Errorf("reading MFA token: %w", err)
		}
		return strings.TrimSpace(string(code)), nil
	}
	code, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("reading MFA token: %w", err)
	}
	return strings.TrimSpace(code), nil
}

// mfaDeviceLister is the IAM call --mfa uses to find the device.
type mfaDeviceLister interface {
	ListMFADevices(ctx context.Context, params *iam.ListMFADevicesInput, optFns ...func(*iam.Options)) (*iam.ListMFADevicesOutput, error)
}

// mfaSerialFromIAM finds the MFA device of the base identity for --mfa,
// asking on stderr which one when it has several and stdin is a terminal.
func mfaSerialFromIAM(ctx context.Context, cfg aws.Config) (string, error) {
	return discoverMFASerial(ctx, iam.NewFromConfig(cfg), os.Stderr, os.Stdin, term.IsTerminal(int(os.Stdin.Fd())))
}

// discoverMFASerial lists the MFA devices of the caller: one is used as is,
// several are offered as a numbered choice on a terminal and rejected
// otherwise, none is an error. ListMFADevices without a user name only
// answers for IAM users, so other identities are told to pass the serial.
func discoverMFASerial(ctx context.Context, client mfaDeviceLister, prompt io.Writer, in io.Reader, interactive bool) (string, error) {
	var serials []string
	paginator := iam.NewListMFADevicesPaginator(client, &iam.ListMFADevicesInput{})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return "", fmt.Errorf("listing the MFA devices of the base identity (--mfa needs IAM user credentials; pass --mfa-serial otherwise): %w", err)
		}
		for _, device := range page.MFADevices {
			serials = append(serials, aws.ToString(device.SerialNumber))
		}
	}

	switch {
	case len(serials) == 0:
		return "", errors.New("the base identity has no MFA device; register one or pass --mfa-serial")
	case len(serials) == 1:
		fmt.Fprintf(prompt, "Using MFA device %s\n", log.Printable(serials[0]))
		return serials[0], nil
	case !interactive:
		return "", fmt.Errorf("the base identity has %d MFA devices (%s); pick one with --mfa-serial",
			len(serials), log.Printable(strings.Join(serials, ", ")))
	}

	fmt.Fprintln(prompt, "The base identity has several MFA devices:")
	for i, serial := range serials {
		fmt.Fprintf(prompt, "  %d) %s\n", i+1, log.Printable(serial))
	}
	fmt.Fprintf(prompt, "MFA device [1-%d]: ", len(serials))
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("reading the MFA device choice: %w", err)
	}
	choice, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || choice < 1 || choice > len(serials) {
		return "", fmt.Errorf("MFA device choice %q is not a number between 1 and %d", log.Printable(strings.TrimSpace(line)), len(serials))
	}
	return serials[choice-1], nil
}

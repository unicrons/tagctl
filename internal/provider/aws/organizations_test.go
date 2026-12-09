package aws

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"

	cfgpkg "github.com/unicrons/tagctl/internal/config"
)

// fakeOrganization serves accounts on two pages and an OU tree.
type fakeOrganization struct {
	accounts []orgtypes.Account
	children map[string][]orgtypes.Child
	err      error
}

func (f fakeOrganization) ListAccounts(_ context.Context, in *organizations.ListAccountsInput, _ ...func(*organizations.Options)) (*organizations.ListAccountsOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	half := len(f.accounts) / 2
	if in.NextToken == nil {
		return &organizations.ListAccountsOutput{Accounts: f.accounts[:half], NextToken: aws.String("p2")}, nil
	}
	return &organizations.ListAccountsOutput{Accounts: f.accounts[half:]}, nil
}

func (f fakeOrganization) ListChildren(_ context.Context, in *organizations.ListChildrenInput, _ ...func(*organizations.Options)) (*organizations.ListChildrenOutput, error) {
	var out []orgtypes.Child
	for _, c := range f.children[aws.ToString(in.ParentId)] {
		if c.Type == in.ChildType {
			out = append(out, c)
		}
	}
	return &organizations.ListChildrenOutput{Children: out}, nil
}

func member(id string, state orgtypes.AccountState) orgtypes.Account {
	return orgtypes.Account{Id: aws.String(id), Name: aws.String("acc-" + id), Arn: aws.String("arn:aws:organizations::999999999999:account/o-x/" + id), State: state}
}

func testOrganization() fakeOrganization {
	return fakeOrganization{
		accounts: []orgtypes.Account{
			member("333333333333", orgtypes.AccountStateActive),
			member("111111111111", orgtypes.AccountStateActive),
			member("222222222222", orgtypes.AccountStateSuspended),
			{Id: aws.String("444444444444"), Status: orgtypes.AccountStatusActive, Arn: aws.String("arn:aws-us-gov:organizations::9:account/o-x/444444444444")},
			member("555555555555", orgtypes.AccountStateActive),
			member("666666666666", orgtypes.AccountStateActive),
		},
		children: map[string][]orgtypes.Child{
			"ou-sand-boxes01": {
				{Id: aws.String("555555555555"), Type: orgtypes.ChildTypeAccount},
				{Id: aws.String("ou-sand-nested01"), Type: orgtypes.ChildTypeOrganizationalUnit},
			},
			"ou-sand-nested01": {{Id: aws.String("666666666666"), Type: orgtypes.ChildTypeAccount}},
		},
	}
}

func accountIDs(accounts []OrganizationAccount) string {
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	return strings.Join(ids, ",")
}

func TestOrganizationAccounts(t *testing.T) {
	tests := []struct {
		name string
		org  cfgpkg.AWSOrganization
		want string
	}{
		{name: "every active account, sorted", want: "111111111111,333333333333,444444444444,555555555555,666666666666"},
		{name: "allow list", org: cfgpkg.AWSOrganization{Accounts: []string{"333333333333", "222222222222"}}, want: "333333333333"},
		{name: "excluded accounts", org: cfgpkg.AWSOrganization{ExcludeAccounts: []string{"111111111111", "444444444444"}}, want: "333333333333,555555555555,666666666666"},
		{name: "excluded OU and its nested OU", org: cfgpkg.AWSOrganization{ExcludeOUs: []string{"ou-sand-boxes01"}}, want: "111111111111,333333333333,444444444444"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := organizationAccountsFrom(context.Background(), testOrganization(), tt.org)
			if err != nil {
				t.Fatal(err)
			}
			if ids := accountIDs(got); ids != tt.want {
				t.Errorf("accounts = %s, want %s", ids, tt.want)
			}
		})
	}
}

func TestOrganizationAccounts_PartitionAndName(t *testing.T) {
	got, err := organizationAccountsFrom(context.Background(), testOrganization(), cfgpkg.AWSOrganization{Accounts: []string{"444444444444", "111111111111"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Name != "acc-111111111111" || got[0].Partition != "aws" || got[1].Partition != "aws-us-gov" {
		t.Errorf("accounts = %+v", got)
	}
}

func TestOrganizationAccounts_ListDenied(t *testing.T) {
	_, err := organizationAccountsFrom(context.Background(), fakeOrganization{err: errors.New("AccessDeniedException")}, cfgpkg.AWSOrganization{})
	if err == nil || !strings.Contains(err.Error(), "organizations:ListAccounts") {
		t.Errorf("error = %v, want the missing permission named", err)
	}
}

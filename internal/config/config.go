// Package config handles parsing and validation of tagctl configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/unicrons/tagctl/internal/equivalence"
	"github.com/unicrons/tagctl/internal/types"
)

// Config represents the complete tagctl configuration.
type Config struct {
	// Clouds defines the cloud accounts to scan.
	Clouds CloudsConfig `yaml:"clouds" mapstructure:"clouds"`

	// Policy defines the tag requirements.
	Policy PolicyConfig `yaml:"policy" mapstructure:"policy"`

	// Rules defines auto-fix rules.
	Rules RulesConfig `yaml:"rules" mapstructure:"rules"`

	// Ignore defines resources to skip.
	Ignore IgnoreConfig `yaml:"ignore" mapstructure:"ignore"`

	// Normalize configures tag value drift detection.
	Normalize NormalizeConfig `yaml:"normalize" mapstructure:"normalize"`

	// Cost tells tagctl cost where each cloud keeps its spend.
	Cost CostConfig `yaml:"cost" mapstructure:"cost"`
}

// CostConfig is where tagctl cost reads spend outside AWS, which needs none.
type CostConfig struct {
	GCP   GCPCost   `yaml:"gcp" mapstructure:"gcp"`
	Azure AzureCost `yaml:"azure" mapstructure:"azure"`
}

// GCPCost is the Cloud Billing export tagctl cost gcp queries.
type GCPCost struct {
	// BillingTable is the standard usage cost export table, as
	// project.dataset.table.
	BillingTable string `yaml:"billing_table" mapstructure:"billing_table"`
}

// AzureCost is the scope tagctl cost azure queries Cost Management at.
type AzureCost struct {
	// Scope is an ARM scope: /subscriptions/<id>, a resource group, a
	// management group or a billing account. Empty means the subscription of
	// the first clouds.azure entry.
	Scope string `yaml:"scope" mapstructure:"scope"`
}

// billingTablePattern is project.dataset.table, the project optionally with
// a domain prefix (example.com:project).
var billingTablePattern = regexp.MustCompile(`^([a-z0-9.-]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]\.[A-Za-z0-9_]+\.[A-Za-z0-9_$-]+$`)

// ValidAzureSubscription reports whether an Azure subscription id is a GUID.
func ValidAzureSubscription(id string) bool { return azureSubscriptionPattern.MatchString(id) }

// ValidBillingTable reports whether a Cloud Billing export table is written
// as project.dataset.table.
func ValidBillingTable(table string) bool { return billingTablePattern.MatchString(table) }

// azureScopePattern is the ARM scopes Cost Management answers for.
var azureScopePattern = regexp.MustCompile(`(?i)^/(subscriptions/[0-9a-f-]{36}(/resourceGroups/[-\w._()]{1,90})?|providers/Microsoft\.Management/managementGroups/[-\w._()]{1,90}|providers/Microsoft\.Billing/billingAccounts/[\w:._-]{1,200}(/(billingProfiles|departments|enrollmentAccounts|invoiceSections)/[\w:._-]{1,200})*)$`)

// ValidAzureCostScope reports whether s is a scope Cost Management answers
// for.
func ValidAzureCostScope(s string) bool { return azureScopePattern.MatchString(s) }

func (c CostConfig) validate() error {
	if c.GCP.BillingTable != "" && !ValidBillingTable(c.GCP.BillingTable) {
		return fmt.Errorf("cost.gcp.billing_table: %q is not project.dataset.table", c.GCP.BillingTable)
	}
	if c.Azure.Scope != "" && !ValidAzureCostScope(c.Azure.Scope) {
		return fmt.Errorf("cost.azure.scope: %q is not a subscription, resource group, management group or billing account scope", c.Azure.Scope)
	}
	return nil
}

// NormalizeConfig controls how tagctl groups tag values that look like
// variants of one another.
type NormalizeConfig struct {
	// MaxDistance is the edit distance under which two values are treated as
	// a typo of each other. 0 disables typo matching. Defaults to 1.
	MaxDistance *int `yaml:"max_distance" mapstructure:"max_distance"`

	// MatchAbbreviations groups a value with a longer one it is a prefix of,
	// which is what catches "prod" against "production". Defaults to true.
	MatchAbbreviations *bool `yaml:"match_abbreviations" mapstructure:"match_abbreviations"`

	// IgnoreTags are tag keys to leave alone, on top of the Name tag which is
	// always ignored because its values are unique by design.
	IgnoreTags []string `yaml:"ignore_tags" mapstructure:"ignore_tags"`
}

// CloudsConfig contains cloud provider configurations.
type CloudsConfig struct {
	AWS AWSAccounts `yaml:"aws" mapstructure:"aws"`

	// AWSOrganization scans every active member account of an AWS
	// Organization through a role of the same name in each.
	AWSOrganization *AWSOrganization `yaml:"aws_organization" mapstructure:"aws_organization"`

	// GCPOrganization scans every active project below a GCP organization
	// or folder.
	GCPOrganization *GCPOrganization `yaml:"gcp_organization" mapstructure:"gcp_organization"`

	GCP        []GCPAccount        `yaml:"gcp" mapstructure:"gcp"`
	Azure      []AzureAccount      `yaml:"azure" mapstructure:"azure"`
	Kubernetes []KubernetesCluster `yaml:"kubernetes" mapstructure:"kubernetes"`
}

// KubernetesCluster represents a Kubernetes cluster configuration.
type KubernetesCluster struct {
	// Name identifies this cluster; resources carry it as their account.
	Name string `yaml:"name" mapstructure:"name"`

	// Kubeconfig is the path to kubeconfig file or "in-cluster" for in-cluster config.
	Kubeconfig string `yaml:"kubeconfig" mapstructure:"kubeconfig"`

	// Context is the kubeconfig context to use (optional).
	Context string `yaml:"context" mapstructure:"context"`

	// Namespaces to scan. Empty list means all namespaces.
	Namespaces []string `yaml:"namespaces" mapstructure:"namespaces"`

	// ResourceTypes to scan. Empty list means KubernetesDefaultResourceTypes.
	ResourceTypes []string `yaml:"resource_types" mapstructure:"resource_types"`

	// Annotations makes annotations a second tag source: they are read next
	// to labels (a label wins on the same key), and apply writes a tag as an
	// annotation when its value is not a valid label value.
	Annotations bool `yaml:"annotations" mapstructure:"annotations"`
}

// Kubernetes resource types accepted in resource_types.
const (
	KubernetesPod         = "k8s_pod"
	KubernetesDeployment  = "k8s_deployment"
	KubernetesService     = "k8s_service"
	KubernetesNamespace   = "k8s_namespace"
	KubernetesConfigMap   = "k8s_configmap"
	KubernetesSecret      = "k8s_secret"
	KubernetesStatefulSet = "k8s_statefulset"
	KubernetesDaemonSet   = "k8s_daemonset"
	KubernetesJob         = "k8s_job"
	KubernetesCronJob     = "k8s_cronjob"
)

// KubernetesResourceTypes are every value resource_types accepts.
var KubernetesResourceTypes = []string{
	KubernetesPod,
	KubernetesDeployment,
	KubernetesService,
	KubernetesNamespace,
	KubernetesConfigMap,
	KubernetesSecret,
	KubernetesStatefulSet,
	KubernetesDaemonSet,
	KubernetesJob,
	KubernetesCronJob,
}

// KubernetesDefaultResourceTypes are scanned when resource_types is empty.
// Secrets are left out: they are scanned only when listed explicitly.
var KubernetesDefaultResourceTypes = []string{
	KubernetesPod,
	KubernetesDeployment,
	KubernetesService,
	KubernetesNamespace,
	KubernetesConfigMap,
	KubernetesStatefulSet,
	KubernetesDaemonSet,
	KubernetesJob,
	KubernetesCronJob,
}

func (k KubernetesCluster) validateResourceTypes(i int) error {
	seen := make(map[string]bool, len(k.ResourceTypes))
	for _, rt := range k.ResourceTypes {
		if !slices.Contains(KubernetesResourceTypes, rt) {
			return fmt.Errorf("kubernetes[%d]: unknown resource type %q (supported: %s)",
				i, rt, strings.Join(KubernetesResourceTypes, ", "))
		}
		if seen[rt] {
			return fmt.Errorf("kubernetes[%d]: resource type %q listed twice", i, rt)
		}
		seen[rt] = true
	}
	return nil
}

// AWSAccounts is the clouds.aws list of accounts.
type AWSAccounts []AWSAccount

// UnmarshalYAML also accepts a single account written as a mapping, which
// tagctl validate warns about.
func (a *AWSAccounts) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		node = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{node}}
	}
	return node.Decode((*[]AWSAccount)(a))
}

// AWSAccount represents an AWS account configuration.
//
// Credentials come from the SDK default chain (environment, shared config,
// SSO, container or instance role); Profile selects a shared config profile
// and RoleARN assumes a role on top of whatever the chain resolved.
type AWSAccount struct {
	// Profile is the AWS CLI profile name.
	Profile string `yaml:"profile" mapstructure:"profile"`

	// RoleARN is an IAM role to assume with the resolved credentials.
	RoleARN string `yaml:"role_arn" mapstructure:"role_arn"`

	// ExternalID is passed to AssumeRole when the role requires one.
	ExternalID string `yaml:"external_id" mapstructure:"external_id"`

	// SessionDuration of the assumed role in seconds (900 to 43200, default 3600).
	SessionDuration int `yaml:"session_duration" mapstructure:"session_duration"`

	// RoleSessionName identifies the assumed-role session in CloudTrail.
	RoleSessionName string `yaml:"role_session_name" mapstructure:"role_session_name"`

	// MFASerial is the MFA device ARN when the role requires MFA; the code is
	// read from stdin.
	MFASerial string `yaml:"mfa_serial" mapstructure:"mfa_serial"`

	// MFA finds the MFA device of the base identity with iam:ListMFADevices
	// when the role requires MFA and MFASerial is not set.
	MFA bool `yaml:"mfa" mapstructure:"mfa"`

	// Regions to scan.
	Regions []string `yaml:"regions" mapstructure:"regions"`

	// ExcludeRegions are left out of Regions, or of every enabled region.
	ExcludeRegions []string `yaml:"exclude_regions" mapstructure:"exclude_regions"`

	// RetriesMaxAttempts caps the attempts of each AWS call, the first one
	// included. 0 keeps AWS_MAX_ATTEMPTS, the profile's max_attempts or the
	// tagctl default.
	RetriesMaxAttempts int `yaml:"retries_max_attempts" mapstructure:"retries_max_attempts"`

	// Unknown collects keys that are not part of the schema.
	Unknown map[string]any `yaml:",inline" mapstructure:",remain"`
}

// AWSOrganization discovers the accounts of an AWS Organization. Each active
// member account becomes an AWSAccount that assumes RoleName in it with the
// credentials of Profile, which must be able to list the organization (the
// management account or a delegated administrator).
type AWSOrganization struct {
	// Profile holds the base credentials; empty means the SDK default chain.
	Profile string `yaml:"profile" mapstructure:"profile"`

	// RoleName is the role assumed in every member account.
	RoleName string `yaml:"role_name" mapstructure:"role_name"`

	// ExternalID, SessionDuration, RoleSessionName and MFASerial refine the
	// AssumeRole call as they do on an account.
	ExternalID      string `yaml:"external_id" mapstructure:"external_id"`
	SessionDuration int    `yaml:"session_duration" mapstructure:"session_duration"`
	RoleSessionName string `yaml:"role_session_name" mapstructure:"role_session_name"`
	MFASerial       string `yaml:"mfa_serial" mapstructure:"mfa_serial"`

	// Accounts, when set, keeps only these account ids.
	Accounts []string `yaml:"accounts" mapstructure:"accounts"`

	// ExcludeAccounts and ExcludeOUs leave accounts out, the OUs with every
	// account below them.
	ExcludeAccounts []string `yaml:"exclude_accounts" mapstructure:"exclude_accounts"`
	ExcludeOUs      []string `yaml:"exclude_ous" mapstructure:"exclude_ous"`

	// Regions, ExcludeRegions and RetriesMaxAttempts apply to every account.
	Regions            []string `yaml:"regions" mapstructure:"regions"`
	ExcludeRegions     []string `yaml:"exclude_regions" mapstructure:"exclude_regions"`
	RetriesMaxAttempts int      `yaml:"retries_max_attempts" mapstructure:"retries_max_attempts"`

	// Unknown collects keys that are not part of the schema.
	Unknown map[string]any `yaml:",inline" mapstructure:",remain"`
}

// Account returns the account entry of one member account, in the partition
// the organization reported.
func (o AWSOrganization) Account(partition, accountID string) AWSAccount {
	return AWSAccount{
		Profile:            o.Profile,
		RoleARN:            fmt.Sprintf("arn:%s:iam::%s:role/%s", partition, accountID, o.RoleName),
		ExternalID:         o.ExternalID,
		SessionDuration:    o.SessionDuration,
		RoleSessionName:    o.RoleSessionName,
		MFASerial:          o.MFASerial,
		Regions:            o.Regions,
		ExcludeRegions:     o.ExcludeRegions,
		RetriesMaxAttempts: o.RetriesMaxAttempts,
	}
}

// validate checks the organization block, through the account entry its
// members get.
func (o AWSOrganization) validate() error {
	for key := range o.Unknown {
		return fmt.Errorf("aws_organization: unknown field %q", key)
	}
	if o.RoleName == "" {
		return errors.New("aws_organization: role_name is required")
	}
	if !awsRoleNamePattern.MatchString(o.RoleName) {
		return fmt.Errorf("aws_organization: invalid role_name %q", o.RoleName)
	}
	for field, ids := range map[string][]string{"accounts": o.Accounts, "exclude_accounts": o.ExcludeAccounts} {
		for _, id := range ids {
			if !awsAccountIDPattern.MatchString(id) {
				return fmt.Errorf("aws_organization: invalid %s entry %q, want a 12-digit account id", field, id)
			}
		}
	}
	for _, ou := range o.ExcludeOUs {
		if !awsOUPattern.MatchString(ou) {
			return fmt.Errorf("aws_organization: invalid exclude_ous entry %q, want ou-xxxx-xxxxxxxx", ou)
		}
	}
	// A member account is an account entry with a role: its checks apply.
	member := o.Account("aws", "000000000000")
	for _, check := range []func(int) error{member.validateRole, member.validateRegions} {
		if err := check(0); err != nil {
			return fmt.Errorf("aws_organization: %s", strings.TrimPrefix(err.Error(), "aws[0]: "))
		}
	}
	if o.RetriesMaxAttempts < 0 {
		return errors.New("aws_organization: retries_max_attempts must be at least 1 (0 keeps the default)")
	}
	return nil
}

// GCP resource types, named as in the Terraform google provider.
const (
	GCPComputeInstance = "google_compute_instance"
	GCPComputeDisk     = "google_compute_disk"
	GCPStorageBucket   = "google_storage_bucket"
)

// GCPAccount is one Google Cloud project. Credentials come from Application
// Default Credentials; none are read from this file.
type GCPAccount struct {
	// Project is the project id. Empty means the project of the credentials
	// or of the environment (GOOGLE_CLOUD_PROJECT, gcloud's default).
	Project string `yaml:"project" mapstructure:"project"`

	// Regions limits the scan to these regions; empty means every region.
	Regions []string `yaml:"regions" mapstructure:"regions"`

	// CredentialsFile is the path of a service account key file, used
	// instead of Application Default Credentials. The key stays in its file.
	CredentialsFile string `yaml:"credentials_file" mapstructure:"credentials_file"`

	// ImpersonateServiceAccount is the e-mail of a service account to act
	// as; the base credentials need roles/iam.serviceAccountTokenCreator on it.
	ImpersonateServiceAccount string `yaml:"impersonate_service_account" mapstructure:"impersonate_service_account"`
}

// GCPOrganization discovers the projects below a GCP organization or folder,
// nested folders included. Each active project becomes a GCPAccount with the
// credentials, impersonation and regions of this block.
type GCPOrganization struct {
	// OrganizationID or FolderID (exactly one) is where discovery starts.
	OrganizationID string `yaml:"organization_id" mapstructure:"organization_id"`
	FolderID       string `yaml:"folder_id" mapstructure:"folder_id"`

	// Projects, when set, keeps only these project ids.
	Projects []string `yaml:"projects" mapstructure:"projects"`

	// ExcludeProjects and ExcludeFolders leave projects out, the folders
	// with every project below them.
	ExcludeProjects []string `yaml:"exclude_projects" mapstructure:"exclude_projects"`
	ExcludeFolders  []string `yaml:"exclude_folders" mapstructure:"exclude_folders"`

	// CredentialsFile, ImpersonateServiceAccount and Regions apply to the
	// discovery and to every project, as on a clouds.gcp entry.
	CredentialsFile           string   `yaml:"credentials_file" mapstructure:"credentials_file"`
	ImpersonateServiceAccount string   `yaml:"impersonate_service_account" mapstructure:"impersonate_service_account"`
	Regions                   []string `yaml:"regions" mapstructure:"regions"`

	// Unknown collects keys that are not part of the schema.
	Unknown map[string]any `yaml:",inline" mapstructure:",remain"`
}

// Parent is the resource name discovery starts from.
func (o GCPOrganization) Parent() string {
	if o.FolderID != "" {
		return "folders/" + o.FolderID
	}
	return "organizations/" + o.OrganizationID
}

// Account returns the clouds.gcp entry of one discovered project.
func (o GCPOrganization) Account(project string) GCPAccount {
	return GCPAccount{
		Project:                   project,
		Regions:                   o.Regions,
		CredentialsFile:           o.CredentialsFile,
		ImpersonateServiceAccount: o.ImpersonateServiceAccount,
	}
}

var gcpNumericID = regexp.MustCompile(`^[0-9]{1,20}$`)

func (o GCPOrganization) validate() error {
	for key := range o.Unknown {
		return fmt.Errorf("gcp_organization: unknown field %q", key)
	}
	switch {
	case o.OrganizationID == "" && o.FolderID == "":
		return errors.New("gcp_organization: organization_id or folder_id is required")
	case o.OrganizationID != "" && o.FolderID != "":
		return errors.New("gcp_organization: set organization_id or folder_id, not both")
	case o.OrganizationID != "" && !gcpNumericID.MatchString(o.OrganizationID):
		return fmt.Errorf("gcp_organization: invalid organization_id %q, want the numeric id", o.OrganizationID)
	case o.FolderID != "" && !gcpNumericID.MatchString(o.FolderID):
		return fmt.Errorf("gcp_organization: invalid folder_id %q, want the numeric id", o.FolderID)
	}
	for field, ids := range map[string][]string{"projects": o.Projects, "exclude_projects": o.ExcludeProjects} {
		for _, id := range ids {
			if !gcpProjectPattern.MatchString(id) {
				return fmt.Errorf("gcp_organization: invalid %s entry %q", field, id)
			}
		}
	}
	for _, id := range o.ExcludeFolders {
		if !gcpNumericID.MatchString(id) {
			return fmt.Errorf("gcp_organization: invalid exclude_folders entry %q, want the numeric folder id", id)
		}
	}
	// A discovered project is a clouds.gcp entry: its checks apply.
	member := Config{Clouds: CloudsConfig{GCP: []GCPAccount{o.Account("placeholder-project")}}}
	if err := member.validateGCP(); err != nil {
		return fmt.Errorf("gcp_organization: %s", strings.TrimPrefix(err.Error(), "gcp[0]: "))
	}
	return nil
}

var (
	gcpProjectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	gcpRegionPattern  = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]+$`)
	gcpServiceAccount = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z0-9.-]+\.gserviceaccount\.com$`)
)

// validateGCP checks the clouds.gcp entries.
func (c *Config) validateGCP() error {
	seen := map[string]bool{}
	for i, acc := range c.Clouds.GCP {
		if acc.Project != "" && !gcpProjectPattern.MatchString(acc.Project) {
			return fmt.Errorf("gcp[%d]: invalid project id %q", i, acc.Project)
		}
		if seen[acc.Project] {
			if acc.Project == "" {
				return fmt.Errorf("gcp[%d]: only one entry may omit project, since the default credentials name a single project", i)
			}
			return fmt.Errorf("gcp[%d]: project %q is listed twice", i, acc.Project)
		}
		seen[acc.Project] = true
		for _, region := range acc.Regions {
			if !gcpRegionPattern.MatchString(region) {
				return fmt.Errorf("gcp[%d]: invalid region %q, want a region such as europe-west1 (not a zone)", i, region)
			}
		}
		if acc.ImpersonateServiceAccount != "" && !gcpServiceAccount.MatchString(acc.ImpersonateServiceAccount) {
			return fmt.Errorf("gcp[%d]: invalid impersonate_service_account %q, want a service account e-mail (name@project.iam.gserviceaccount.com)", i, acc.ImpersonateServiceAccount)
		}
	}
	return nil
}

// AzureResourceGroup is the type of a resource group, named as in the
// Terraform azurerm provider.
const AzureResourceGroup = "azurerm_resource_group"

// Azure authentication modes, the auth key of a clouds.azure entry.
const (
	// AzureAuthDefault is DefaultAzureCredential: environment, workload
	// identity, managed identity, then the Azure CLI and Developer CLI.
	AzureAuthDefault = ""
	// AzureAuthCLI is the az login session.
	AzureAuthCLI = "az_cli"
	// AzureAuthServicePrincipalEnv is a service principal from AZURE_TENANT_ID,
	// AZURE_CLIENT_ID and AZURE_CLIENT_SECRET (or AZURE_CLIENT_CERTIFICATE_PATH).
	AzureAuthServicePrincipalEnv = "sp_env"
	// AzureAuthBrowser is an interactive login in the browser; needs tenant_id.
	AzureAuthBrowser = "browser"
	// AzureAuthManagedIdentity is the identity of the VM, App Service or
	// container tagctl runs on.
	AzureAuthManagedIdentity = "managed_identity"
)

// AzureAuthModes are the values auth accepts.
var AzureAuthModes = []string{AzureAuthCLI, AzureAuthServicePrincipalEnv, AzureAuthBrowser, AzureAuthManagedIdentity}

// AzureAccount is one Azure subscription, or every subscription an identity
// can read. Credentials come from the environment, the Azure CLI or the host;
// none are read from this file.
type AzureAccount struct {
	// Subscription is the subscription id (a GUID). Empty means the one in
	// AZURE_SUBSCRIPTION_ID, else every subscription the identity can read.
	Subscription string `yaml:"subscription" mapstructure:"subscription"`

	// Auth picks one credential instead of the default chain: az_cli,
	// sp_env, browser or managed_identity.
	Auth string `yaml:"auth" mapstructure:"auth"`

	// TenantID is the Entra ID tenant (a GUID or a domain such as
	// contoso.onmicrosoft.com) to sign in to. Required with auth: browser.
	TenantID string `yaml:"tenant_id" mapstructure:"tenant_id"`

	// ManagedIdentityClientID picks a user-assigned managed identity by its
	// client id; empty means the system-assigned one.
	ManagedIdentityClientID string `yaml:"managed_identity_client_id" mapstructure:"managed_identity_client_id"`

	// Locations limits the scan to these locations (westeurope, eastus).
	// Empty means every location. Resource groups are filtered by their own
	// location.
	Locations []string `yaml:"locations" mapstructure:"locations"`

	// ResourceGroups limits the scan to these resource groups and what they
	// hold. Empty means the whole subscription.
	ResourceGroups []string `yaml:"resource_groups" mapstructure:"resource_groups"`
}

var (
	azureSubscriptionPattern  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	azureLocationPattern      = regexp.MustCompile(`^[a-z][a-z0-9]{1,40}$`)
	azureResourceGroupPattern = regexp.MustCompile(`^[-\w._()]{1,90}$`)
	azureTenantDomainPattern  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)
)

// validateAuth checks the authentication keys of an entry.
func (a AzureAccount) validateAuth() error {
	if a.Auth != AzureAuthDefault && !slices.Contains(AzureAuthModes, a.Auth) {
		return fmt.Errorf("invalid auth %q, want one of %s", a.Auth, strings.Join(AzureAuthModes, ", "))
	}
	if a.TenantID != "" && !azureSubscriptionPattern.MatchString(a.TenantID) && !azureTenantDomainPattern.MatchString(a.TenantID) {
		return fmt.Errorf("invalid tenant_id %q, want a GUID or a domain such as contoso.onmicrosoft.com", a.TenantID)
	}
	switch a.Auth {
	case AzureAuthBrowser:
		if a.TenantID == "" {
			return errors.New("auth: browser needs tenant_id")
		}
	case AzureAuthServicePrincipalEnv:
		if a.TenantID != "" {
			return errors.New("auth: sp_env takes the tenant from AZURE_TENANT_ID, not tenant_id")
		}
	case AzureAuthManagedIdentity:
		if a.TenantID != "" {
			return errors.New("auth: managed_identity signs in to the tenant of the host, not tenant_id")
		}
	}
	if a.ManagedIdentityClientID != "" {
		if a.Auth != AzureAuthManagedIdentity {
			return errors.New("managed_identity_client_id needs auth: managed_identity")
		}
		if !azureSubscriptionPattern.MatchString(a.ManagedIdentityClientID) {
			return fmt.Errorf("invalid managed_identity_client_id %q, want a client id (a GUID)", a.ManagedIdentityClientID)
		}
	}
	return nil
}

// validateAzure checks the clouds.azure entries.
func (c *Config) validateAzure() error {
	seen := map[string]bool{}
	for i, acc := range c.Clouds.Azure {
		if acc.Subscription != "" && !azureSubscriptionPattern.MatchString(acc.Subscription) {
			return fmt.Errorf("azure[%d]: invalid subscription %q, want a subscription id (a GUID)", i, acc.Subscription)
		}
		if err := acc.validateAuth(); err != nil {
			return fmt.Errorf("azure[%d]: %w", i, err)
		}
		key := strings.ToLower(acc.Subscription)
		if seen[key] {
			if acc.Subscription == "" {
				return fmt.Errorf("azure[%d]: only one entry may omit subscription, since it stands for every subscription the identity can read", i)
			}
			return fmt.Errorf("azure[%d]: subscription %q is listed twice", i, acc.Subscription)
		}
		seen[key] = true
		for _, location := range acc.Locations {
			if !azureLocationPattern.MatchString(location) {
				return fmt.Errorf("azure[%d]: invalid location %q, want a location name such as westeurope (lowercase, no spaces)", i, location)
			}
		}
		for _, group := range acc.ResourceGroups {
			if !azureResourceGroupPattern.MatchString(group) || strings.HasSuffix(group, ".") {
				return fmt.Errorf("azure[%d]: invalid resource group %q", i, group)
			}
		}
	}
	return nil
}

// PolicyConfig defines tag requirements.
type PolicyConfig struct {
	// Required tags that must be present.
	Required []TagRequirement `yaml:"required" mapstructure:"required"`

	// Optional tags that are tracked but not required.
	Optional []TagRequirement `yaml:"optional" mapstructure:"optional"`

	// Forbidden tags that must not be present.
	Forbidden []ForbiddenTag `yaml:"forbidden" mapstructure:"forbidden"`
}

// ForbiddenTag is a tag key no resource may carry. With Values or Pattern
// only the matching values are forbidden.
type ForbiddenTag struct {
	// Name is the tag key.
	Name string `yaml:"name" mapstructure:"name"`

	// Description explains why the tag is forbidden.
	Description string `yaml:"description" mapstructure:"description"`

	// Values is a list of forbidden values.
	Values []string `yaml:"values" mapstructure:"values"`

	// Pattern is a regex matching the forbidden values.
	Pattern string `yaml:"pattern" mapstructure:"pattern"`

	// Resources limits the tag to the resource types matching one of these
	// patterns (type globs or class: patterns). Empty means every type.
	Resources []string `yaml:"resources" mapstructure:"resources"`
}

// AppliesTo reports whether the forbidden tag is checked on a resource type.
func (f ForbiddenTag) AppliesTo(resourceType string) bool {
	return appliesTo(f.Resources, resourceType)
}

// Unconditional reports whether the key is forbidden whatever its value.
func (f ForbiddenTag) Unconditional() bool {
	return len(f.Values) == 0 && f.Pattern == ""
}

// TagRequirement defines a tag policy.
type TagRequirement struct {
	// Name is the tag key.
	Name string `yaml:"name" mapstructure:"name"`

	// Description explains what this tag is for.
	Description string `yaml:"description" mapstructure:"description"`

	// Values is a list of allowed values, checked before Pattern.
	Values []string `yaml:"values" mapstructure:"values"`

	// Pattern is a regex the value must match; when Values is also set the
	// value must satisfy both.
	Pattern string `yaml:"pattern" mapstructure:"pattern"`

	// Resources limits the tag to the resource types matching one of these
	// patterns (type globs or class: patterns). Empty means every type.
	Resources []string `yaml:"resources" mapstructure:"resources"`
}

// AppliesTo reports whether the requirement is checked on a resource type.
func (r TagRequirement) AppliesTo(resourceType string) bool {
	return appliesTo(r.Resources, resourceType)
}

// appliesTo reports whether a resource type matches one of the patterns of a
// policy tag; no pattern means every type.
func appliesTo(patterns []string, resourceType string) bool {
	return len(patterns) == 0 || slices.ContainsFunc(patterns, func(pattern string) bool {
		return equivalence.MatchPattern(pattern, resourceType)
	})
}

// validateResources checks the resource patterns of a policy tag.
func validateResources(at string, patterns []string) error {
	for i, pattern := range patterns {
		if pattern == "" {
			return fmt.Errorf("%s: resources[%d]: empty pattern", at, i)
		}
		if err := validateGlob(pattern); err != nil {
			return fmt.Errorf("%s: resources[%d]: %w", at, i, err)
		}
	}
	return nil
}

// RulesConfig defines auto-fix rules.
type RulesConfig struct {
	// Infer rules derive tag values from resource names.
	Infer []InferRule `yaml:"infer" mapstructure:"infer"`

	// Inherit rules copy tags from parent resources.
	Inherit []InheritRule `yaml:"inherit" mapstructure:"inherit"`

	// Defaults rules set default values.
	Defaults []DefaultRule `yaml:"defaults" mapstructure:"defaults"`

	// Rename rules move a tag value to another key.
	Rename []RenameRule `yaml:"rename" mapstructure:"rename"`
}

// RenameRule renames a tag key, keeping its value.
type RenameRule struct {
	// Resource is a glob pattern for resource types. Empty matches all.
	Resource string `yaml:"resource" mapstructure:"resource"`

	// From is the tag key to remove.
	From string `yaml:"from" mapstructure:"from"`

	// To is the tag key that receives the value.
	To string `yaml:"to" mapstructure:"to"`
}

// InferRule infers tag values from resource naming conventions.
type InferRule struct {
	// Tag is the tag to infer.
	Tag string `yaml:"tag" mapstructure:"tag"`

	// FromName contains patterns to match against resource names.
	FromName []NamePattern `yaml:"from_name" mapstructure:"from_name"`

	// FromTag lists other tags on the same resource to take the value from,
	// tried in order before FromName.
	FromTag []TagSource `yaml:"from_tag" mapstructure:"from_tag"`
}

// TagSource takes a tag value from another tag on the same resource.
type TagSource struct {
	// Tag is the tag key to read.
	Tag string `yaml:"tag" mapstructure:"tag"`

	// Values maps the source value to the value to set. Empty copies the
	// value as is; otherwise a value outside the map infers nothing.
	Values map[string]string `yaml:"values" mapstructure:"values"`
}

// NamePattern matches resource names and maps to values.
type NamePattern struct {
	// Pattern is the regex to match.
	Pattern string `yaml:"pattern" mapstructure:"pattern"`

	// Value is the tag value to set when pattern matches.
	Value string `yaml:"value" mapstructure:"value"`
}

// InheritRule copies tags from parent resources.
type InheritRule struct {
	// Resource is a glob pattern for the resource types the rule applies to.
	Resource string `yaml:"resource" mapstructure:"resource"`

	// From is the relation to the parent, one of types.ParentRelations. Empty
	// accepts any parent the scan recorded.
	From string `yaml:"from" mapstructure:"from"`

	// Tags to inherit from the parent.
	Tags []string `yaml:"tags" mapstructure:"tags"`
}

// DefaultRule sets default tag values.
type DefaultRule struct {
	// Resource is a glob pattern for resource types.
	Resource string `yaml:"resource" mapstructure:"resource"`

	// When conditions must all be true to apply: "tag:<name>" keys whose value
	// is ConditionAbsent or the exact tag value.
	When map[string]string `yaml:"when" mapstructure:"when"`

	// Set are the tag values to set.
	Set map[string]string `yaml:"set" mapstructure:"set"`
}

// IgnoreConfig defines resources to skip during scanning.
type IgnoreConfig struct {
	// Resources is a list of glob patterns for resource types to ignore.
	Resources []string `yaml:"resources" mapstructure:"resources"`

	// Tags defines tag values that mark resources to ignore.
	Tags map[string][]string `yaml:"tags" mapstructure:"tags"`
}

// Condition keys and values understood in rules.defaults[].when.
const (
	ConditionTagPrefix = "tag:"
	ConditionAbsent    = "absent"
	ConditionPresent   = "present" // reserved: rejected until it is a condition
)

// Load reads a configuration file, rejects keys outside the schema and
// validates the result. An empty file is an empty configuration.
func Load(path string) (*Config, error) {
	// #nosec G304 -- the config path is supplied by the user running the CLI.
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("failed to parse config file %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config file %s: %w", path, err)
	}

	return &cfg, nil
}

// awsStaticKeys are the fields tagctl used to read from the file; the SDK
// shared config and the environment are the only credential sources now.
var awsStaticKeys = []string{"access_key_id", "secret_access_key", "session_token"}

func (a AWSAccount) validateKeys(i int) error {
	for _, key := range awsStaticKeys {
		if _, ok := a.Unknown[key]; ok {
			return fmt.Errorf("aws[%d]: %s is not read from the config file; put credentials in "+
				"~/.aws/credentials or the environment (AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN)", i, key)
		}
	}
	for key := range a.Unknown {
		return fmt.Errorf("aws[%d]: unknown field %q", i, key)
	}
	return nil
}

func (a AWSAccount) validateRole(i int) error {
	if a.RoleARN == "" {
		switch {
		case a.ExternalID != "":
			return fmt.Errorf("aws[%d]: external_id requires role_arn", i)
		case a.SessionDuration != 0:
			return fmt.Errorf("aws[%d]: session_duration requires role_arn", i)
		case a.RoleSessionName != "":
			return fmt.Errorf("aws[%d]: role_session_name requires role_arn", i)
		case a.MFASerial != "":
			return fmt.Errorf("aws[%d]: mfa_serial requires role_arn", i)
		case a.MFA:
			return fmt.Errorf("aws[%d]: mfa requires role_arn", i)
		}
		return nil
	}
	if !awsRoleARNPattern.MatchString(a.RoleARN) {
		return fmt.Errorf("aws[%d]: invalid role_arn %q", i, a.RoleARN)
	}
	if a.SessionDuration != 0 && (a.SessionDuration < minSessionDuration || a.SessionDuration > maxSessionDuration) {
		return fmt.Errorf("aws[%d]: session_duration must be between %d and %d seconds", i, minSessionDuration, maxSessionDuration)
	}
	if a.MFASerial != "" && !awsMFASerialPattern.MatchString(a.MFASerial) {
		return fmt.Errorf("aws[%d]: invalid mfa_serial %q", i, a.MFASerial)
	}
	return nil
}

// AssumeRole limits imposed by STS.
const (
	minSessionDuration = 900
	maxSessionDuration = 43200
)

var (
	awsRoleARNPattern   = regexp.MustCompile(`^arn:aws[a-z-]*:iam::\d{12}:role/[\w+=,.@/-]+$`)
	awsMFASerialPattern = regexp.MustCompile(`^arn:aws[a-z-]*:iam::\d{12}:mfa/[\w+=,.@/-]+$`)
	awsRoleNamePattern  = regexp.MustCompile(`^[\w+=,.@-]{1,64}$`)
	awsAccountIDPattern = regexp.MustCompile(`^\d{12}$`)
	awsOUPattern        = regexp.MustCompile(`^ou-[0-9a-z]{4,32}-[0-9a-z]{8,32}$`)
)

// awsRegionPattern matches region codes such as us-east-1, eu-west-2,
// us-gov-west-1 or ap-southeast-3. It catches typos, not unknown regions.
var awsRegionPattern = regexp.MustCompile(`^[a-z]{2}(-gov|-iso[a-z]?)?-[a-z]+-\d+$`)

// Validate checks the configuration for errors.
//
// It does not require a cloud provider: scan runs in demo mode without one
// and evaluate works from a JSON file.
func (c *Config) Validate() error {
	if err := c.validateAWS(); err != nil {
		return err
	}
	if err := c.Cost.validate(); err != nil {
		return err
	}
	if err := c.validateGCP(); err != nil {
		return err
	}
	if err := c.validateAzure(); err != nil {
		return err
	}
	if c.Clouds.GCPOrganization != nil {
		if err := c.Clouds.GCPOrganization.validate(); err != nil {
			return err
		}
	}

	clusterNames := make(map[string]bool, len(c.Clouds.Kubernetes))
	for i, k8s := range c.Clouds.Kubernetes {
		if k8s.Name == "" {
			return fmt.Errorf("kubernetes[%d]: name is required", i)
		}
		// The name is the account of every resource in the cluster.
		if clusterNames[k8s.Name] {
			return fmt.Errorf("kubernetes[%d]: name %q is used by another cluster", i, k8s.Name)
		}
		clusterNames[k8s.Name] = true
		if err := k8s.validateResourceTypes(i); err != nil {
			return err
		}
	}

	if err := c.Policy.validate(); err != nil {
		return err
	}
	if err := c.Rules.validate(); err != nil {
		return err
	}
	for i, rule := range c.Rules.Rename {
		if c.Policy.forbids(rule.To) {
			return fmt.Errorf("rules.rename[%d]: to: tag %q is forbidden by policy.forbidden", i, rule.To)
		}
	}
	return c.Ignore.validate()
}

// forbids reports whether the policy forbids a tag key whatever its value.
func (p PolicyConfig) forbids(tag string) bool {
	return slices.ContainsFunc(p.Forbidden, func(f ForbiddenTag) bool {
		return f.Name == tag && f.Unconditional()
	})
}

// validate checks every tag requirement and rejects a tag defined twice.
func (p PolicyConfig) validate() error {
	sections := []struct {
		field string
		reqs  []TagRequirement
	}{
		{"policy.required", p.Required},
		{"policy.optional", p.Optional},
	}
	definedAt := make(map[string]string, len(p.Required)+len(p.Optional))
	for _, section := range sections {
		for i, req := range section.reqs {
			at := fmt.Sprintf("%s[%d]", section.field, i)
			if req.Name == "" {
				return fmt.Errorf("%s: name is required", at)
			}
			if first, ok := definedAt[req.Name]; ok {
				return fmt.Errorf("%s: tag %q is already defined at %s", at, req.Name, first)
			}
			definedAt[req.Name] = at
			if req.Pattern != "" {
				if _, err := regexp.Compile(req.Pattern); err != nil {
					return fmt.Errorf("%s: invalid pattern %q: %w", at, req.Pattern, err)
				}
			}
			if err := validateResources(at, req.Resources); err != nil {
				return err
			}
		}
	}
	return p.validateForbidden(definedAt)
}

// validateForbidden checks policy.forbidden against the tags defined at
// definedAt: a key cannot be required or tracked and forbidden outright.
func (p PolicyConfig) validateForbidden(definedAt map[string]string) error {
	forbiddenAt := make(map[string]string, len(p.Forbidden))
	for i, tag := range p.Forbidden {
		at := fmt.Sprintf("policy.forbidden[%d]", i)
		if tag.Name == "" {
			return fmt.Errorf("%s: name is required", at)
		}
		if first, ok := forbiddenAt[tag.Name]; ok {
			return fmt.Errorf("%s: tag %q is already defined at %s", at, tag.Name, first)
		}
		forbiddenAt[tag.Name] = at
		if slices.Contains(tag.Values, "") {
			return fmt.Errorf("%s: values: empty value", at)
		}
		if tag.Pattern != "" {
			if _, err := regexp.Compile(tag.Pattern); err != nil {
				return fmt.Errorf("%s: invalid pattern %q: %w", at, tag.Pattern, err)
			}
		}
		if err := validateResources(at, tag.Resources); err != nil {
			return err
		}
		if first, ok := definedAt[tag.Name]; ok && tag.Unconditional() {
			return fmt.Errorf("%s: tag %q is defined at %s; forbid specific values or a pattern instead", at, tag.Name, first)
		}
	}
	return nil
}

func (r RulesConfig) validate() error {
	for i, rule := range r.Infer {
		for j, pattern := range rule.FromName {
			if _, err := regexp.Compile(pattern.Pattern); err != nil {
				return fmt.Errorf("rules.infer[%d].from_name[%d]: invalid pattern %q: %w", i, j, pattern.Pattern, err)
			}
		}
		for j, source := range rule.FromTag {
			if err := source.validate(rule.Tag); err != nil {
				return fmt.Errorf("rules.infer[%d].from_tag[%d]: %w", i, j, err)
			}
		}
	}
	for i, rule := range r.Inherit {
		if err := rule.validate(); err != nil {
			return fmt.Errorf("rules.inherit[%d]: %w", i, err)
		}
	}
	for i, rule := range r.Defaults {
		if err := rule.validate(); err != nil {
			return fmt.Errorf("rules.defaults[%d]: %w", i, err)
		}
	}
	return r.validateRename()
}

func (r RulesConfig) validateRename() error {
	sources := make(map[string]int, len(r.Rename))
	for i, rule := range r.Rename {
		at := fmt.Sprintf("rules.rename[%d]", i)
		switch {
		case rule.From == "":
			return fmt.Errorf("%s: from is required", at)
		case rule.To == "":
			return fmt.Errorf("%s: to is required", at)
		case rule.From == rule.To:
			return fmt.Errorf("%s: from and to are both %q", at, rule.From)
		}
		if err := validateGlob(rule.Resource); err != nil {
			return fmt.Errorf("%s: resource: %w", at, err)
		}
		if _, seen := sources[rule.From]; !seen {
			sources[rule.From] = i
		}
	}
	for i, rule := range r.Rename {
		if j, chained := sources[rule.To]; chained {
			return fmt.Errorf("rules.rename[%d]: to: tag %q is renamed again by rules.rename[%d]; rename straight to the final key", i, rule.To, j)
		}
	}
	return nil
}

func (r InheritRule) validate() error {
	if r.Resource == "" {
		return errors.New("resource is required")
	}
	if err := validateGlob(r.Resource); err != nil {
		return fmt.Errorf("resource: %w", err)
	}
	if r.From != "" && !slices.Contains(types.ParentRelations, r.From) {
		return fmt.Errorf("from: unknown relation %q (supported: %s)", r.From, strings.Join(types.ParentRelations, ", "))
	}
	if len(r.Tags) == 0 {
		return errors.New("tags must name at least one tag")
	}
	if slices.Contains(r.Tags, "") {
		return errors.New("tags: empty tag name")
	}
	return nil
}

func (s TagSource) validate(target string) error {
	if target == "" {
		return errors.New("the rule needs a tag to infer")
	}
	if s.Tag == "" {
		return errors.New("tag is required")
	}
	if s.Tag == target {
		return fmt.Errorf("tag %q is the tag being inferred", s.Tag)
	}
	for _, from := range slices.Sorted(maps.Keys(s.Values)) {
		if from == "" || s.Values[from] == "" {
			return fmt.Errorf("values: %q maps to %q, both sides must be non-empty", from, s.Values[from])
		}
	}
	return nil
}

func (d DefaultRule) validate() error {
	if d.Resource == "" {
		return errors.New("resource is required")
	}
	if err := validateGlob(d.Resource); err != nil {
		return fmt.Errorf("resource: %w", err)
	}
	if len(d.Set) == 0 {
		return errors.New("set must name at least one tag")
	}
	for _, key := range slices.Sorted(maps.Keys(d.When)) {
		if tag, ok := strings.CutPrefix(key, ConditionTagPrefix); !ok || tag == "" {
			return fmt.Errorf("when: unknown condition %q, expected %s<name>", key, ConditionTagPrefix)
		}
		if value := d.When[key]; value == "" || value == ConditionPresent {
			return fmt.Errorf("when: %s must be %q or the exact tag value, got %q", key, ConditionAbsent, value)
		}
	}
	return nil
}

func (ig IgnoreConfig) validate() error {
	for i, pattern := range ig.Resources {
		if err := validateGlob(pattern); err != nil {
			return fmt.Errorf("ignore.resources[%d]: %w", i, err)
		}
	}
	return nil
}

// validateGlob rejects resource patterns the engine cannot match: a glob
// path.Match cannot parse, or a class: pattern that names no class.
func validateGlob(pattern string) error {
	return equivalence.ValidatePattern(pattern)
}

// validateAWS checks each AWS account entry. An account may omit profile to
// use the SDK default chain (environment, SSO...), but only one account can do
// so unless it assumes a role: the chain identifies a single account.
func (c *Config) validateAWS() error {
	if c.Clouds.AWSOrganization != nil {
		if err := c.Clouds.AWSOrganization.validate(); err != nil {
			return err
		}
	}
	for i, acc := range c.Clouds.AWS {
		if err := acc.validateKeys(i); err != nil {
			return err
		}
		if acc.Profile == "" && acc.RoleARN == "" && len(c.Clouds.AWS) > 1 {
			return fmt.Errorf("aws[%d]: has no profile or role_arn; with several accounts each one needs its own "+
				"(if this entry only holds regions, nest them under the previous account)", i)
		}
		if err := acc.validateRole(i); err != nil {
			return err
		}

		if err := acc.validateRegions(i); err != nil {
			return err
		}
		if acc.RetriesMaxAttempts < 0 {
			return fmt.Errorf("aws[%d]: retries_max_attempts must be at least 1 (0 keeps the default)", i)
		}
	}
	return nil
}

// validateRegions checks the region codes of regions and exclude_regions, and
// that no region is both scanned and excluded.
func (a AWSAccount) validateRegions(i int) error {
	scanned, err := regionSet(i, "region", a.Regions)
	if err != nil {
		return err
	}
	if _, err = regionSet(i, "exclude_regions", a.ExcludeRegions); err != nil {
		return err
	}
	for _, region := range a.ExcludeRegions {
		if scanned[region] {
			return fmt.Errorf("aws[%d]: region %q is in both regions and exclude_regions", i, region)
		}
	}
	return nil
}

// regionSet checks each region code and rejects one listed twice.
func regionSet(i int, field string, regions []string) (map[string]bool, error) {
	seen := make(map[string]bool, len(regions))
	for _, region := range regions {
		if !awsRegionPattern.MatchString(region) {
			return nil, fmt.Errorf("aws[%d]: invalid %s %q", i, field, region)
		}
		if seen[region] {
			return nil, fmt.Errorf("aws[%d]: %s %q listed twice", i, field, region)
		}
		seen[region] = true
	}
	return seen, nil
}

// Package provider defines the interface for cloud resource providers.
package provider

import (
	"context"

	"github.com/unicrons/tagctl/internal/types"
)

// Provider is the interface that all cloud providers must implement.
type Provider interface {
	// Name returns the provider identifier (e.g., "aws", "kubernetes").
	Name() string

	// ListResources discovers and returns all taggable resources.
	ListResources(ctx context.Context) ([]types.Resource, error)

	// ApplyTags applies the given tags to the resource with that ID.
	ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error
}

// ResourceTagger is implemented by providers that address a resource by more
// than its ID, such as an ARN or the region it lives in.
type ResourceTagger interface {
	// TagResource applies the given tags to a resource.
	TagResource(ctx context.Context, resource types.Resource, tags map[string]string) error
}

// TagRemover is implemented by providers that can delete tags from a resource.
type TagRemover interface {
	// RemoveTags deletes the given tag keys from a resource. A key the
	// resource does not carry is not an error.
	RemoveTags(ctx context.Context, resource types.Resource, keys []string) error
}

// Scope kinds a Target describes.
const (
	ScopeRegions    = "regions"
	ScopeNamespaces = "namespaces"
)

// Target says who a provider acts as and what it covers, so the CLI can show
// it before anything is read or written. It never holds a secret.
type Target struct {
	// Provider is the provider name, as Provider.Name returns it.
	Provider string
	// Account is the account the provider's resources carry: the AWS account
	// id or the Kubernetes cluster name.
	Account string
	// Identity is the short form of the caller: assumed-role/<role>,
	// user/<name> or, for Kubernetes, context <name>.
	Identity string
	// Via says where the credentials came from, such as "profile prod",
	// "env" or "instance role", with "+ mfa" or "+ external id" appended.
	Via string
	// Scope lists the regions or namespaces covered; empty means all of them.
	Scope []string
	// ScopeKind is ScopeRegions or ScopeNamespaces.
	ScopeKind string
}

// Describer is implemented by providers that can describe their Target.
type Describer interface {
	Target() Target
}

// AccessReport is the outcome of a provider's permission check.
type AccessReport struct {
	// Checked counts the actions or verbs evaluated.
	Checked int
	// Denied lists the actions or verbs the identity may not use, sorted.
	Denied []string
	// Impact says, in plain words, what the denials cost.
	Impact []string
	// Unchecked says why the permissions could not be evaluated; empty when
	// they were.
	Unchecked string
}

// AccessChecker is implemented by providers that can check, before a scan,
// whether their identity holds the permissions tagctl needs. write adds the
// permissions apply needs.
type AccessChecker interface {
	CheckAccess(ctx context.Context, write bool) (AccessReport, error)
}

// Error types for provider operations.
type ProviderError struct {
	Provider   string
	Operation  string
	ResourceID string
	Err        error
}

func (e *ProviderError) Error() string {
	if e.ResourceID != "" {
		return e.Provider + ": " + e.Operation + " failed for " + e.ResourceID + ": " + e.Err.Error()
	}
	return e.Provider + ": " + e.Operation + " failed: " + e.Err.Error()
}

func (e *ProviderError) Unwrap() error {
	return e.Err
}

// NewProviderError creates a new ProviderError.
func NewProviderError(provider, operation, resourceID string, err error) *ProviderError {
	return &ProviderError{
		Provider:   provider,
		Operation:  operation,
		ResourceID: resourceID,
		Err:        err,
	}
}

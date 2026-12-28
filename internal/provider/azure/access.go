package azure

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"

	"github.com/unicrons/tagctl/internal/provider"
)

// permissionsAPIVersion is the Microsoft.Authorization API that lists the
// caller's permissions at a scope.
const permissionsAPIVersion = "2022-04-01"

// rolePermission is the actions one role assignment grants at a scope.
type rolePermission struct {
	Actions    []string `json:"actions"`
	NotActions []string `json:"notActions"`
}

// permissionLister returns the caller's permissions at a scope;
// restPermissions implements it, tests fake it.
type permissionLister interface {
	Permissions(ctx context.Context, scope string) ([]rolePermission, error)
}

// restPermissions calls Microsoft.Authorization/permissions, which needs no
// permission of its own.
type restPermissions struct {
	client *arm.Client
}

func newRestPermissions(cred azcore.TokenCredential, opts *arm.ClientOptions) (*restPermissions, error) {
	client, err := arm.NewClient("tagctl", "v1.0.0", cred, opts)
	if err != nil {
		return nil, err
	}
	return &restPermissions{client: client}, nil
}

func (r *restPermissions) Permissions(ctx context.Context, scope string) ([]rolePermission, error) {
	next := strings.TrimSuffix(r.client.Endpoint(), "/") + scope + "/providers/Microsoft.Authorization/permissions?api-version=" + url.QueryEscape(permissionsAPIVersion)
	links, err := newPager(r.client.Endpoint())
	if err != nil {
		return nil, err
	}
	var permissions []rolePermission
	for next != "" {
		page, err := r.page(ctx, next)
		if err != nil {
			return nil, err
		}
		permissions = append(permissions, page.Value...)
		next = page.NextLink
		if err = links.next(next); err != nil {
			return nil, err
		}
	}
	return permissions, nil
}

// permissionsPage is one page of the permissions listing.
type permissionsPage struct {
	Value    []rolePermission `json:"value"`
	NextLink string           `json:"nextLink"`
}

func (r *restPermissions) page(ctx context.Context, link string) (permissionsPage, error) {
	var page permissionsPage
	req, err := runtime.NewRequest(ctx, http.MethodGet, link)
	if err != nil {
		return page, err
	}
	resp, err := r.client.Pipeline().Do(req)
	if err != nil {
		return page, err
	}
	defer func() { _ = resp.Body.Close() }()
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return page, runtime.NewResponseError(resp)
	}
	err = runtime.UnmarshalAsJSON(resp, &page)
	return page, err
}

// CheckAccess asks the subscription which actions the identity's role
// assignments grant there, and checks those scan (and with write, apply)
// needs. Assignments on the subscription, above it and on management groups
// count; deny assignments and conditions do not.
func (p *Provider) CheckAccess(ctx context.Context, write bool) (provider.AccessReport, error) {
	if p.permissions == nil {
		return provider.AccessReport{Unchecked: "no permission lister"}, nil
	}
	needed := p.scanNeeds()
	if write {
		needed = append(needed, applyActions...)
	}
	granted, err := p.permissions.Permissions(ctx, "/subscriptions/"+p.subscription)
	if err != nil {
		return provider.AccessReport{}, provider.NewProviderError(providerName, "list_permissions", p.subscription, err)
	}
	var denied []string
	for _, action := range needed {
		if !allows(granted, action) {
			denied = append(denied, action)
		}
	}
	slices.Sort(denied)
	return provider.AccessReport{Checked: len(needed), Denied: denied, Impact: accessImpact(denied)}, nil
}

// scanNeeds is what this provider's scan calls: the subscription listing, or
// the listing of each configured resource group.
func (p *Provider) scanNeeds() []string {
	if len(p.resourceGroups) > 0 {
		return []string{actionReadSubscription, actionListGroups, actionListGroupResources}
	}
	return []string{actionReadSubscription, actionListGroups, actionListResources}
}

// allows reports whether one of the role assignments grants the action: an
// action pattern matches it and none of the same assignment's notActions do.
func allows(granted []rolePermission, action string) bool {
	return slices.ContainsFunc(granted, func(p rolePermission) bool {
		return matchesAny(p.Actions, action) && !matchesAny(p.NotActions, action)
	})
}

// matchesAny matches an action against patterns such as */read or
// Microsoft.Resources/*, ignoring case as Azure does.
func matchesAny(patterns []string, action string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		re, err := regexp.Compile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$")
		return err == nil && re.MatchString(action)
	})
}

// actionImpact says what each denied action costs.
var actionImpact = map[string]string{
	actionReadSubscription:   "scan of every subscription leaves this one out",
	actionListResources:      "scan skips: every resource but the resource groups",
	actionListGroupResources: "scan skips: the resources of resource_groups",
	actionListGroups:         "scan skips: " + ResourceTypeResourceGroup,
	actionReadTags:           "apply fails for: every resource",
	actionWriteTags:          "apply fails for: every resource",
}

// accessImpact says what the denied actions cost, one line each.
func accessImpact(denied []string) []string {
	var impact []string
	for _, action := range denied {
		line := actionImpact[action]
		if line == "" {
			line = fmt.Sprintf("%s is denied", action)
		}
		if !slices.Contains(impact, line) {
			impact = append(impact, line)
		}
	}
	return impact
}

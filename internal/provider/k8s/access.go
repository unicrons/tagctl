package k8s

import (
	"context"
	"fmt"
	"slices"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/unicrons/tagctl/internal/provider"
)

// apiResource is the API group and resource of a tagctl resource type.
type apiResource struct {
	group, resource string
}

// API groups of the workload types.
const (
	groupApps  = "apps"
	groupBatch = "batch"
)

// apiResources maps every resource type to what RBAC rules name.
var apiResources = map[string]apiResource{
	ResourceTypePod:         {"", "pods"},
	ResourceTypeDeployment:  {groupApps, "deployments"},
	ResourceTypeService:     {"", "services"},
	ResourceTypeNamespace:   {"", "namespaces"},
	ResourceTypeConfigMap:   {"", "configmaps"},
	ResourceTypeSecret:      {"", "secrets"},
	ResourceTypeStatefulSet: {groupApps, "statefulsets"},
	ResourceTypeDaemonSet:   {groupApps, "daemonsets"},
	ResourceTypeJob:         {groupBatch, "jobs"},
	ResourceTypeCronJob:     {groupBatch, "cronjobs"},
}

// accessCheck is one question asked of the API server.
type accessCheck struct {
	resourceType string
	attributes   authorizationv1.ResourceAttributes
}

// CheckAccess asks the API server, with one SelfSubjectAccessReview per
// question, whether the identity may list each configured resource type in
// each configured namespace (or cluster-wide), and patch it when write is set.
// Namespaces are read with get when namespaces are configured, as
// ListResources does.
func (p *Provider) CheckAccess(ctx context.Context, write bool) (provider.AccessReport, error) {
	var report provider.AccessReport
	skipped := map[string]bool{}
	for _, check := range p.accessChecks(write) {
		review := &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &check.attributes},
		}
		out, err := p.clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
		if err != nil {
			return provider.AccessReport{}, p.clusterError(provider.NewProviderError(providerName, "self_subject_access_review", "", err))
		}
		report.Checked++
		if out.Status.Allowed {
			continue
		}
		report.Denied = append(report.Denied, describeCheck(check.attributes))
		impact := "scan skips " + check.resourceType
		if check.attributes.Verb == "patch" {
			impact = "apply fails for " + check.resourceType
		}
		if ns := check.attributes.Namespace; ns != "" {
			impact += " in " + ns
		}
		if !skipped[impact] {
			skipped[impact] = true
			report.Impact = append(report.Impact, impact)
		}
	}
	slices.Sort(report.Denied)
	return report, nil
}

// accessChecks lists the questions CheckAccess asks, in resource type order.
func (p *Provider) accessChecks(write bool) []accessCheck {
	namespaces := p.namespaces
	if len(namespaces) == 0 {
		namespaces = []string{metav1.NamespaceAll}
	}
	verbs := []string{"list"}
	if write {
		verbs = append(verbs, "patch")
	}

	var checks []accessCheck
	for _, rt := range p.resourceTypes {
		api, ok := apiResources[rt]
		if !ok {
			continue
		}
		for _, verb := range verbs {
			if rt == ResourceTypeNamespace {
				if len(p.namespaces) == 0 || verb == "patch" {
					checks = append(checks, accessCheck{rt, authorizationv1.ResourceAttributes{Verb: verb, Group: api.group, Resource: api.resource}})
				}
				for _, ns := range p.namespaces {
					v := verb
					if v == "list" {
						v = "get"
					}
					checks = append(checks, accessCheck{rt, authorizationv1.ResourceAttributes{Verb: v, Group: api.group, Resource: api.resource, Name: ns}})
				}
				continue
			}
			for _, ns := range namespaces {
				checks = append(checks, accessCheck{rt, authorizationv1.ResourceAttributes{Verb: verb, Group: api.group, Resource: api.resource, Namespace: ns}})
			}
		}
	}
	return checks
}

// describeCheck renders a question as kubectl auth can-i would take it.
func describeCheck(a authorizationv1.ResourceAttributes) string {
	resource := a.Resource
	if a.Group != "" {
		resource += "." + a.Group
	}
	if a.Name != "" {
		resource += "/" + a.Name
	}
	switch {
	case a.Namespace != "":
		return fmt.Sprintf("%s %s -n %s", a.Verb, resource, a.Namespace)
	case a.Name != "":
		return fmt.Sprintf("%s %s", a.Verb, resource)
	default:
		return fmt.Sprintf("%s %s --all-namespaces", a.Verb, resource)
	}
}

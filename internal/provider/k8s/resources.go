package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// listPageSize is the Limit sent on every List call.
const listPageSize = 500

var secretsResource = corev1.SchemeGroupVersion.WithResource("secrets")

// withoutServiceAccountTokens filters out the tokens Kubernetes mints for service accounts.
var withoutServiceAccountTokens = fields.OneTermNotEqualSelector("type", string(corev1.SecretTypeServiceAccountToken)).String()

var errRepeatedContinue = errors.New("list returned the same continue token twice")

type pagedList interface {
	GetContinue() string
}

// eachPage lists with Limit/Continue and visits every page until the server
// returns no continue token.
func eachPage[L pagedList](ctx context.Context, opts metav1.ListOptions,
	list func(context.Context, metav1.ListOptions) (L, error), visit func(L),
) error {
	opts.Limit = listPageSize
	for {
		page, err := list(ctx, opts)
		if err != nil {
			return err
		}
		visit(page)

		next := page.GetContinue()
		if next == "" {
			return nil
		}
		if next == opts.Continue {
			return errRepeatedContinue
		}
		opts.Continue = next
	}
}

// newResource builds a resource from object metadata; the namespace is empty
// for cluster-scoped objects.
func (p *Provider) newResource(resourceType string, meta metav1.ObjectMeta) types.Resource {
	resource := types.Resource{
		ID:       buildResourceID(resourceType, meta.Namespace, meta.Name),
		Name:     meta.Name,
		Type:     resourceType,
		Region:   meta.Namespace,
		Account:  p.cluster.Name,
		Provider: providerName,
		Tags:     p.tagsOf(meta),
	}

	if !meta.CreationTimestamp.IsZero() {
		t := meta.CreationTimestamp.Time
		resource.CreatedAt = &t
	}

	return resource
}

// listPods lists all pods in a namespace.
func (p *Provider) listPods(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.CoreV1().Pods(namespace).List, func(page *corev1.PodList) {
		for _, pod := range page.Items {
			// Skip pods that are completed or failed
			if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
				continue
			}
			resources = append(resources, p.newResource(ResourceTypePod, pod.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_pods", namespace, err)
	}
	return resources, nil
}

// listDeployments lists all deployments in a namespace.
func (p *Provider) listDeployments(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.AppsV1().Deployments(namespace).List, func(page *appsv1.DeploymentList) {
		for _, deploy := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeDeployment, deploy.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_deployments", namespace, err)
	}
	return resources, nil
}

// listServices lists all services in a namespace.
func (p *Provider) listServices(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.CoreV1().Services(namespace).List, func(page *corev1.ServiceList) {
		for _, svc := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeService, svc.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_services", namespace, err)
	}
	return resources, nil
}

// listNamespaces reads the configured namespaces one by one, which a
// namespace-scoped Role allows, or lists every namespace when none is configured.
func (p *Provider) listNamespaces(ctx context.Context) ([]types.Resource, error) {
	var resources []types.Resource
	if len(p.namespaces) > 0 {
		for _, name := range p.namespaces {
			ns, err := p.clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return resources, provider.NewProviderError(providerName, "get_namespace", name, err)
			}
			resources = append(resources, p.newResource(ResourceTypeNamespace, ns.ObjectMeta))
		}
		return resources, nil
	}

	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.CoreV1().Namespaces().List, func(page *corev1.NamespaceList) {
		for _, ns := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeNamespace, ns.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_namespaces", "", err)
	}
	return resources, nil
}

// listConfigMaps lists all configmaps in a namespace.
func (p *Provider) listConfigMaps(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.CoreV1().ConfigMaps(namespace).List, func(page *corev1.ConfigMapList) {
		for _, cm := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeConfigMap, cm.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_configmaps", namespace, err)
	}
	return resources, nil
}

// listSecrets lists secret metadata in a namespace; secret data never reaches tagctl.
func (p *Provider) listSecrets(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	opts := metav1.ListOptions{FieldSelector: withoutServiceAccountTokens}
	err := eachPage(ctx, opts, p.metadata.Resource(secretsResource).Namespace(namespace).List, func(page *metav1.PartialObjectMetadataList) {
		for _, secret := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeSecret, secret.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_secrets", namespace, err)
	}
	return resources, nil
}

// patchPodLabels patches labels on a pod.
func (p *Provider) patchPodLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.CoreV1().Pods(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_pod_labels", buildResourceID(ResourceTypePod, namespace, name), err)
	}
	return nil
}

// patchDeploymentLabels patches labels on a deployment.
func (p *Provider) patchDeploymentLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.AppsV1().Deployments(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_deployment_labels", buildResourceID(ResourceTypeDeployment, namespace, name), err)
	}
	return nil
}

// patchServiceLabels patches labels on a service.
func (p *Provider) patchServiceLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.CoreV1().Services(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_service_labels", buildResourceID(ResourceTypeService, namespace, name), err)
	}
	return nil
}

// patchNamespaceLabels patches labels on a namespace.
func (p *Provider) patchNamespaceLabels(ctx context.Context, name string, patch []byte) error {
	_, err := p.clientset.CoreV1().Namespaces().Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_namespace_labels", buildResourceID(ResourceTypeNamespace, "", name), err)
	}
	return nil
}

// patchConfigMapLabels patches labels on a configmap.
func (p *Provider) patchConfigMapLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.CoreV1().ConfigMaps(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_configmap_labels", buildResourceID(ResourceTypeConfigMap, namespace, name), err)
	}
	return nil
}

// patchSecretLabels patches labels on a secret through the metadata client,
// so the response carries metadata and not the secret data.
func (p *Provider) patchSecretLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.metadata.Resource(secretsResource).Namespace(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_secret_labels", buildResourceID(ResourceTypeSecret, namespace, name), err)
	}
	return nil
}

// buildResourceID builds a resource ID from type, namespace, and name.
func buildResourceID(resourceType, namespace, name string) string {
	if namespace == "" {
		return resourceType + "/" + name
	}
	return resourceType + "/" + namespace + "/" + name
}

// parseResourceID parses a resource ID into type, namespace, and name.
func parseResourceID(resourceID string) (resourceType, namespace, name string, err error) {
	parts := strings.Split(resourceID, "/")
	switch len(parts) {
	case 2:
		// Cluster-scoped resource: type/name
		return parts[0], "", parts[1], nil
	case 3:
		// Namespace-scoped resource: type/namespace/name
		return parts[0], parts[1], parts[2], nil
	default:
		return "", "", "", fmt.Errorf("invalid resource ID format: %s", resourceID)
	}
}

// buildLabelPatch builds a JSON merge patch for labels.
func buildLabelPatch[V any](labels map[string]V) ([]byte, error) {
	patch := map[string]any{
		"metadata": map[string]any{
			"labels": labels,
		},
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return nil, fmt.Errorf("marshal label patch: %w", err)
	}
	return data, nil
}

// validateLabels rejects keys and values the API server would refuse, so the
// error names the offending label instead of a failed patch.
func validateLabels(labels map[string]string) error {
	var problems []string
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if msgs := validation.IsQualifiedName(key); len(msgs) > 0 {
			problems = append(problems, fmt.Sprintf("label key %q is not valid: %s", key, strings.Join(msgs, "; ")))
		}
		if msgs := validation.IsValidLabelValue(labels[key]); len(msgs) > 0 {
			problems = append(problems, fmt.Sprintf("value %q of label %q is not a valid Kubernetes label value: %s",
				labels[key], key, strings.Join(msgs, "; ")))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// tagsOf returns the labels of an object and, with annotations enabled, its
// annotations that are not system ones. A label wins over an annotation with
// the same key.
func (p *Provider) tagsOf(meta metav1.ObjectMeta) map[string]string {
	tags := copyLabels(meta.Labels)
	if !p.cluster.Annotations {
		return tags
	}
	for key, value := range meta.Annotations {
		if _, isLabel := tags[key]; isLabel || systemAnnotation(key) {
			continue
		}
		tags[key] = value
	}
	return tags
}

// systemAnnotationDomains are the key prefixes Kubernetes and its tools write
// for themselves, such as kubectl.kubernetes.io/last-applied-configuration or
// meta.helm.sh/release-name. They are not tags.
var systemAnnotationDomains = []string{"kubernetes.io", "k8s.io", "helm.sh"}

func systemAnnotation(key string) bool {
	prefix, _, found := strings.Cut(key, "/")
	if !found {
		return false
	}
	for _, domain := range systemAnnotationDomains {
		if prefix == domain || strings.HasSuffix(prefix, "."+domain) {
			return true
		}
	}
	return false
}

// buildMetadataPatch builds a JSON merge patch on metadata.labels and
// metadata.annotations; an empty map is left out, a nil value deletes the key.
func buildMetadataPatch(labels, annotations map[string]any) ([]byte, error) {
	metadata := map[string]any{}
	if len(labels) > 0 {
		metadata["labels"] = labels
	}
	if len(annotations) > 0 {
		metadata["annotations"] = annotations
	}
	data, err := json.Marshal(map[string]any{"metadata": metadata})
	if err != nil {
		return nil, fmt.Errorf("marshal metadata patch: %w", err)
	}
	return data, nil
}

// validLabelValue reports whether value can be stored as a label value.
func validLabelValue(value string) bool {
	return len(validation.IsValidLabelValue(value)) == 0
}

// validateTagKeys rejects keys that can be neither a label nor an annotation
// key; both follow the qualified name rules.
func validateTagKeys(tags map[string]string) error {
	var problems []string
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		if msgs := validation.IsQualifiedName(key); len(msgs) > 0 {
			problems = append(problems, fmt.Sprintf("key %q is not valid: %s", key, strings.Join(msgs, "; ")))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// copyLabels makes a copy of a labels map.
func copyLabels(labels map[string]string) map[string]string {
	if labels == nil {
		return make(map[string]string)
	}
	result := make(map[string]string, len(labels))
	for k, v := range labels {
		result[k] = v
	}
	return result
}

// listStatefulSets lists all stateful sets in a namespace.
func (p *Provider) listStatefulSets(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.AppsV1().StatefulSets(namespace).List, func(page *appsv1.StatefulSetList) {
		for _, item := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeStatefulSet, item.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_statefulsets", namespace, err)
	}
	return resources, nil
}

// listDaemonSets lists all daemon sets in a namespace.
func (p *Provider) listDaemonSets(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.AppsV1().DaemonSets(namespace).List, func(page *appsv1.DaemonSetList) {
		for _, item := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeDaemonSet, item.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_daemonsets", namespace, err)
	}
	return resources, nil
}

// listJobs lists the jobs in a namespace. Jobs a CronJob created are left
// out: they take their labels from the CronJob's job template and are
// replaced on the next run, so the CronJob is what gets labelled.
func (p *Provider) listJobs(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.BatchV1().Jobs(namespace).List, func(page *batchv1.JobList) {
		for _, item := range page.Items {
			if ownedByCronJob(item.OwnerReferences) {
				continue
			}
			resources = append(resources, p.newResource(ResourceTypeJob, item.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_jobs", namespace, err)
	}
	return resources, nil
}

// listCronJobs lists all cron jobs in a namespace.
func (p *Provider) listCronJobs(ctx context.Context, namespace string) ([]types.Resource, error) {
	var resources []types.Resource
	err := eachPage(ctx, metav1.ListOptions{}, p.clientset.BatchV1().CronJobs(namespace).List, func(page *batchv1.CronJobList) {
		for _, item := range page.Items {
			resources = append(resources, p.newResource(ResourceTypeCronJob, item.ObjectMeta))
		}
	})
	if err != nil {
		return nil, provider.NewProviderError(providerName, "list_cronjobs", namespace, err)
	}
	return resources, nil
}

func ownedByCronJob(owners []metav1.OwnerReference) bool {
	for _, owner := range owners {
		if owner.Kind == "CronJob" && strings.HasPrefix(owner.APIVersion, "batch/") {
			return true
		}
	}
	return false
}

// patchStatefulSetLabels patches labels on a stateful set.
func (p *Provider) patchStatefulSetLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.AppsV1().StatefulSets(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_statefulset_labels", buildResourceID(ResourceTypeStatefulSet, namespace, name), err)
	}
	return nil
}

// patchDaemonSetLabels patches labels on a daemon set.
func (p *Provider) patchDaemonSetLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.AppsV1().DaemonSets(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_daemonset_labels", buildResourceID(ResourceTypeDaemonSet, namespace, name), err)
	}
	return nil
}

// patchJobLabels patches labels on a job.
func (p *Provider) patchJobLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.BatchV1().Jobs(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_job_labels", buildResourceID(ResourceTypeJob, namespace, name), err)
	}
	return nil
}

// patchCronJobLabels patches labels on a cron job.
func (p *Provider) patchCronJobLabels(ctx context.Context, namespace, name string, patch []byte) error {
	_, err := p.clientset.BatchV1().CronJobs(namespace).Patch(ctx, name, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return provider.NewProviderError(providerName, "patch_cronjob_labels", buildResourceID(ResourceTypeCronJob, namespace, name), err)
	}
	return nil
}

// Package k8s provides Kubernetes resource discovery and labeling.
package k8s

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// providerName identifies this provider in resources and errors.
const providerName = "kubernetes"

// Supported resource types.
const (
	ResourceTypePod         = config.KubernetesPod
	ResourceTypeDeployment  = config.KubernetesDeployment
	ResourceTypeService     = config.KubernetesService
	ResourceTypeNamespace   = config.KubernetesNamespace
	ResourceTypeConfigMap   = config.KubernetesConfigMap
	ResourceTypeSecret      = config.KubernetesSecret
	ResourceTypeStatefulSet = config.KubernetesStatefulSet
	ResourceTypeDaemonSet   = config.KubernetesDaemonSet
	ResourceTypeJob         = config.KubernetesJob
	ResourceTypeCronJob     = config.KubernetesCronJob
)

// Provider implements the provider.Provider interface for Kubernetes.
type Provider struct {
	clientset     kubernetes.Interface
	metadata      metadata.Interface
	cluster       config.KubernetesCluster
	namespaces    []string
	resourceTypes []string

	// contextName and source describe the kubeconfig context in use and where
	// it was loaded from, for Target.
	contextName string
	source      string
}

// inClusterKubeconfig is the kubeconfig value that selects the pod's service account.
const inClusterKubeconfig = "in-cluster"

// Client-side limits: client-go defaults to 5 requests per second, and a
// request to an unresponsive API server would otherwise never return.
const (
	clientQPS     = 50
	clientBurst   = 100
	clientTimeout = 60 * time.Second
)

// New creates a new Kubernetes provider with the given cluster configuration.
func New(_ context.Context, cluster config.KubernetesCluster) (*Provider, error) {
	cfg, resolved, err := restConfig(cluster)
	if err != nil {
		return nil, err
	}
	cfg.QPS = clientQPS
	cfg.Burst = clientBurst
	cfg.Timeout = clientTimeout
	cfg.UserAgent = "tagctl"

	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_clientset", "", err)
	}

	metadataClient, err := metadata.NewForConfig(cfg)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_metadata_client", "", err)
	}

	p := NewWithClients(clientset, metadataClient, cluster)
	p.contextName, p.source = resolved.context, resolved.source
	return p, nil
}

// origin is the kubeconfig context a cluster resolved to and where it came from.
type origin struct {
	context string
	source  string
}

// restConfig resolves the API server and credentials for a cluster: the
// in-cluster service account, an explicit kubeconfig file, or the kubectl
// loading rules (KUBECONFIG, then ~/.kube/config, then in-cluster).
func restConfig(cluster config.KubernetesCluster) (*rest.Config, origin, error) {
	if cluster.Kubeconfig == inClusterKubeconfig {
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return nil, origin{}, provider.NewProviderError(providerName, "in_cluster_config", "", err)
		}
		return cfg, origin{source: inClusterKubeconfig}, nil
	}

	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if cluster.Kubeconfig != "" {
		loadingRules.ExplicitPath = expandHome(cluster.Kubeconfig)
	}

	overrides := &clientcmd.ConfigOverrides{CurrentContext: cluster.Context}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)
	cfg, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, origin{}, provider.NewProviderError(providerName, "load_kubeconfig", cluster.Kubeconfig, err)
	}

	// A kubeconfig named in tagctl.yaml can come with a repository; its exec
	// plugin runs a command of its author's choosing, as kubectl would.
	if cluster.Kubeconfig != "" && cfg.ExecProvider != nil {
		log.Info("Kubernetes: cluster %s: the kubeconfig %s runs %q to get credentials; check it if the config file is not yours",
			cluster.Name, cluster.Kubeconfig, cfg.ExecProvider.Command)
	}

	resolved := origin{context: cluster.Context, source: kubeconfigSource(cluster.Kubeconfig, os.Getenv(clientcmd.RecommendedConfigPathEnvVar))}
	if raw, rawErr := clientConfig.RawConfig(); rawErr == nil {
		if resolved.context == "" {
			resolved.context = raw.CurrentContext
		}
		if len(raw.Contexts) == 0 {
			// The loading rules fell back to the pod's service account.
			resolved.source = inClusterKubeconfig
		}
	}
	return cfg, resolved, nil
}

// kubeconfigSource names where the kubeconfig is read from: the configured
// path, the KUBECONFIG variable, or the default file.
func kubeconfigSource(configured, env string) string {
	switch {
	case configured != "":
		return configured
	case env != "":
		return "$" + clientcmd.RecommendedConfigPathEnvVar
	default:
		return "~/" + clientcmd.RecommendedHomeDir + "/" + clientcmd.RecommendedFileName
	}
}

// expandHome replaces a leading ~/ with the user's home directory.
func expandHome(path string) string {
	rest, ok := strings.CutPrefix(path, "~/")
	if !ok {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, rest)
}

// NewWithClients creates a Kubernetes provider from pre-built clients.
// The metadata client serves secrets, whose data tagctl never reads.
func NewWithClients(clientset kubernetes.Interface, metadataClient metadata.Interface, cluster config.KubernetesCluster) *Provider {
	resourceTypes := cluster.ResourceTypes
	if len(resourceTypes) == 0 {
		resourceTypes = slices.Clone(config.KubernetesDefaultResourceTypes)
	}

	return &Provider{
		clientset:     clientset,
		metadata:      metadataClient,
		cluster:       cluster,
		namespaces:    cluster.Namespaces,
		resourceTypes: resourceTypes,
	}
}

// Name returns the provider identifier.
func (p *Provider) Name() string {
	return providerName
}

// ClusterName returns the cluster name.
func (p *Provider) ClusterName() string {
	return p.cluster.Name
}

// Target describes the context, kubeconfig and namespaces of the provider.
// A provider built from clients alone reports the configured values.
func (p *Provider) Target() provider.Target {
	contextName := p.contextName
	if contextName == "" {
		contextName = p.cluster.Context
	}
	identity := "service account"
	if contextName != "" {
		identity = "context " + contextName
	}
	source := p.source
	if source == "" {
		source = kubeconfigSource(p.cluster.Kubeconfig, "")
	}
	return provider.Target{
		Provider:  providerName,
		Account:   p.cluster.Name,
		Identity:  identity,
		Via:       source,
		Scope:     slices.Clone(p.namespaces),
		ScopeKind: provider.ScopeNamespaces,
	}
}

// AccountID returns the cluster name, the account its resources carry, so a
// plan entry is applied to the cluster it was scanned from.
func (p *Provider) AccountID() string {
	return p.cluster.Name
}

type namespacedLister func(ctx context.Context, namespace string) ([]types.Resource, error)

func (p *Provider) namespacedListers() map[string]namespacedLister {
	return map[string]namespacedLister{
		ResourceTypePod:         p.listPods,
		ResourceTypeDeployment:  p.listDeployments,
		ResourceTypeService:     p.listServices,
		ResourceTypeConfigMap:   p.listConfigMaps,
		ResourceTypeSecret:      p.listSecrets,
		ResourceTypeStatefulSet: p.listStatefulSets,
		ResourceTypeDaemonSet:   p.listDaemonSets,
		ResourceTypeJob:         p.listJobs,
		ResourceTypeCronJob:     p.listCronJobs,
	}
}

// ListResources discovers the configured resource types. Without configured
// namespaces each type is listed once across the whole cluster. Errors name
// the cluster and are returned joined, next to whatever was listed.
func (p *Provider) ListResources(ctx context.Context) ([]types.Resource, error) {
	listers := p.namespacedListers()
	for _, rt := range p.resourceTypes {
		if _, ok := listers[rt]; !ok && rt != ResourceTypeNamespace {
			return nil, p.clusterError(provider.NewProviderError(providerName, "list_resources", "",
				&UnsupportedResourceError{ResourceType: rt}))
		}
	}

	namespaces := p.namespaces
	if len(namespaces) == 0 {
		namespaces = []string{metav1.NamespaceAll}
	}

	var calls []func() ([]types.Resource, error)
	for _, rt := range p.resourceTypes {
		if rt == ResourceTypeNamespace {
			calls = append(calls, func() ([]types.Resource, error) { return p.listNamespaces(ctx) })
			continue
		}
		for _, ns := range namespaces {
			calls = append(calls, func() ([]types.Resource, error) { return listers[rt](ctx, ns) })
		}
	}

	results := make([][]types.Resource, len(calls))
	errs := make([]error, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			results[i], errs[i] = call()
			if errs[i] != nil {
				errs[i] = p.clusterError(errs[i])
			}
		})
	}
	wg.Wait()

	return slices.Concat(results...), errors.Join(errs...)
}

func (p *Provider) clusterError(err error) error {
	return fmt.Errorf("cluster %s: %w", p.cluster.Name, err)
}

// ApplyTags applies labels to a Kubernetes resource.
func (p *Provider) ApplyTags(ctx context.Context, resourceID string, tags map[string]string) error {
	// Parse resource ID: type/namespace/name or type/name for cluster-scoped
	resourceType, namespace, name, err := parseResourceID(resourceID)
	if err != nil {
		return provider.NewProviderError(providerName, "apply_labels", resourceID, err)
	}
	if err = p.checkScope(resourceType, namespace, name, slices.Collect(maps.Keys(tags))); err != nil {
		return provider.NewProviderError(providerName, "apply_labels", resourceID, err)
	}

	patch, err := p.tagPatch(tags)
	if err != nil {
		return provider.NewProviderError(providerName, "apply_labels", resourceID, err)
	}
	return p.patchLabels(ctx, "apply_labels", resourceID, resourceType, namespace, name, patch)
}

// tagPatch builds the merge patch that sets tags. Without annotations every
// tag is a label and must be a valid one. With annotations a tag is a label
// when its value is a valid label value and an annotation otherwise, and the
// same patch deletes the key from the other place, so a key never lives in
// both and a stale label cannot shadow a new annotation.
func (p *Provider) tagPatch(tags map[string]string) ([]byte, error) {
	if !p.cluster.Annotations {
		if err := validateLabels(tags); err != nil {
			return nil, fmt.Errorf("%w (set annotations: true on the cluster to store such values as annotations)", err)
		}
		return buildLabelPatch(tags)
	}
	if err := validateTagKeys(tags); err != nil {
		return nil, err
	}
	labels := make(map[string]any, len(tags))
	annotations := make(map[string]any, len(tags))
	for key, value := range tags {
		if validLabelValue(value) {
			labels[key], annotations[key] = value, nil
		} else {
			labels[key], annotations[key] = nil, value
		}
	}
	return buildMetadataPatch(labels, annotations)
}

// RemoveTags deletes labels from a Kubernetes resource.
func (p *Provider) RemoveTags(ctx context.Context, resource types.Resource, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	resourceType, namespace, name, err := parseResourceID(resource.ID)
	if err != nil {
		return provider.NewProviderError(providerName, "remove_labels", resource.ID, err)
	}
	if err = p.checkScope(resourceType, namespace, name, keys); err != nil {
		return provider.NewProviderError(providerName, "remove_labels", resource.ID, err)
	}

	// A null value in a JSON merge patch deletes the key.
	labels := make(map[string]any, len(keys))
	for _, key := range keys {
		labels[key] = nil
	}
	var annotations map[string]any
	if p.cluster.Annotations {
		annotations = maps.Clone(labels)
	}
	patch, err := buildMetadataPatch(labels, annotations)
	if err != nil {
		return provider.NewProviderError(providerName, "remove_labels", resource.ID, err)
	}
	return p.patchLabels(ctx, "remove_labels", resource.ID, resourceType, namespace, name, patch)
}

// checkScope refuses a write the scan could not have proposed: a resource
// type the cluster does not scan, a namespace outside the configured ones,
// or a key under a prefix Kubernetes reserves (kubernetes.io, k8s.io and
// their subdomains, where labels such as pod-security.kubernetes.io/enforce
// change how the cluster treats the resource). app.kubernetes.io, the
// recommended application labels, stays writable.
func (p *Provider) checkScope(resourceType, namespace, name string, keys []string) error {
	if slices.Contains(config.KubernetesResourceTypes, resourceType) && !slices.Contains(p.resourceTypes, resourceType) {
		return fmt.Errorf("resource type %q is not scanned on cluster %s", resourceType, p.cluster.Name)
	}
	ns := namespace
	if resourceType == ResourceTypeNamespace {
		ns = name
	}
	if len(p.namespaces) > 0 && ns != "" && !slices.Contains(p.namespaces, ns) {
		return fmt.Errorf("namespace %q is not scanned on cluster %s", ns, p.cluster.Name)
	}
	for _, key := range keys {
		if reservedKey(key) {
			return fmt.Errorf("key %q is under a prefix Kubernetes reserves; tagctl does not write it", key)
		}
	}
	return nil
}

// reservedKey reports whether a label or annotation key has a prefix
// Kubernetes reserves for itself, except app.kubernetes.io.
func reservedKey(key string) bool {
	prefix, _, found := strings.Cut(key, "/")
	if !found {
		return false
	}
	prefix = strings.ToLower(prefix)
	if prefix == "app.kubernetes.io" {
		return false
	}
	for _, reserved := range []string{"kubernetes.io", "k8s.io"} {
		if prefix == reserved || strings.HasSuffix(prefix, "."+reserved) {
			return true
		}
	}
	return false
}

// patchLabels sends a label merge patch to the resource a parsed ID names.
func (p *Provider) patchLabels(ctx context.Context, operation, resourceID, resourceType, namespace, name string, patch []byte) error {
	switch resourceType {
	case ResourceTypePod:
		return p.patchPodLabels(ctx, namespace, name, patch)
	case ResourceTypeDeployment:
		return p.patchDeploymentLabels(ctx, namespace, name, patch)
	case ResourceTypeService:
		return p.patchServiceLabels(ctx, namespace, name, patch)
	case ResourceTypeNamespace:
		return p.patchNamespaceLabels(ctx, name, patch)
	case ResourceTypeConfigMap:
		return p.patchConfigMapLabels(ctx, namespace, name, patch)
	case ResourceTypeSecret:
		return p.patchSecretLabels(ctx, namespace, name, patch)
	case ResourceTypeStatefulSet:
		return p.patchStatefulSetLabels(ctx, namespace, name, patch)
	case ResourceTypeDaemonSet:
		return p.patchDaemonSetLabels(ctx, namespace, name, patch)
	case ResourceTypeJob:
		return p.patchJobLabels(ctx, namespace, name, patch)
	case ResourceTypeCronJob:
		return p.patchCronJobLabels(ctx, namespace, name, patch)
	default:
		return provider.NewProviderError(providerName, operation, resourceID,
			&UnsupportedResourceError{ResourceType: resourceType})
	}
}

// UnsupportedResourceError is returned when trying to operate on an unsupported resource type.
type UnsupportedResourceError struct {
	ResourceType string
}

func (e *UnsupportedResourceError) Error() string {
	return "unsupported resource type: " + e.ResourceType
}

// CurrentContext returns the context a kubeconfig selects when none is named:
// its current-context, read with the loading rules New uses (an explicit path,
// then KUBECONFIG, then ~/.kube/config). The in-cluster kubeconfig has no
// contexts and returns "in-cluster".
func CurrentContext(kubeconfig string) (string, error) {
	if kubeconfig == inClusterKubeconfig {
		return inClusterKubeconfig, nil
	}
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		loadingRules.ExplicitPath = expandHome(kubeconfig)
	}
	raw, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, &clientcmd.ConfigOverrides{}).RawConfig()
	if err != nil {
		return "", provider.NewProviderError(providerName, "load_kubeconfig", kubeconfig, err)
	}
	if raw.CurrentContext == "" {
		return "", provider.NewProviderError(providerName, "load_kubeconfig", kubeconfig,
			errors.New("the kubeconfig has no current-context; name one with --context"))
	}
	return raw.CurrentContext, nil
}

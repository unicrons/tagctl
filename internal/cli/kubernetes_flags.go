package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider/k8s"
)

const (
	flagKubeconfig  = "kubeconfig"
	flagContext     = "context"
	flagNamespace   = "namespace"
	flagAnnotations = "annotations"
)

// kubeconfigCurrentContext names the default context of a kubeconfig; tests
// replace it.
var kubeconfigCurrentContext = k8s.CurrentContext

// kubernetesFlags are the cluster fields set through flags.
type kubernetesFlags struct {
	kubeconfig string
	contexts   []string
	namespaces []string

	// annotations turns on annotations as a second tag source.
	annotations bool
}

func (f kubernetesFlags) set() bool {
	return f.kubeconfig != "" || len(f.contexts) > 0 || len(f.namespaces) > 0
}

// addKubernetesFlags registers the Kubernetes flags shared by the commands
// that talk to clusters. They mirror the cluster fields in tagctl.yaml.
func addKubernetesFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.String(flagKubeconfig, "", `kubeconfig file, or "in-cluster" (default: KUBECONFIG, then ~/.kube/config)`)
	f.StringSlice(flagContext, nil, "kubeconfig context(s) to use; several scan one cluster each (default: the current context)")
	f.StringSlice(flagNamespace, nil, "namespace(s) to scan (default: all namespaces)")
	f.Bool(flagAnnotations, false, "also read annotations as tags, and write values labels cannot hold as annotations, on every cluster")
}

// readKubernetesFlags returns the cluster fields set through flags.
func readKubernetesFlags(cmd *cobra.Command) kubernetesFlags {
	f := cmd.Flags()
	var flags kubernetesFlags
	flags.kubeconfig, _ = f.GetString(flagKubeconfig)
	flags.contexts, _ = f.GetStringSlice(flagContext)
	flags.namespaces, _ = f.GetStringSlice(flagNamespace)
	flags.annotations, _ = f.GetBool(flagAnnotations)
	// An unset slice flag reads back empty, not nil; nil keeps "all namespaces"
	// identical to a config without the key.
	if len(flags.namespaces) == 0 {
		flags.namespaces = nil
	}
	return flags
}

// applyKubernetesFlags overrides the single configured cluster with the flag
// values. With no cluster configured it creates one per --context, named
// after it, or one for the kubeconfig's current context.
func applyKubernetesFlags(cfg *config.Config, flags kubernetesFlags) error {
	if !flags.set() {
		if !flags.annotations {
			return nil
		}
		// --annotations alone turns them on for every configured cluster,
		// or for the current context when none is configured.
		if len(cfg.Clouds.Kubernetes) == 0 {
			clusters, err := clustersFromFlags(flags)
			if err != nil {
				return err
			}
			cfg.Clouds.Kubernetes = clusters
		}
		for i := range cfg.Clouds.Kubernetes {
			cfg.Clouds.Kubernetes[i].Annotations = true
		}
		return cfg.Validate()
	}

	switch configured := len(cfg.Clouds.Kubernetes); {
	case configured > 1:
		return fmt.Errorf("--%s, --%s and --%s apply to a single cluster; tagctl.yaml configures %d",
			flagKubeconfig, flagContext, flagNamespace, configured)
	case configured == 1:
		if len(flags.contexts) > 1 {
			return fmt.Errorf("--%s names %d contexts, but tagctl.yaml configures a cluster already; pass one, or remove clouds.kubernetes",
				flagContext, len(flags.contexts))
		}
		cluster := &cfg.Clouds.Kubernetes[0]
		if flags.kubeconfig != "" {
			cluster.Kubeconfig = flags.kubeconfig
		}
		if len(flags.contexts) == 1 {
			cluster.Context = flags.contexts[0]
		}
		if len(flags.namespaces) > 0 {
			cluster.Namespaces = flags.namespaces
		}
		cluster.Annotations = cluster.Annotations || flags.annotations
	default:
		clusters, err := clustersFromFlags(flags)
		if err != nil {
			return err
		}
		cfg.Clouds.Kubernetes = clusters
	}
	return cfg.Validate()
}

// clustersFromFlags builds one cluster per --context, or one for the current
// context of the kubeconfig when none is given.
func clustersFromFlags(flags kubernetesFlags) ([]config.KubernetesCluster, error) {
	contexts := flags.contexts
	if len(contexts) == 0 {
		current, err := kubeconfigCurrentContext(flags.kubeconfig)
		if err != nil {
			return nil, err
		}
		contexts = []string{current}
	}

	clusters := make([]config.KubernetesCluster, 0, len(contexts))
	for _, name := range contexts {
		if name == "" {
			return nil, errors.New("--" + flagContext + " cannot be empty")
		}
		cluster := config.KubernetesCluster{Name: name, Kubeconfig: flags.kubeconfig, Namespaces: flags.namespaces, Annotations: flags.annotations}
		if flags.kubeconfig != k8sInCluster {
			cluster.Context = name
		}
		clusters = append(clusters, cluster)
	}
	return clusters, nil
}

// k8sInCluster is the kubeconfig value that selects the pod's service account.
const k8sInCluster = "in-cluster"

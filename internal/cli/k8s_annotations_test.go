package cli

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/unicrons/tagctl/internal/config"
)

const annotationsConfig = `clouds:
  kubernetes:
    - name: prod
      context: prod
      resource_types: [k8s_deployment]
      annotations: true
policy:
  required:
    - name: owner
      pattern: "^.+@.+$"
    - name: environment
rules:
  defaults:
    - resource: "k8s_*"
      set:
        owner: platform@company.com
        environment: prod
`

func TestScanPlanApply_KubernetesAnnotations(t *testing.T) {
	prod := fake.NewSimpleClientset(appDeployment("worker", map[string]string{"app": "worker"}))
	useFakeClusters(t, map[string]*fake.Clientset{"prod": prod})
	useKubernetesConfig(t, annotationsConfig)

	if err := runScan(scanCmd, nil); err != nil {
		t.Fatalf("runScan() error = %v", err)
	}
	if err := runPlan(planCmd, nil); err != nil {
		t.Fatalf("runPlan() error = %v", err)
	}
	setFlags(t, applyCmd, map[string]string{"auto-approve": "true"})
	if err := runApply(applyCmd, nil); err != nil {
		t.Fatalf("runApply() error = %v", err)
	}

	d, err := prod.AppsV1().Deployments("app").Get(context.Background(), "worker", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Annotations["owner"] != "platform@company.com" || d.Labels["environment"] != "prod" || d.Labels["owner"] != "" {
		t.Fatalf("labels %v, annotations %v, want owner as an annotation and environment as a label", d.Labels, d.Annotations)
	}

	// The next scan reads the annotation back: the resource is compliant.
	if err = runScan(scanCmd, nil); err != nil {
		t.Fatalf("second runScan() error = %v", err)
	}
	for _, f := range latestScan(t).Findings {
		if f.Status != "PASS" {
			t.Errorf("finding after apply = %+v, want every tag compliant", f)
		}
	}
}

func TestApplyKubernetesFlags_Annotations(t *testing.T) {
	t.Run("alone, on every configured cluster", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: []config.KubernetesCluster{{Name: "a"}, {Name: "b"}}}}
		if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--annotations")); err != nil {
			t.Fatal(err)
		}
		for _, c := range cfg.Clouds.Kubernetes {
			if !c.Annotations {
				t.Errorf("cluster %s: annotations not set", c.Name)
			}
		}
	})

	t.Run("alone, no cluster configured", func(t *testing.T) {
		useCurrentContext(t, "kind-dev", nil)
		cfg := &config.Config{}
		if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--annotations")); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.Kubernetes) != 1 || cfg.Clouds.Kubernetes[0].Name != "kind-dev" || !cfg.Clouds.Kubernetes[0].Annotations {
			t.Errorf("clusters = %+v", cfg.Clouds.Kubernetes)
		}
	})

	t.Run("with a context", func(t *testing.T) {
		cfg := &config.Config{}
		if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--context", "staging", "--annotations")); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Clouds.Kubernetes) != 1 || !cfg.Clouds.Kubernetes[0].Annotations {
			t.Errorf("clusters = %+v", cfg.Clouds.Kubernetes)
		}
	})

	t.Run("on the single configured cluster", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: []config.KubernetesCluster{{Name: "a"}}}}
		if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--namespace", "app", "--annotations")); err != nil {
			t.Fatal(err)
		}
		if !cfg.Clouds.Kubernetes[0].Annotations || cfg.Clouds.Kubernetes[0].Namespaces[0] != "app" {
			t.Errorf("cluster = %+v", cfg.Clouds.Kubernetes[0])
		}
	})

	t.Run("not passed keeps the config value", func(t *testing.T) {
		cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: []config.KubernetesCluster{{Name: "a", Annotations: true}}}}
		if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--namespace", "app")); err != nil {
			t.Fatal(err)
		}
		if !cfg.Clouds.Kubernetes[0].Annotations {
			t.Error("annotations: true from the config was dropped")
		}
	})
}

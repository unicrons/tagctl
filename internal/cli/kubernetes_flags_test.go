package cli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

func kubernetesFlagsFrom(t *testing.T, args ...string) kubernetesFlags {
	t.Helper()
	cmd := &cobra.Command{}
	addKubernetesFlags(cmd)
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return readKubernetesFlags(cmd)
}

func useCurrentContext(t *testing.T, name string, err error) {
	t.Helper()
	original := kubeconfigCurrentContext
	kubeconfigCurrentContext = func(string) (string, error) { return name, err }
	t.Cleanup(func() { kubeconfigCurrentContext = original })
}

func TestApplyKubernetesFlags_NoFlagsKeepsConfig(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: []config.KubernetesCluster{{Name: "a"}, {Name: "b"}}}}
	if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t)); err != nil {
		t.Fatalf("applyKubernetesFlags() = %v", err)
	}
	if len(cfg.Clouds.Kubernetes) != 2 {
		t.Errorf("clusters = %+v, want the two configured ones untouched", cfg.Clouds.Kubernetes)
	}
}

func TestApplyKubernetesFlags_CreatesClusters(t *testing.T) {
	useCurrentContext(t, "dev", nil)

	tests := []struct {
		name string
		args []string
		want []config.KubernetesCluster
	}{
		{
			name: "one context",
			args: []string{"--context", "prod", "--namespace", "app", "--namespace", "backend"},
			want: []config.KubernetesCluster{{Name: "prod", Context: "prod", Namespaces: []string{"app", "backend"}}},
		},
		{
			name: "several contexts",
			args: []string{"--kubeconfig", "~/.kube/eks", "--context", "prod,staging"},
			want: []config.KubernetesCluster{
				{Name: "prod", Kubeconfig: "~/.kube/eks", Context: "prod"},
				{Name: "staging", Kubeconfig: "~/.kube/eks", Context: "staging"},
			},
		},
		{
			name: "current context",
			args: []string{"--namespace", "app"},
			want: []config.KubernetesCluster{{Name: "dev", Context: "dev", Namespaces: []string{"app"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{}
			if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, tt.args...)); err != nil {
				t.Fatalf("applyKubernetesFlags() = %v", err)
			}
			if !reflect.DeepEqual(cfg.Clouds.Kubernetes, tt.want) {
				t.Errorf("clusters = %+v, want %+v", cfg.Clouds.Kubernetes, tt.want)
			}
		})
	}
}

func TestApplyKubernetesFlags_InCluster(t *testing.T) {
	useCurrentContext(t, "in-cluster", nil)
	cfg := &config.Config{}
	if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--kubeconfig", "in-cluster")); err != nil {
		t.Fatalf("applyKubernetesFlags() = %v", err)
	}
	want := []config.KubernetesCluster{{Name: "in-cluster", Kubeconfig: "in-cluster"}}
	if !reflect.DeepEqual(cfg.Clouds.Kubernetes, want) {
		t.Errorf("clusters = %+v, want %+v", cfg.Clouds.Kubernetes, want)
	}
}

func TestApplyKubernetesFlags_OverridesSingleCluster(t *testing.T) {
	cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: []config.KubernetesCluster{{
		Name: "prod", Kubeconfig: "~/.kube/config", Context: "old", ResourceTypes: []string{config.KubernetesPod},
	}}}}
	if err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, "--context", "new", "--namespace", "app")); err != nil {
		t.Fatalf("applyKubernetesFlags() = %v", err)
	}
	want := config.KubernetesCluster{
		Name: "prod", Kubeconfig: "~/.kube/config", Context: "new", Namespaces: []string{"app"}, ResourceTypes: []string{config.KubernetesPod},
	}
	if !reflect.DeepEqual(cfg.Clouds.Kubernetes[0], want) {
		t.Errorf("cluster = %+v, want the name and resource types kept, the flags applied: %+v", cfg.Clouds.Kubernetes[0], want)
	}
}

func TestApplyKubernetesFlags_Errors(t *testing.T) {
	two := []config.KubernetesCluster{{Name: "a"}, {Name: "b"}}
	one := []config.KubernetesCluster{{Name: "a"}}
	tests := []struct {
		name       string
		configured []config.KubernetesCluster
		args       []string
		current    error
		wantErr    string
	}{
		{name: "several clusters configured", configured: two, args: []string{"--context", "x"}, wantErr: "single cluster; tagctl.yaml configures 2"},
		{name: "several contexts over a configured cluster", configured: one, args: []string{"--context", "x,y"}, wantErr: "names 2 contexts"},
		{name: "repeated context", args: []string{"--context", "x,x"}, wantErr: `name "x" is used by another cluster`},
		{name: "empty context", args: []string{"--context", ","}, wantErr: "cannot be empty"},
		{name: "no current context", args: []string{"--namespace", "app"}, current: errors.New("no current-context"), wantErr: "no current-context"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useCurrentContext(t, "", tt.current)
			cfg := &config.Config{Clouds: config.CloudsConfig{Kubernetes: tt.configured}}
			err := applyKubernetesFlags(cfg, kubernetesFlagsFrom(t, tt.args...))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("applyKubernetesFlags() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestScan_KubernetesFlagsWithoutAClusterInTheConfig(t *testing.T) {
	var built []config.KubernetesCluster
	original := newKubernetesProvider
	newKubernetesProvider = func(_ context.Context, cluster config.KubernetesCluster) (provider.Provider, error) {
		built = append(built, cluster)
		return failingCluster{}, nil
	}
	t.Cleanup(func() { newKubernetesProvider = original })

	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", demoPolicy)
	run := execute(t, "scan", "k8s", "--config", cfg, "--no-files", "--context", "prod", "--namespace", "app")

	if run.err != nil {
		t.Fatalf("scan error = %v\n%s", run.err, run.stderr)
	}
	want := []config.KubernetesCluster{{Name: "prod", Context: "prod", Namespaces: []string{"app"}}}
	if !reflect.DeepEqual(built, want) {
		t.Errorf("clusters built = %+v, want %+v", built, want)
	}
	if strings.Contains(run.stderr, "DEMO MODE") {
		t.Errorf("a cluster from flags must not fall back to demo mode:\n%s", run.stderr)
	}
}

func TestScan_KubernetesFlagsRejectAMultiClusterConfig(t *testing.T) {
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", "clouds:\n  kubernetes:\n    - name: a\n    - name: b\n"+demoPolicy)
	run := execute(t, "scan", "k8s", "--config", cfg, "--no-files", "--context", "prod")
	if run.err == nil || !strings.Contains(run.err.Error(), "single cluster") || ExitCode(run.err) != exitError {
		t.Errorf("scan error = %v, want the single-cluster error with exit code %d", run.err, exitError)
	}
}

func TestKubernetesFlags_OnlyOnClusterCommands(t *testing.T) {
	for _, cmd := range []*cobra.Command{scanKubernetesCmd, applyKubernetesCmd} {
		if cmd.Flags().Lookup(flagContext) == nil || cmd.Flags().Lookup(flagKubeconfig) == nil || cmd.Flags().Lookup(flagNamespace) == nil {
			t.Errorf("%s lacks the Kubernetes flags", cmd.Name())
		}
	}
	if costCmd.Flags().Lookup(flagContext) != nil {
		t.Error("cost reads AWS only and must not offer --context")
	}
}

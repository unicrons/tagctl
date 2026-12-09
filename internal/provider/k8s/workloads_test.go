package k8s

import (
	"context"
	"errors"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

func workloadMeta(namespace, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{"app": name}}
}

// workloadClientset holds two of each workload type, in two namespaces, and
// a Job that a CronJob created.
func workloadClientset() *fake.Clientset {
	cronOwned := workloadMeta("batch", "nightly-29012345")
	cronOwned.OwnerReferences = []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: "nightly"}}
	return fake.NewSimpleClientset(
		&appsv1.StatefulSet{ObjectMeta: workloadMeta("data", "postgres")},
		&appsv1.StatefulSet{ObjectMeta: workloadMeta("batch", "redis")},
		&appsv1.DaemonSet{ObjectMeta: workloadMeta("kube-system", "node-exporter")},
		&appsv1.DaemonSet{ObjectMeta: workloadMeta("data", "fluent-bit")},
		&batchv1.Job{ObjectMeta: workloadMeta("batch", "migrate")},
		&batchv1.Job{ObjectMeta: cronOwned},
		&batchv1.CronJob{ObjectMeta: workloadMeta("batch", "nightly")},
		&batchv1.CronJob{ObjectMeta: workloadMeta("data", "backup")},
	)
}

func resourceIDs(resources []types.Resource) []string {
	ids := make([]string, len(resources))
	for i, r := range resources {
		ids[i] = r.ID
	}
	slices.Sort(ids)
	return ids
}

func TestListResources_Workloads(t *testing.T) {
	workloadTypes := []string{ResourceTypeStatefulSet, ResourceTypeDaemonSet, ResourceTypeJob, ResourceTypeCronJob}
	tests := []struct {
		name       string
		namespaces []string
		want       []string
	}{
		{"cluster-wide", nil, []string{
			"k8s_cronjob/batch/nightly", "k8s_cronjob/data/backup",
			"k8s_daemonset/data/fluent-bit", "k8s_daemonset/kube-system/node-exporter",
			"k8s_job/batch/migrate",
			"k8s_statefulset/batch/redis", "k8s_statefulset/data/postgres",
		}},
		{"one namespace", []string{"data"}, []string{
			"k8s_cronjob/data/backup", "k8s_daemonset/data/fluent-bit", "k8s_statefulset/data/postgres",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clientset := workloadClientset()
			if tt.namespaces != nil {
				for _, ns := range tt.namespaces {
					_ = clientset.Tracker().Add(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
				}
			}
			p := NewWithClients(clientset, fakeMetadata(t), config.KubernetesCluster{
				Name: "prod", Namespaces: tt.namespaces, ResourceTypes: workloadTypes,
			})

			resources, err := p.ListResources(context.Background())

			if err != nil {
				t.Fatalf("ListResources() error = %v", err)
			}
			if got := resourceIDs(resources); !slices.Equal(got, tt.want) {
				t.Errorf("ids = %v\nwant  %v", got, tt.want)
			}
			for _, r := range resources {
				if r.Provider != providerName || r.Account != "prod" || r.Region == "" || r.Tags["app"] == "" {
					t.Errorf("resource = %+v, want provider, cluster, namespace and labels", r)
				}
			}
		})
	}
}

func TestListWorkloads_Errors(t *testing.T) {
	denied := errors.New("forbidden")
	tests := []struct {
		resource, operation string
		list                func(*Provider) ([]types.Resource, error)
	}{
		{"statefulsets", "list_statefulsets", func(p *Provider) ([]types.Resource, error) { return p.listStatefulSets(context.Background(), "data") }},
		{"daemonsets", "list_daemonsets", func(p *Provider) ([]types.Resource, error) { return p.listDaemonSets(context.Background(), "data") }},
		{"jobs", "list_jobs", func(p *Provider) ([]types.Resource, error) { return p.listJobs(context.Background(), "data") }},
		{"cronjobs", "list_cronjobs", func(p *Provider) ([]types.Resource, error) { return p.listCronJobs(context.Background(), "data") }},
	}
	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			clientset := fake.NewSimpleClientset()
			clientset.PrependReactor("list", tt.resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, denied })
			p := NewWithClients(clientset, fakeMetadata(t), config.KubernetesCluster{Name: "prod"})

			_, err := tt.list(p)

			assertProviderError(t, err, tt.operation, "data")
			if !errors.Is(err, denied) {
				t.Errorf("err = %v, want the API error", err)
			}
		})
	}
}

func TestOwnedByCronJob(t *testing.T) {
	for _, tt := range []struct {
		owners []metav1.OwnerReference
		want   bool
	}{
		{nil, false},
		{[]metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob"}}, true},
		{[]metav1.OwnerReference{{APIVersion: "example.com/v1", Kind: "CronJob"}}, false},
		{[]metav1.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow"}}, false},
	} {
		if got := ownedByCronJob(tt.owners); got != tt.want {
			t.Errorf("ownedByCronJob(%v) = %v, want %v", tt.owners, got, tt.want)
		}
	}
}

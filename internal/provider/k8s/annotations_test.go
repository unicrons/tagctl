package k8s

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

const ownerEmail = "platform@company.com"

func annotatedMeta() metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name: applyName, Namespace: applyNamespace,
		Labels: map[string]string{"app": "api", "team": "web"},
		Annotations: map[string]string{
			"owner": ownerEmail,
			"team":  "from-annotation",
			"kubectl.kubernetes.io/last-applied-configuration": "{}",
			"deployment.kubernetes.io/revision":                "3",
			"meta.helm.sh/release-name":                        "api",
			"example.com/runbook":                              "https://runbooks.example.com/api",
		},
	}
}

func annotationsProvider(t *testing.T, enabled bool, objects ...runtime.Object) (*Provider, *fake.Clientset) {
	t.Helper()
	clientset := fake.NewSimpleClientset(objects...)
	return NewWithClients(clientset, fakeMetadata(t), config.KubernetesCluster{Name: "prod", Annotations: enabled}), clientset
}

func TestTagsOf(t *testing.T) {
	off, _ := annotationsProvider(t, false)
	if got := off.tagsOf(annotatedMeta()); len(got) != 2 || got["owner"] != "" {
		t.Errorf("without annotations: tags = %v, want the labels only", got)
	}

	on, _ := annotationsProvider(t, true)
	got := on.tagsOf(annotatedMeta())
	want := map[string]string{"app": "api", "team": "web", "owner": ownerEmail, "example.com/runbook": "https://runbooks.example.com/api"}
	if len(got) != len(want) {
		t.Fatalf("tags = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("tags[%s] = %q, want %q (labels win, system annotations are skipped)", k, got[k], v)
		}
	}
}

func TestSystemAnnotation(t *testing.T) {
	for key, want := range map[string]bool{
		"kubectl.kubernetes.io/last-applied-configuration": true,
		"kubernetes.io/change-cause":                       true,
		"deployment.kubernetes.io/revision":                true,
		"cluster-autoscaler.k8s.io/safe-to-evict":          true,
		"meta.helm.sh/release-namespace":                   true,
		"helm.sh/hook":                                     true,
		"owner":                                            false,
		"example.com/owner":                                false,
		"notkubernetes.io/owner":                           false,
	} {
		if got := systemAnnotation(key); got != want {
			t.Errorf("systemAnnotation(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestListResources_ReadsAnnotations(t *testing.T) {
	p, _ := annotationsProvider(t, true, &appsv1.Deployment{ObjectMeta: annotatedMeta()})
	p.resourceTypes = []string{ResourceTypeDeployment}

	resources, err := p.ListResources(context.Background())

	if err != nil || len(resources) != 1 {
		t.Fatalf("ListResources() = %v, %v", resources, err)
	}
	if resources[0].Tags["owner"] != ownerEmail || resources[0].Tags["team"] != "web" {
		t.Errorf("tags = %v", resources[0].Tags)
	}
}

func deployment(t *testing.T, clientset *fake.Clientset) *appsv1.Deployment {
	t.Helper()
	d, err := clientset.AppsV1().Deployments(applyNamespace).Get(context.Background(), applyName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestApplyTags_AnnotationForValuesLabelsCannotHold(t *testing.T) {
	existing := metav1.ObjectMeta{
		Name: applyName, Namespace: applyNamespace,
		Labels:      map[string]string{"app": "api", "owner": "old-team"},
		Annotations: map[string]string{"environment": "Production env", "keep": "me"},
	}
	p, clientset := annotationsProvider(t, true, &appsv1.Deployment{ObjectMeta: existing})

	err := p.ApplyTags(context.Background(), "k8s_deployment/payments/api", map[string]string{"owner": ownerEmail, "environment": "prod"})

	if err != nil {
		t.Fatalf("ApplyTags() error = %v", err)
	}
	d := deployment(t, clientset)
	if d.Annotations["owner"] != ownerEmail || d.Labels["owner"] != "" {
		t.Errorf("owner: labels %v, annotations %v, want an annotation and no stale label", d.Labels, d.Annotations)
	}
	if d.Labels["environment"] != "prod" || d.Annotations["environment"] != "" {
		t.Errorf("environment: labels %v, annotations %v, want a label and no annotation", d.Labels, d.Annotations)
	}
	if d.Labels["app"] != "api" || d.Annotations["keep"] != "me" {
		t.Errorf("unrelated keys changed: labels %v, annotations %v", d.Labels, d.Annotations)
	}
}

func TestApplyTags_AnnotationsOnSecrets(t *testing.T) {
	ctx := context.Background()
	metadataClient := fakeMetadata(t, secretMetadata(applyNamespace, applyName, map[string]string{"app": "api"}))
	p := NewWithClients(fake.NewSimpleClientset(), metadataClient, config.KubernetesCluster{Name: "prod", Annotations: true, ResourceTypes: config.KubernetesResourceTypes})

	if err := p.ApplyTags(ctx, "k8s_secret/payments/api", map[string]string{"owner": ownerEmail}); err != nil {
		t.Fatalf("ApplyTags() error = %v", err)
	}
	got, err := metadataClient.Resource(secretsResource).Namespace(applyNamespace).Get(ctx, applyName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Annotations["owner"] != ownerEmail || got.Labels["app"] != "api" {
		t.Errorf("labels %v, annotations %v", got.Labels, got.Annotations)
	}
}

func TestApplyTags_InvalidKeyIsRejectedWithAnnotations(t *testing.T) {
	p, clientset := annotationsProvider(t, true, &appsv1.Deployment{ObjectMeta: labelled(applyNamespace)})
	err := p.ApplyTags(context.Background(), "k8s_deployment/payments/api", map[string]string{"Cost Center": "x"})
	if err == nil || !strings.Contains(err.Error(), `key "Cost Center" is not valid`) {
		t.Errorf("error = %v", err)
	}
	if n := len(clientset.Actions()); n != 0 {
		t.Errorf("made %d API calls", n)
	}
}

func TestApplyTags_WithoutAnnotationsPointsAtTheOption(t *testing.T) {
	p, _ := annotationsProvider(t, false, &appsv1.Deployment{ObjectMeta: labelled(applyNamespace)})
	err := p.ApplyTags(context.Background(), "k8s_deployment/payments/api", map[string]string{"owner": ownerEmail})
	if err == nil || !strings.Contains(err.Error(), "annotations: true") {
		t.Errorf("error = %v, want it to name the annotations option", err)
	}
}

func TestRemoveTags_Annotations(t *testing.T) {
	meta := func() metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name: applyName, Namespace: applyNamespace,
			Labels:      map[string]string{"app": "api", "Env": "prod"},
			Annotations: map[string]string{"Env": "prod", "owner": ownerEmail},
		}
	}
	resource := types.Resource{ID: "k8s_deployment/payments/api"}

	on, clientset := annotationsProvider(t, true, &appsv1.Deployment{ObjectMeta: meta()})
	if err := on.RemoveTags(context.Background(), resource, []string{"Env", "owner"}); err != nil {
		t.Fatal(err)
	}
	d := deployment(t, clientset)
	if len(d.Annotations) != 0 || d.Labels["Env"] != "" || d.Labels["app"] != "api" {
		t.Errorf("with annotations: labels %v, annotations %v, want both places cleared", d.Labels, d.Annotations)
	}

	off, clientset := annotationsProvider(t, false, &appsv1.Deployment{ObjectMeta: meta()})
	if err := off.RemoveTags(context.Background(), resource, []string{"Env"}); err != nil {
		t.Fatal(err)
	}
	d = deployment(t, clientset)
	if d.Labels["Env"] != "" || d.Annotations["Env"] != "prod" {
		t.Errorf("without annotations: labels %v, annotations %v, want annotations untouched", d.Labels, d.Annotations)
	}
}

func TestBuildMetadataPatch(t *testing.T) {
	patch, err := buildMetadataPatch(map[string]any{"a": "1"}, map[string]any{"a": nil, "b": "x@y"})
	if err != nil {
		t.Fatal(err)
	}
	if string(patch) != `{"metadata":{"annotations":{"a":null,"b":"x@y"},"labels":{"a":"1"}}}` {
		t.Errorf("patch = %s", patch)
	}
	patch, _ = buildMetadataPatch(map[string]any{"a": nil}, nil)
	if string(patch) != `{"metadata":{"labels":{"a":null}}}` {
		t.Errorf("patch = %s, want no annotations key", patch)
	}
}

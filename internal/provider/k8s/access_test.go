package k8s

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/unicrons/tagctl/internal/config"
)

// reviewingClientset answers every SelfSubjectAccessReview with allow, unless
// its description is in denied, and records the questions.
func reviewingClientset(denied map[string]bool, asked *[]string, err error) *fake.Clientset {
	clientset := fake.NewClientset()
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if err != nil {
			return true, nil, err
		}
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		question := describeCheck(*review.Spec.ResourceAttributes)
		*asked = append(*asked, question)
		review.Status.Allowed = !denied[question]
		return true, review, nil
	})
	return clientset
}

func TestCheckAccess_ClusterWide(t *testing.T) {
	var asked []string
	p := NewWithClients(reviewingClientset(map[string]bool{"list deployments.apps --all-namespaces": true}, &asked, nil), nil,
		config.KubernetesCluster{Name: "prod", ResourceTypes: []string{ResourceTypePod, ResourceTypeDeployment, ResourceTypeNamespace}})

	report, err := p.CheckAccess(context.Background(), false)

	if err != nil {
		t.Fatal(err)
	}
	want := []string{"list pods --all-namespaces", "list deployments.apps --all-namespaces", "list namespaces --all-namespaces"}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	if report.Checked != 3 || !slices.Equal(report.Denied, []string{"list deployments.apps --all-namespaces"}) ||
		!slices.Equal(report.Impact, []string{"scan skips k8s_deployment"}) {
		t.Errorf("report = %+v", report)
	}
}

func TestCheckAccess_NamespacesAndWrite(t *testing.T) {
	var asked []string
	denied := map[string]bool{"patch services -n backend": true}
	p := NewWithClients(reviewingClientset(denied, &asked, nil), nil, config.KubernetesCluster{
		Name: "prod", Namespaces: []string{"app", "backend"}, ResourceTypes: []string{ResourceTypeService, ResourceTypeNamespace},
	})

	report, err := p.CheckAccess(context.Background(), true)

	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"list services -n app", "list services -n backend", "patch services -n app", "patch services -n backend",
		"get namespaces/app", "get namespaces/backend", "patch namespaces --all-namespaces", "patch namespaces/app",
	} {
		if !slices.Contains(asked, want) {
			t.Errorf("did not ask %q; asked %v", want, asked)
		}
	}
	if slices.Contains(asked, "list namespaces --all-namespaces") {
		t.Error("with namespaces configured the namespaces are read by name, not listed")
	}
	if !slices.Equal(report.Impact, []string{"apply fails for k8s_service in backend"}) {
		t.Errorf("impact = %v", report.Impact)
	}
}

func TestCheckAccess_ReviewError(t *testing.T) {
	var asked []string
	p := NewWithClients(reviewingClientset(nil, &asked, errors.New("connection refused")), nil, config.KubernetesCluster{Name: "prod"})
	_, err := p.CheckAccess(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "cluster prod") {
		t.Errorf("CheckAccess() error = %v, want the cluster named", err)
	}
}

func TestAPIResources_CoverEveryType(t *testing.T) {
	for _, rt := range config.KubernetesResourceTypes {
		if _, ok := apiResources[rt]; !ok {
			t.Errorf("%s has no API resource for the access check", rt)
		}
	}
}

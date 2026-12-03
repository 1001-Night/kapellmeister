package helm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kubetesting "k8s.io/client-go/testing"

	"gitlab.com/1001n/kapellmeister/config"
)

func TestEnsureNamespaceCreatesOwnedNamespace(t *testing.T) {
	clientset := fake.NewClientset()
	client := &Client{
		KubeClient: clientset,
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}

	created, err := client.ensureNamespace(context.Background())
	if err != nil {
		t.Fatalf("ensureNamespace() error = %v", err)
	}
	if !created {
		t.Fatal("ensureNamespace() created = false, want true")
	}

	namespace, err := clientset.CoreV1().Namespaces().Get(
		context.Background(),
		"kapellmeister",
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get namespace: %v", err)
	}
	if namespace.Labels[namespaceOwnerLabel] != "true" {
		t.Fatalf("owner label = %q, want true", namespace.Labels[namespaceOwnerLabel])
	}
}

func TestEnsureNamespaceKeepsExistingNamespace(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "kapellmeister"},
	})
	client := &Client{
		KubeClient: clientset,
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}

	created, err := client.ensureNamespace(context.Background())
	if err != nil {
		t.Fatalf("ensureNamespace() error = %v", err)
	}
	if created {
		t.Fatal("ensureNamespace() created = true, want false")
	}

	namespace, err := clientset.CoreV1().Namespaces().Get(
		context.Background(),
		"kapellmeister",
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get namespace: %v", err)
	}
	if _, exists := namespace.Labels[namespaceOwnerLabel]; exists {
		t.Fatal("existing namespace unexpectedly received an owner label")
	}
}

func TestEnsureNamespaceReportsDeletionInProgress(t *testing.T) {
	now := metav1.Now()
	for _, test := range []struct {
		name              string
		phase             corev1.NamespacePhase
		deletionTimestamp *metav1.Time
	}{
		{name: "terminating phase", phase: corev1.NamespaceTerminating},
		{name: "deletion timestamp", phase: corev1.NamespaceActive, deletionTimestamp: &now},
	} {
		t.Run(test.name, func(t *testing.T) {
			opts := config.DefaultOptions()
			clientset := fake.NewClientset(&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: opts.Namespace, DeletionTimestamp: test.deletionTimestamp},
				Status:     corev1.NamespaceStatus{Phase: test.phase},
			})
			client := &Client{KubeClient: clientset, Options: opts}

			created, err := client.ensureNamespace(context.Background())
			if created || err == nil || !strings.Contains(err.Error(), "retry install") {
				t.Fatalf("ensureNamespace() = (%t, %v), want an install retry hint", created, err)
			}
		})
	}
}

func TestDeleteOwnedNamespace(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kapellmeister",
			Labels: map[string]string{
				namespaceOwnerLabel: "true",
			},
		},
	})
	client := &Client{
		KubeClient: clientset,
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}

	namespace, err := client.deleteOwnedNamespace(context.Background())
	if err != nil {
		t.Fatalf("deleteOwnedNamespace() error = %v", err)
	}
	if namespace == nil || namespace.Name != "kapellmeister" {
		t.Fatalf("deleteOwnedNamespace() = %v, want the deleted namespace", namespace)
	}

	_, err = clientset.CoreV1().Namespaces().Get(
		context.Background(),
		"kapellmeister",
		metav1.GetOptions{},
	)
	if !apierrors.IsNotFound(err) {
		t.Fatalf("get namespace error = %v, want NotFound", err)
	}
}

func TestDeleteOwnedNamespaceKeepsUnownedNamespace(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "kapellmeister"},
	})
	client := &Client{
		KubeClient: clientset,
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}

	namespace, err := client.deleteOwnedNamespace(context.Background())
	if err != nil {
		t.Fatalf("deleteOwnedNamespace() error = %v", err)
	}
	if namespace != nil {
		t.Fatalf("deleteOwnedNamespace() = %v, want nil for unowned namespace", namespace)
	}

	_, err = clientset.CoreV1().Namespaces().Get(
		context.Background(),
		"kapellmeister",
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("existing namespace was deleted: %v", err)
	}
}

func TestWaitForNamespaceDeletion(t *testing.T) {
	opts := config.DefaultOptions()
	opts.Timeout = 5 * time.Second
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: opts.Namespace, UID: "original"}}
	clientset := fake.NewClientset()
	client := &Client{KubeClient: clientset, Options: opts}
	reads := 0
	clientset.PrependReactor("get", "namespaces", func(kubetesting.Action) (bool, runtime.Object, error) {
		reads++
		if reads == 1 {
			return true, namespace, nil
		}
		return false, nil, nil
	})

	if err := client.waitForNamespaceDeletion(context.Background(), namespace); err != nil {
		t.Fatalf("waitForNamespaceDeletion() error = %v", err)
	}
	if reads != 2 {
		t.Fatalf("waitForNamespaceDeletion() read namespace %d times, want 2", reads)
	}
}

func TestWaitForNamespaceDeletionTimesOut(t *testing.T) {
	opts := config.DefaultOptions()
	opts.Timeout = 20 * time.Millisecond
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: opts.Namespace, UID: "original"}}
	client := &Client{KubeClient: fake.NewClientset(namespace), Options: opts}

	err := client.waitForNamespaceDeletion(context.Background(), namespace)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), opts.Namespace) {
		t.Fatalf("waitForNamespaceDeletion() error = %v, want a timeout naming the namespace", err)
	}
}

func TestAddNamespacePermissionForInstall(t *testing.T) {
	client := &Client{
		KubeClient: fake.NewClientset(),
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}
	permissions := make(map[permission]struct{})

	err := client.addNamespacePermission(
		context.Background(),
		permissions,
		OperationInstall,
	)
	if err != nil {
		t.Fatalf("addNamespacePermission() error = %v", err)
	}

	required := permission{Verb: "create", Resource: "namespaces"}
	if _, exists := permissions[required]; !exists {
		t.Fatalf("permissions do not contain %#v", required)
	}
}

func TestAddNamespacePermissionForUninstall(t *testing.T) {
	client := &Client{
		KubeClient: fake.NewClientset(&corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: "kapellmeister",
				Labels: map[string]string{
					namespaceOwnerLabel: "true",
				},
			},
		}),
		Options: config.Options{
			Namespace: "kapellmeister",
		},
	}
	permissions := make(map[permission]struct{})

	err := client.addNamespacePermission(
		context.Background(),
		permissions,
		OperationUninstall,
	)
	if err != nil {
		t.Fatalf("addNamespacePermission() error = %v", err)
	}

	required := permission{Verb: "delete", Resource: "namespaces"}
	if _, exists := permissions[required]; !exists {
		t.Fatalf("permissions do not contain %#v", required)
	}
}

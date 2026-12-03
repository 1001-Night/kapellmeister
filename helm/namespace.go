package helm

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

const namespaceOwnerLabel = "kapellmeister.io/owned"

// ensureNamespace создаёт namespace и отмечает его как принадлежащий утилите.
func (c *Client) ensureNamespace(ctx context.Context) (bool, error) {
	namespace, err := c.KubeClient.CoreV1().Namespaces().Get(
		ctx,
		c.Options.Namespace,
		metav1.GetOptions{},
	)
	if err == nil {
		if namespace.DeletionTimestamp != nil || namespace.Status.Phase == corev1.NamespaceTerminating {
			return false, namespaceTerminatingError(namespace.Name)
		}
		return false, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("get namespace %q: %w", c.Options.Namespace, err)
	}

	_, err = c.KubeClient.CoreV1().Namespaces().Create(
		ctx,
		&corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: c.Options.Namespace,
				Labels: map[string]string{
					namespaceOwnerLabel: "true",
				},
			},
		},
		metav1.CreateOptions{},
	)
	if apierrors.IsAlreadyExists(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("create namespace %q: %w", c.Options.Namespace, err)
	}

	return true, nil
}

func namespaceTerminatingError(name string) error {
	return fmt.Errorf("namespace %q is still being deleted. Wait for deletion to finish, then retry install", name)
}

// deleteOwnedNamespace не удаляет namespace, созданный не нашей утилитой.
func (c *Client) deleteOwnedNamespace(ctx context.Context) (*corev1.Namespace, error) {
	namespaces := c.KubeClient.CoreV1().Namespaces()
	namespace, err := namespaces.Get(ctx, c.Options.Namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get namespace %q: %w", c.Options.Namespace, err)
	}

	if namespace.Labels[namespaceOwnerLabel] != "true" {
		return nil, nil
	}

	err = namespaces.Delete(ctx, namespace.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &namespace.UID},
	})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("delete namespace %q: %w", namespace.Name, err)
	}

	return namespace, nil
}

func (c *Client) waitForNamespaceDeletion(ctx context.Context, namespace *corev1.Namespace) error {
	namespaces := c.KubeClient.CoreV1().Namespaces()
	err := wait.PollUntilContextTimeout(ctx, time.Second, c.Options.Timeout, true, func(ctx context.Context) (bool, error) {
		current, err := namespaces.Get(ctx, namespace.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return current.UID != namespace.UID, nil
	})
	if err != nil {
		return fmt.Errorf("wait for namespace %q to be deleted: %w", namespace.Name, err)
	}
	return nil
}

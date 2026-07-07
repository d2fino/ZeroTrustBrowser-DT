// broker/internal/k8s/secret.go
package k8s

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// NewSecretPasswordReader returns a function that reads a single key out of
// a Secret on demand (rather than caching), so a credential rotation is
// picked up on the next call without restarting the broker.
func NewSecretPasswordReader(client kubernetes.Interface, namespace, secretName, key string) func() (string, error) {
	return func() (string, error) {
		secret, err := client.CoreV1().Secrets(namespace).Get(context.Background(), secretName, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		value, ok := secret.Data[key]
		if !ok {
			return "", fmt.Errorf("k8s: secret %q missing key %q", secretName, key)
		}
		return string(value), nil
	}
}

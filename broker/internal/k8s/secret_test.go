// broker/internal/k8s/secret_test.go
package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSecretPasswordReader_ReadsKey(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "neko-credentials", Namespace: "zerotrust-rbi"},
		Data:       map[string][]byte{"user-password": []byte("s3cret")},
	}
	client := fake.NewSimpleClientset(secret)

	reader := NewSecretPasswordReader(client, "zerotrust-rbi", "neko-credentials", "user-password")
	got, err := reader()
	if err != nil {
		t.Fatalf("reader() error = %v", err)
	}
	if got != "s3cret" {
		t.Errorf("password = %q, want s3cret", got)
	}
}

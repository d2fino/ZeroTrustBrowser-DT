// broker/internal/k8s/claimer_test.go
package k8s

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func warmPod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "zerotrust-rbi",
			Labels:    map[string]string{"app": "neko", "pool": "warm"},
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "neko-warm-abc123", UID: "uid-1"},
			},
		},
		Status: corev1.PodStatus{PodIP: "10.0.0.5", Phase: corev1.PodRunning},
	}
}

func TestClaim_FlipsLabelsAndDetachesOwner(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if pod.Labels["pool"] != "claimed" {
		t.Errorf("pool label = %q, want claimed", pod.Labels["pool"])
	}
	if pod.Labels["session"] != "session-abc" {
		t.Errorf("session label = %q, want session-abc", pod.Labels["session"])
	}
	if len(pod.OwnerReferences) != 0 {
		t.Errorf("OwnerReferences = %v, want empty (detached from ReplicaSet)", pod.OwnerReferences)
	}
}

func TestClaim_StampsClaimedAtAnnotation(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if _, ok := pod.Annotations["zerotrust-rbi/claimed-at"]; !ok {
		t.Error("expected zerotrust-rbi/claimed-at annotation to be set")
	}
}

func TestClaim_NoWarmPods(t *testing.T) {
	client := fake.NewSimpleClientset()
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	_, err := claimer.Claim(context.Background(), "session-abc")
	if err != ErrNoWarmPods {
		t.Fatalf("Claim() error = %v, want ErrNoWarmPods", err)
	}
}

func TestClaim_SkipsAlreadyClaimedPod(t *testing.T) {
	claimed := warmPod("neko-warm-1")
	claimed.Labels["pool"] = "claimed"
	claimed.Labels["session"] = "other-session"
	claimed.OwnerReferences = nil

	client := fake.NewSimpleClientset(claimed, warmPod("neko-warm-2"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	pod, err := claimer.Claim(context.Background(), "session-abc")
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if pod.Name != "neko-warm-2" {
		t.Errorf("claimed pod = %q, want neko-warm-2 (the still-warm one)", pod.Name)
	}
}

func TestRelease_DeletesPod(t *testing.T) {
	client := fake.NewSimpleClientset(warmPod("neko-warm-1"))
	claimer := NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")

	if err := claimer.Release(context.Background(), "neko-warm-1"); err != nil {
		t.Fatalf("Release() error = %v", err)
	}

	_, err := client.CoreV1().Pods("zerotrust-rbi").Get(context.Background(), "neko-warm-1", metav1.GetOptions{})
	if err == nil {
		t.Fatal("expected pod to be deleted, but Get() succeeded")
	}
}

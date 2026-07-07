// broker/internal/k8s/claimer.go
package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

var ErrNoWarmPods = errors.New("k8s: no warm pods available to claim")

type PodClaimer struct {
	client            kubernetes.Interface
	namespace         string
	warmLabelSelector string
}

func NewPodClaimer(client kubernetes.Interface, namespace, warmLabelSelector string) *PodClaimer {
	return &PodClaimer{client: client, namespace: namespace, warmLabelSelector: warmLabelSelector}
}

// Claim finds a pod matching WarmLabelSelector, detaches it from its
// ReplicaSet owner (so the warm-pool Deployment replenishes automatically)
// and flips its labels to pool=claimed,session=<id>. On update conflict it
// retries the next candidate pod rather than failing outright.
func (p *PodClaimer) Claim(ctx context.Context, sessionID string) (*corev1.Pod, error) {
	list, err := p.client.CoreV1().Pods(p.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: p.warmLabelSelector,
	})
	if err != nil {
		return nil, err
	}

	for _, candidate := range list.Items {
		pod := candidate.DeepCopy()

		if len(pod.OwnerReferences) > 0 {
			patch := []byte(`[{"op":"remove","path":"/metadata/ownerReferences"}]`)
			updated, err := p.client.CoreV1().Pods(p.namespace).Patch(
				ctx, pod.Name, types.JSONPatchType, patch, metav1.PatchOptions{},
			)
			if err != nil {
				if apierrors.IsConflict(err) {
					continue
				}
				return nil, err
			}
			pod = updated
		}

		labelPatch, err := json.Marshal(map[string]any{
			"metadata": map[string]any{
				"labels": map[string]string{
					"pool":    "claimed",
					"session": sessionID,
				},
				"annotations": map[string]string{
					"zerotrust-rbi/claimed-at": time.Now().UTC().Format(time.RFC3339),
				},
			},
		})
		if err != nil {
			return nil, err
		}

		updated, err := p.client.CoreV1().Pods(p.namespace).Patch(
			ctx, pod.Name, types.StrategicMergePatchType, labelPatch, metav1.PatchOptions{},
		)
		if err != nil {
			if apierrors.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return updated, nil
	}

	return nil, ErrNoWarmPods
}

func (p *PodClaimer) Release(ctx context.Context, podName string) error {
	err := p.client.CoreV1().Pods(p.namespace).Delete(ctx, podName, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

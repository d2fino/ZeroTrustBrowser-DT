// broker/internal/browser/navigator.go
package browser

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/url"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// Navigator drives the isolated browser running inside a claimed pod to a
// target URL. Implementations must not expose CDP outside the pod; the
// remote-debugging port stays bound to 127.0.0.1 inside the container and
// navigation happens via an in-pod exec.
type Navigator interface {
	Navigate(ctx context.Context, podName, targetURL string) error
}

// PodExecNavigator navigates the on-screen chromium in a neko pod by
// exec'ing a localhost curl call against chromium's CDP HTTP endpoint
// (PUT /json/new?<url>) inside the pod's "neko" container. CDP itself is
// never exposed on the pod network -- only the exec subresource is used,
// which is scoped by RBAC to pods/exec.
type PodExecNavigator struct {
	client     kubernetes.Interface
	restConfig *rest.Config
	namespace  string
	cdpPort    int

	// retryAttempts/retryDelay are overridable by tests; zero-value
	// PodExecNavigator (not constructed via NewPodExecNavigator) falls back
	// to sane defaults via getters below.
	retryAttempts int
	retryDelay    time.Duration
}

// NewPodExecNavigator constructs a PodExecNavigator that execs into pods in
// namespace via the given clientset/restConfig, targeting chromium's CDP
// HTTP port cdpPort (bound to 127.0.0.1 inside the container).
func NewPodExecNavigator(client kubernetes.Interface, restConfig *rest.Config, namespace string, cdpPort int) *PodExecNavigator {
	return &PodExecNavigator{
		client:        client,
		restConfig:    restConfig,
		namespace:     namespace,
		cdpPort:       cdpPort,
		retryAttempts: 3,
		retryDelay:    time.Second,
	}
}

// validateTarget is a security control: the broker must never let an
// attacker-supplied target open something other than a normal web page
// (file://, chrome://, javascript:, data: etc) inside the isolated browser.
func validateTarget(target string) error {
	if target == "" {
		return fmt.Errorf("browser: empty target URL")
	}
	u, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("browser: invalid target URL %q: %w", target, err)
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return fmt.Errorf("browser: target URL %q has no host", target)
		}
		return nil
	default:
		return fmt.Errorf("browser: disallowed target scheme %q (only http/https permitted)", u.Scheme)
	}
}

// buildNavigateCommand returns the argv (no shell) for the in-pod curl call
// that opens a new CDP page target at the given URL. The target is
// url.QueryEscape'd so it is carried as a single safe query value -- this
// matters because a target URL can carry its own query string, which would
// otherwise be raw-appended and corrupt (or allow injection into) the
// /json/new query string.
func buildNavigateCommand(cdpPort int, target string) []string {
	escaped := url.QueryEscape(target)
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json/new?%s", cdpPort, escaped)
	return []string{"curl", "-sS", "-fS", "-X", "PUT", endpoint}
}

// Navigate validates the target, then execs the navigate command inside the
// pod's "neko" container, retrying a few times since a freshly-claimed warm
// pod's chromium CDP endpoint may not be ready instantly.
func (n *PodExecNavigator) Navigate(ctx context.Context, podName, targetURL string) error {
	if err := validateTarget(targetURL); err != nil {
		return err
	}

	cmd := buildNavigateCommand(n.cdpPort, targetURL)

	attempts := n.retryAttempts
	if attempts <= 0 {
		attempts = 3
	}
	delay := n.retryDelay
	if delay <= 0 {
		delay = time.Second
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := n.exec(ctx, podName, cmd); err != nil {
			lastErr = err
			log.Printf("browser: navigate attempt %d/%d for pod %s failed: %v", attempt, attempts, podName, err)
			if attempt < attempts {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
			}
			continue
		}
		return nil
	}
	return fmt.Errorf("browser: navigate pod %s to %q failed after %d attempts: %w", podName, targetURL, attempts, lastErr)
}

func (n *PodExecNavigator) exec(ctx context.Context, podName string, cmd []string) error {
	req := n.client.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(podName).
		Namespace(n.namespace).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "neko",
			Command:   cmd,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(n.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("browser: building exec executor: %w", err)
	}

	var stdout, stderr bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		return fmt.Errorf("browser: exec in pod %s failed: %w (stdout=%q stderr=%q)", podName, err, stdout.String(), stderr.String())
	}
	return nil
}

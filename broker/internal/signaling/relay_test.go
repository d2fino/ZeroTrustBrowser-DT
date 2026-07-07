// broker/internal/signaling/relay_test.go
package signaling

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"broker/internal/k8s"
	"broker/internal/session"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// newFakeNeko starts an HTTP server that mimics neko's /api/login and
// /api/ws endpoints closely enough to exercise the relay: login returns a
// token, and the WS handler echoes back whatever it receives prefixed with
// "echo:" so the test can assert bidirectional relay.
func newFakeNeko(t *testing.T) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()

	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "fake-token"})
	})

	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "fake-token" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, append([]byte("echo:"), msg...))
		}
	})

	return httptest.NewServer(mux)
}

func TestRelay_ProxiesMessagesBothWays(t *testing.T) {
	fakeNeko := newFakeNeko(t)
	defer fakeNeko.Close()

	nekoURL, _ := url.Parse(fakeNeko.URL)
	host, portStr, _ := strings.Cut(nekoURL.Host, ":")
	port, _ := strconv.Atoi(portStr)

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "neko-warm-1", Namespace: "zerotrust-rbi",
			Labels: map[string]string{"app": "neko", "pool": "warm"},
		},
		Status: corev1.PodStatus{PodIP: host},
	}
	client := fake.NewSimpleClientset(pod)
	claimer := k8s.NewPodClaimer(client, "zerotrust-rbi", "app=neko,pool=warm")
	mgr := session.NewManager(claimer, 30*time.Minute, nil)

	s, err := mgr.Create(nil, "user-123", "") //nolint:staticcheck // context not needed by fake claimer
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	r := chi.NewRouter()
	r.Get("/ws/signal/{id}", RelayHandler(mgr, port, func() (string, error) { return "irrelevant-password", nil }))
	relayServer := httptest.NewServer(r)
	defer relayServer.Close()

	wsURL := "ws" + strings.TrimPrefix(relayServer.URL, "http") + "/ws/signal/" + s.ID
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("client dial error = %v", err)
	}
	defer clientConn.Close()

	if err := clientConn.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatalf("write error = %v", err)
	}

	clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read error = %v", err)
	}
	if string(msg) != "echo:hello" {
		t.Errorf("relayed message = %q, want echo:hello", string(msg))
	}
}

func TestRelay_UnknownSessionReturns404(t *testing.T) {
	mgr := session.NewManager(nil, 30*time.Minute, nil)
	r := chi.NewRouter()
	r.Get("/ws/signal/{id}", RelayHandler(mgr, 8080, func() (string, error) { return "x", nil }))
	relayServer := httptest.NewServer(r)
	defer relayServer.Close()

	resp, err := http.Get(relayServer.URL + "/ws/signal/does-not-exist")
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

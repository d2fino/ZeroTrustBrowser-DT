// broker/internal/signaling/relay.go
package signaling

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"broker/internal/session"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

var clientUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

const maxRelayMessageBytes = 1 << 20 // 1MiB, generous for SDP/ICE JSON

// RelayHandler proxies WebRTC signaling between an authenticated extension
// client and the neko instance running in the session's claimed pod. The
// broker is the only party with network access to the pod (see
// deploy/base/networkpolicy.yaml), so it must broker every frame.
func RelayHandler(mgr *session.Manager, nekoHTTPPort int, nekoUserPassword func() (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		s, ok := mgr.Get(id)
		if !ok {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}

		password, err := nekoUserPassword()
		if err != nil {
			http.Error(w, "failed to resolve neko credentials", http.StatusInternalServerError)
			return
		}

		token, err := nekoLogin(s.PodIP, nekoHTTPPort, password)
		if err != nil {
			http.Error(w, "failed to authenticate to browser pod", http.StatusBadGateway)
			return
		}

		clientConn, err := clientUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer clientConn.Close()

		podURL := fmt.Sprintf("ws://%s:%d/api/ws?token=%s", s.PodIP, nekoHTTPPort, token)
		podConn, _, err := websocket.DefaultDialer.Dial(podURL, nil)
		if err != nil {
			_ = clientConn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "failed to reach browser pod"))
			return
		}
		defer podConn.Close()

		clientConn.SetReadLimit(maxRelayMessageBytes)
		podConn.SetReadLimit(maxRelayMessageBytes)

		var wg sync.WaitGroup
		wg.Add(2)
		go pump(&wg, clientConn, podConn)
		go pump(&wg, podConn, clientConn)
		wg.Wait()
	}
}

func pump(wg *sync.WaitGroup, from, to *websocket.Conn) {
	defer wg.Done()
	for {
		mt, msg, err := from.ReadMessage()
		if err != nil {
			_ = to.Close()
			return
		}
		if err := to.WriteMessage(mt, msg); err != nil {
			_ = from.Close()
			return
		}
	}
}

func nekoLogin(podIP string, port int, password string) (string, error) {
	body, err := json.Marshal(map[string]string{"password": password})
	if err != nil {
		return "", err
	}

	resp, err := http.Post(
		fmt.Sprintf("http://%s:%d/api/login", podIP, port),
		"application/json",
		bytes.NewReader(body),
	)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("neko login returned status %d", resp.StatusCode)
	}

	var parsed struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	return parsed.Token, nil
}

// broker/cmd/broker/main.go
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"broker/internal/api"
	"broker/internal/auth"
	"broker/internal/browser"
	"broker/internal/config"
	"broker/internal/k8s"
	"broker/internal/session"
	"broker/internal/signaling"

	"github.com/go-chi/chi/v5"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	kubeCfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatalf("k8s: failed to load in-cluster config: %v", err)
	}
	client, err := kubernetes.NewForConfig(kubeCfg)
	if err != nil {
		log.Fatalf("k8s: failed to build clientset: %v", err)
	}

	claimer := k8s.NewPodClaimer(client, cfg.Namespace, cfg.WarmLabelSelector)
	navigator := browser.NewPodExecNavigator(client, kubeCfg, cfg.Namespace, 9223)
	mgr := session.NewManager(claimer, cfg.SessionTTL, navigator)
	authr := auth.NewStubAuthenticator(cfg.JWTSigningKey, 15*time.Minute)
	passwordReader := k8s.NewSecretPasswordReader(client, cfg.Namespace, "neko-credentials", "user-password")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mgr.StartReaper(ctx, 10*time.Second)

	router := chi.NewRouter()
	router.Mount("/", api.NewRouter(mgr, authr, authr))
	router.With(auth.WSMiddleware(authr)).Get(
		"/ws/signal/{id}", signaling.RelayHandler(mgr, cfg.NekoHTTPPort, passwordReader),
	)

	server := &http.Server{Addr: cfg.ListenAddr, Handler: router}

	go func() {
		log.Printf("broker listening on %s", cfg.ListenAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = server.Shutdown(shutdownCtx)
}

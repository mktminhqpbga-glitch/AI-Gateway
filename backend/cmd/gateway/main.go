package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/api"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8317", "Gateway HTTP address")
	core := flag.String("core", "http://127.0.0.1:18317", "Private address of the official CLIProxyAPI")
	state := flag.String("state-config", "", "Config path identifying the directory holding Gateway state and the Muse worker")
	muse := flag.Bool("muse-video", true, "Enable the standalone Muse Video adapter")
	probe := flag.Bool("connection-test", true, "Enable model connection tests")
	flag.Parse()
	if *state == "" {
		log.Fatal("-state-config is required")
	}
	statePath, err := filepath.Abs(*state)
	if err != nil {
		log.Fatal(err)
	}

	gin.SetMode(gin.ReleaseMode)
	gateway, err := api.NewGateway(api.GatewayOptions{
		CoreAddress: *core, CoreKey: os.Getenv("AI_GATEWAY_CORE_KEY"),
		StateConfigPath: statePath, MuseVideo: *muse, ConnectionTest: *probe,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer gateway.Close()

	server := &http.Server{Addr: *listen, Handler: gateway, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverError := make(chan error, 1)
	go func() {
		log.Printf("AI-Gateway listening on %s using official CLIProxyAPI at %s", *listen, *core)
		serverError <- server.ListenAndServe()
	}()
	select {
	case err := <-serverError:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			log.Print(err)
			_ = server.Close()
		}
	}
}

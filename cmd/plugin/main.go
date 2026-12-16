// Command plugin runs the forgejo plugin: it serves the embedded manifest,
// a health check, the embedded UI bundle, the backend API and the MCP endpoint
// from one port. The plugin only observes: the AInsel agents it shows come from
// the groups an admin configured, and nothing it does provisions anything.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	forgejo "github.com/ainsel-project/ainsel-plugin-forgejo"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/manifest"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/mcp"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/server"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/store"
)

// shutdownTimeout bounds the graceful shutdown, so a stuck request cannot hold
// the pod past the point Kubernetes wants it gone.
const shutdownTimeout = 10 * time.Second

// Request timeouts for the server. Without them a connection that opens and
// never finishes its request (Slowloris) holds a goroutine and a fd forever,
// and a plugin has no other client than the hub to negotiate that with.
//
// WriteTimeout is the ceiling on one response, an open SSE stream included, so
// a plugin whose tool call streams for longer raises it (or moves the long
// stream to its own handler) rather than losing the call at 30s.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 60 * time.Second
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("plugin: %v", err)
	}
}

func run() error {
	// The manifest the plugin describes itself with, parsed from the bytes it
	// serves, so the two can never disagree.
	m, err := manifest.Parse(forgejo.ManifestJSON)
	if err != nil {
		return fmt.Errorf("embedded manifest is invalid: %w", err)
	}

	// The manifest is what the hub proxies by and the mounts are what this
	// binary serves; if a rename moved one and not the other, the plugin would
	// start Ready and answer nothing. Refuse to start instead.
	if err := server.CheckManifestRoutes(m); err != nil {
		return fmt.Errorf("manifest paths do not match the routes the server mounts: %w", err)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	// Where the plugin reaches the hub to ask about the caller. In the cluster the
	// chart sets it to the hub's Service; unset — a plugin run on its own — there is
	// no hub to reach, and the work routes say so rather than reporting no work.
	hubURL := os.Getenv("HUB_URL")
	hubTransport := hub.NewTransport(hubURL)
	var hubClient hub.Client
	if c := hub.NewHTTPClient(hubTransport); c != nil {
		hubClient = c
	}

	// The plugin's own store: the event subject cache and the observed AInsel
	// groups, read on every request so a change applies at once, without a
	// restart.
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}
	st, err := store.Open(dataDir)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("store: %v", err)
		}
	}()

	// The work read path the API routes and the MCP tools both serve: the hub to
	// ask, the store's subject cache, the one Forgejo every link is built from,
	// and the observed group names — the store, which an admin edits in the
	// console or over MCP. An empty list is not an error: the plugin observes
	// nothing until groups are set, and the work and live answers come back
	// empty with the reason NoGroupsObservedReason.
	forgejoBaseURL := os.Getenv("FORGEJO_BASE_URL")
	workService := api.NewWorkService(hubClient, st, forgejoBaseURL, st)
	observeService := api.NewObserveService(hubClient, st, st)
	combinedAPI := api.NewAPI(workService, observeService)

	srv := &http.Server{
		Addr:              ":" + port,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		Handler: server.New(server.Config{
			ManifestJSON: forgejo.ManifestJSON,
			UI:           forgejo.UI(),
			MCP:          mcp.NewHandler(m.Version, workService, observeService),
			Version:      m.Version,
			API:          combinedAPI,
		}),
	}

	serveErr := make(chan error, 1)
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	go func() {
		log.Printf("plugin %s listening on %s", m.ID, srv.Addr)
		// ErrServerClosed is the expected result of Shutdown, not a failure.
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		log.Printf("signal received, shutting down (up to %s for in-flight requests)", shutdownTimeout)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

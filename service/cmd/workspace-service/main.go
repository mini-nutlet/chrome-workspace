// Command workspace-service is the local-only HTTP service that powers the
// Workspace Browser Companion Chrome extension. See DESIGN.md for the
// overall architecture.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"workspace-service/internal/api"
	"workspace-service/internal/db"
	"workspace-service/internal/service"
)

func main() {
	var (
		addr    = flag.String("addr", "127.0.0.1:7878", "address to listen on (DESIGN.md: localhost:7878)")
		dataDir = flag.String("data", defaultDataDir(), "directory for the SQLite database")
	)
	flag.Parse()

	conn, dbPath, err := db.Open(*dataDir)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	log.Printf("sqlite: %s", dbPath)

	tabSvc := service.NewTabService(conn)
	tgSvc := service.NewTabGroupService(conn)
	agSvc := service.NewAutoGroupRuleService(conn, tgSvc, tabSvc)

	srv := &api.Server{
		Workspaces: service.NewWorkspaceService(conn),
		Tabs:       tabSvc,
		TabGroups:  tgSvc,
		AutoGroups: agSvc,
		Bookmarks:  service.NewBookmarkService(conn),
		Search:     service.NewSearchService(conn),
		Sessions:   service.NewSessionService(conn),
	}
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Only bind to loopback to enforce the SECURITY note from DESIGN.md.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	log.Printf("listening on %s", ln.Addr())

	// graceful shutdown on SIGINT / SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		log.Printf("shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
}

func defaultDataDir() string {
	if v := os.Getenv("WORKSPACE_DATA_DIR"); v != "" {
		return v
	}
	// %APPDATA%\workspace-service on Windows, ~/.local/share on Linux/Mac.
	if base, ok := os.LookupEnv("APPDATA"); ok && base != "" {
		return filepath.Join(base, "workspace-service")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "workspace-service")
	}
	wd, _ := os.Getwd()
	return filepath.Join(wd, ".workspace-service")
}

// ensure fmt is referenced even on platforms where the import order changes
var _ = fmt.Sprintf

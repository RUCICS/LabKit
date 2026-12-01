package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	oauthcfg "labkit.local/apps/api/internal/config"
	httpapi "labkit.local/apps/api/internal/http"
	adminsvc "labkit.local/apps/api/internal/service/admin"
	authsvc "labkit.local/apps/api/internal/service/auth"
	authproviders "labkit.local/apps/api/internal/service/auth/providers"
	"labkit.local/apps/api/internal/service/browsersession"
	gradesvc "labkit.local/apps/api/internal/service/grade"
	labsvc "labkit.local/apps/api/internal/service/labs"
	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
	personalsvc "labkit.local/apps/api/internal/service/personal"
	queuesvc "labkit.local/apps/api/internal/service/queue"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	websession "labkit.local/apps/api/internal/service/websession"
	"labkit.local/apps/api/internal/storage"
	db "labkit.local/packages/go/db"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	addr := os.Getenv("LABKIT_API_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	adminToken := os.Getenv("LABKIT_ADMIN_TOKEN")
	if adminToken == "" {
		log.Fatal("LABKIT_ADMIN_TOKEN is required")
	}
	artifactRoot := os.Getenv("LABKIT_ARTIFACT_ROOT")
	if artifactRoot == "" {
		artifactRoot = "artifacts"
	}
	// Optional: without them, manifests may not declare materials and the
	// CLI install endpoints report that no build is published.
	var materialStore, cliStore *storage.FileStore
	if root := os.Getenv("LABKIT_MATERIALS_ROOT"); root != "" {
		materialStore = storage.NewFileStore(root)
	}
	if root := os.Getenv("LABKIT_CLI_ROOT"); root != "" {
		cliStore = storage.NewFileStore(root)
	}

	poolConfig, err := db.ResolvePoolConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(context.Background()); err != nil {
		log.Fatal(err)
	}

	oauthConfig, err := oauthcfg.ResolveOAuthConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	quotaLocation, err := oauthcfg.ResolveQuotaLocationFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	authProvider, err := authproviders.New(oauthConfig)
	if err != nil {
		log.Fatal(err)
	}
	devMode := strings.EqualFold(strings.TrimSpace(os.Getenv("LABKIT_DEV_MODE")), "true")
	leaderboardService := boardsvc.NewService(boardsvc.NewRepository(pool))
	leaderboardService.SetQuotaLocation(quotaLocation)
	slots, err := workerSlots()
	if err != nil {
		log.Fatal(err)
	}
	queueService := queuesvc.NewService(queuesvc.NewRepository(pool), slots)
	personalService := personalsvc.NewService(personalsvc.NewRepository(pool))
	personalService.SetQuotaLocation(quotaLocation)
	personalService.SetQueue(queueService)
	submissionsService := submissionsvc.NewService(submissionsvc.NewRepository(pool), storage.NewLocalArtifactStore(artifactRoot))
	submissionsService.SetQuotaLocation(quotaLocation)

	labsService := labsvc.NewService(labsvc.NewRepository(pool))
	if materialStore != nil {
		labsService.SetMaterials(materialStore)
	}

	server := &http.Server{
		Addr: addr,
		Handler: httpapi.NewRouter(
			httpapi.WithAuthService(authsvc.NewServiceWithProvider(authsvc.NewRepository(pool), authProvider, oauthConfig)),
			httpapi.WithLabsService(labsService),
			httpapi.WithAdminService(adminsvc.NewService(adminsvc.NewRepository(pool))),
			httpapi.WithGradeService(gradesvc.NewService(gradesvc.NewRepository(pool))),
			httpapi.WithLeaderboardService(leaderboardService),
			httpapi.WithPersonalService(personalService),
			httpapi.WithQueueService(queueService),
			httpapi.WithWebSessionService(websession.NewPersistentService(websession.NewRepository(pool))),
			httpapi.WithBrowserSessions(browsersession.NewService(browsersession.NewRepository(pool))),
			httpapi.WithSubmissionsService(submissionsService),
			httpapi.WithAdminToken(adminToken),
			httpapi.WithDevMode(devMode),
			httpapi.WithMaterialStore(materialStore),
			httpapi.WithCLIStore(cliStore),
		),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}

	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// workerSlots reads LABKIT_WORKER_SLOTS, how many evaluations the worker
// runs at once (unset: one), which queue wait estimates depend on.
func workerSlots() (int, error) {
	raw := strings.TrimSpace(os.Getenv("LABKIT_WORKER_SLOTS"))
	if raw == "" {
		return 1, nil
	}
	slots, err := strconv.Atoi(raw)
	if err != nil || slots < 1 {
		return 0, fmt.Errorf("invalid LABKIT_WORKER_SLOTS: %q", raw)
	}
	return slots, nil
}

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"

	"labkit.local/apps/api/internal/http/middleware"
	authsvc "labkit.local/apps/api/internal/service/auth"
	queuesvc "labkit.local/apps/api/internal/service/queue"
	websession "labkit.local/apps/api/internal/service/websession"
	"labkit.local/apps/api/internal/storage"
)

type Router struct {
	handler http.Handler
}

type RouterOption func(*routerConfig)

type routerConfig struct {
	authService        *authsvc.Service
	labsService        LabsService
	leaderboardService LeaderboardService
	submissionsService SubmissionsService
	personalService    PersonalService
	adminService       AdminService
	gradeService       GradeService
	adminToken         string
	devMode            bool
	webSessionService  *websession.Service
	browserSessions    BrowserSessions
	materialStore      *storage.FileStore
	cliStore           *storage.FileStore
	queueService       *queuesvc.Service
}

// WithQueueService enables the queue summary endpoint.
func WithQueueService(service *queuesvc.Service) RouterOption {
	return func(cfg *routerConfig) {
		cfg.queueService = service
	}
}

// WithMaterialStore enables lab material downloads and uploads.
func WithMaterialStore(store *storage.FileStore) RouterOption {
	return func(cfg *routerConfig) {
		cfg.materialStore = store
	}
}

// WithCLIStore enables serving CLI builds to the install scripts.
func WithCLIStore(store *storage.FileStore) RouterOption {
	return func(cfg *routerConfig) {
		cfg.cliStore = store
	}
}

func WithAuthService(service *authsvc.Service) RouterOption {
	return func(cfg *routerConfig) {
		cfg.authService = service
	}
}

func WithLabsService(service LabsService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.labsService = service
	}
}

func WithAdminToken(token string) RouterOption {
	return func(cfg *routerConfig) {
		cfg.adminToken = token
	}
}

func WithSubmissionsService(service SubmissionsService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.submissionsService = service
	}
}

func WithLeaderboardService(service LeaderboardService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.leaderboardService = service
	}
}

func WithPersonalService(service PersonalService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.personalService = service
	}
}

func WithAdminService(service AdminService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.adminService = service
	}
}

func WithGradeService(service GradeService) RouterOption {
	return func(cfg *routerConfig) {
		cfg.gradeService = service
	}
}

func WithWebSessionService(service *websession.Service) RouterOption {
	return func(cfg *routerConfig) {
		cfg.webSessionService = service
	}
}

func WithBrowserSessions(sessions BrowserSessions) RouterOption {
	return func(cfg *routerConfig) {
		cfg.browserSessions = sessions
	}
}

func WithDevMode(enabled bool) RouterOption {
	return func(cfg *routerConfig) {
		cfg.devMode = enabled
	}
}

func NewRouter(options ...RouterOption) *Router {
	cfg := routerConfig{}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}

	mux := http.NewServeMux()
	authHandler := &AuthHandler{Service: cfg.authService}
	webLoginHandler := &WebLoginHandler{Service: cfg.authService, Sessions: cfg.browserSessions, BrowserSessionSecure: !cfg.devMode}
	verifyHandler := &DeviceVerifyHandler{Service: cfg.authService, Sessions: cfg.browserSessions, BrowserSessionSecure: !cfg.devMode, WebLogin: webLoginHandler}
	devDeviceHandler := &DevDeviceHandler{Service: cfg.authService}
	labsHandler := &LabsHandler{Service: cfg.labsService, Board: cfg.leaderboardService, Personal: cfg.personalService}
	leaderboardHandler := &LeaderboardHandler{Service: cfg.leaderboardService, Personal: cfg.personalService}
	submissionsHandler := &SubmissionsHandler{Service: cfg.submissionsService, Personal: cfg.personalService}
	historyHandler := &HistoryHandler{Service: cfg.personalService}
	profileHandler := &ProfileHandler{Service: cfg.personalService}
	keysHandler := &KeysHandler{Service: cfg.personalService}
	adminHandler := &AdminHandler{Service: cfg.adminService}
	gradeHandler := &GradeHandler{Service: cfg.gradeService, Personal: cfg.personalService}
	webSessionService := cfg.webSessionService
	if webSessionService == nil {
		webSessionService = websession.NewService()
	}
	webSessionHandler := &WebSessionHandler{
		Personal:             cfg.personalService,
		Service:              webSessionService,
		Sessions:             cfg.browserSessions,
		BrowserSessionSecure: !cfg.devMode,
	}
	adminGuard := adminAuthMiddleware(cfg.adminToken)

	mux.Handle("GET /healthz", &HealthHandler{})

	registerAuthRoutes(mux, authHandler, verifyHandler, webSessionHandler, webLoginHandler)
	if cfg.devMode {
		registerDevRoutes(mux, devDeviceHandler)
	}

	registerAPIRoutes(mux, labsHandler, leaderboardHandler, submissionsHandler, historyHandler, profileHandler, keysHandler, adminHandler, gradeHandler, adminGuard)
	registerMaterialRoutes(mux, &MaterialsHandler{Labs: cfg.labsService, Store: cfg.materialStore}, adminGuard)
	registerCLIRoutes(mux, &CLIHandler{Store: cfg.cliStore}, adminGuard)
	mux.HandleFunc("GET /api/queue", (&QueueHandler{Service: cfg.queueService}).GetQueue)

	// Old CLI builds call the removed versioned prefixes. Tell them to
	// upgrade instead of answering 404.
	mux.HandleFunc("/api/v1/", outdatedClient)
	mux.HandleFunc("/api/v2/", outdatedClient)

	return &Router{
		handler: middleware.RequestIDMiddleware(browserSessionMiddleware(cfg.browserSessions, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			handler, pattern := mux.Handler(req)
			if pattern != "" {
				mux.ServeHTTP(w, req)
				return
			}

			if pattern == "" {
				rr := httptest.NewRecorder()
				handler.ServeHTTP(rr, req)

				if rr.Code == http.StatusMethodNotAllowed {
					if allow := rr.Header().Get("Allow"); allow != "" {
						w.Header().Set("Allow", allow)
					}
					middleware.WriteError(w, req, http.StatusMethodNotAllowed, "method_not_allowed", http.StatusText(http.StatusMethodNotAllowed))
					return
				}

				if rr.Code == http.StatusNotFound {
					middleware.WriteError(w, req, http.StatusNotFound, "not_found", http.StatusText(http.StatusNotFound))
					return
				}

				copyHeaders(w.Header(), rr.Header())
				w.WriteHeader(rr.Code)
				_, _ = w.Write(rr.Body.Bytes())
				return
			}
		}))),
	}
}

func registerAuthRoutes(
	mux *http.ServeMux,
	authHandler *AuthHandler,
	verifyHandler *DeviceVerifyHandler,
	webSessionHandler *WebSessionHandler,
	webLoginHandler *WebLoginHandler,
) {
	mux.HandleFunc("POST /api/device/authorize", authHandler.CreateDeviceAuthorizationRequest)
	mux.HandleFunc("POST /api/device/poll", authHandler.PollDeviceAuthorizationRequest)
	mux.Handle("GET /api/device/verify", verifyHandler)
	// Login start lives under /api so it is always proxied to the API (vite,
	// Caddy, nginx all route /api/* there); /auth/* is otherwise SPA territory.
	mux.HandleFunc("GET /api/auth/login", webLoginHandler.Start)
	mux.HandleFunc("POST /api/web/session-ticket", webSessionHandler.CreateSessionTicket)
	mux.HandleFunc("GET /auth/session", webSessionHandler.ServeSessionShell)
	mux.HandleFunc("POST /auth/session/exchange", webSessionHandler.ExchangeSessionTicket)
}

func registerDevRoutes(mux *http.ServeMux, devDeviceHandler *DevDeviceHandler) {
	mux.HandleFunc("POST /api/dev/device/bind", devDeviceHandler.BindDevice)
}

func registerAPIRoutes(
	mux *http.ServeMux,
	labsHandler *LabsHandler,
	leaderboardHandler *LeaderboardHandler,
	submissionsHandler *SubmissionsHandler,
	historyHandler *HistoryHandler,
	profileHandler *ProfileHandler,
	keysHandler *KeysHandler,
	adminHandler *AdminHandler,
	gradeHandler *GradeHandler,
	adminGuard func(http.Handler) http.Handler,
) {
	const problem = "/api/labs/{labID}/problems/{problemID}"
	mux.HandleFunc("GET /api/labs", labsHandler.ListLabs)
	mux.HandleFunc("GET /api/labs/{labID}", labsHandler.GetLab)
	mux.HandleFunc("GET /api/labs/{labID}/grade", gradeHandler.GetMyGrade)
	mux.HandleFunc("GET /api/grades", gradeHandler.ListMyGrades)
	mux.HandleFunc("GET "+problem+"/board", leaderboardHandler.GetBoard)
	mux.HandleFunc("GET "+problem+"/submit/precheck", submissionsHandler.GetSubmitPrecheck)
	mux.HandleFunc("POST "+problem+"/submit", submissionsHandler.CreateSubmission)
	mux.HandleFunc("GET "+problem+"/history", historyHandler.ListHistory)
	mux.HandleFunc("GET "+problem+"/submissions/{submissionID}", historyHandler.GetSubmissionDetail)
	mux.HandleFunc("PUT "+problem+"/track", profileHandler.UpdateTrack)
	mux.HandleFunc("GET /api/profile", profileHandler.GetProfile)
	mux.HandleFunc("PUT /api/profile", profileHandler.UpdateProfile)
	mux.HandleFunc("GET /api/keys", keysHandler.ListKeys)
	mux.HandleFunc("DELETE /api/keys/{keyID}", keysHandler.RevokeKey)

	admin := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, adminGuard(handler))
	}
	const adminProblem = "/api/admin/labs/{labID}/problems/{problemID}"
	admin("GET /api/admin/labs", labsHandler.ListAllLabs)
	admin("POST /api/admin/labs", labsHandler.RegisterLab)
	admin("GET /api/admin/labs/{labID}", labsHandler.GetLabManifest)
	admin("PUT /api/admin/labs/{labID}", labsHandler.UpdateLab)
	admin("GET /api/admin/labs/{labID}/grades/status", gradeHandler.GradeStatus)
	admin("DELETE /api/admin/labs/{labID}/grades", gradeHandler.DeleteGrades)
	admin("POST /api/admin/labs/{labID}/grades/import", gradeHandler.ImportGrades)
	admin("POST /api/admin/labs/{labID}/grades/publish", gradeHandler.PublishGrades)
	admin("GET "+adminProblem+"/ranking.csv", adminHandler.ExportRanking)
	admin("POST "+adminProblem+"/reeval", adminHandler.Reevaluate)
	admin("GET "+adminProblem+"/queue", adminHandler.GetQueueStatus)
	admin("POST "+adminProblem+"/quota/reset", adminHandler.ResetQuota)
	admin("POST "+adminProblem+"/quota/bonus", adminHandler.AdjustBonusQuota)
	admin("POST "+adminProblem+"/quota/bonus/reset", adminHandler.ResetBonusQuota)
}

// registerMaterialRoutes serves lab materials and takes uploads from staff.
func registerMaterialRoutes(mux *http.ServeMux, materials *MaterialsHandler, adminGuard func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /api/labs/{labID}/materials/{name}", materials.Download)
	mux.Handle("PUT /api/admin/labs/{labID}/materials/{name}", adminGuard(http.HandlerFunc(materials.Upload)))
}

// registerCLIRoutes serves the CLI install scripts and the builds they
// download. They sit under /api/ so every proxy in front of the API (Caddy,
// nginx, the Vite dev server) already routes them.
func registerCLIRoutes(mux *http.ServeMux, cli *CLIHandler, adminGuard func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /api/cli/install.sh", cli.InstallScript)
	mux.HandleFunc("GET /api/cli/install.ps1", cli.InstallScript)
	mux.HandleFunc("GET /api/cli/latest", cli.Latest)
	mux.HandleFunc("GET /api/cli/dist/{version}/{name}", cli.Dist)
	mux.Handle("PUT /api/admin/cli/dist/{version}/{name}", adminGuard(http.HandlerFunc(cli.UploadDist)))
	mux.Handle("PUT /api/admin/cli/latest", adminGuard(http.HandlerFunc(cli.SetLatest)))
}

func outdatedClient(w http.ResponseWriter, r *http.Request) {
	middleware.WriteError(w, r, http.StatusGone, "client_outdated", "CLI 版本过旧，请运行 labkit update")
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r == nil || r.handler == nil {
		http.NotFound(w, req)
		return
	}
	r.handler.ServeHTTP(w, req)
}

func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func adminAuthMiddleware(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if next == nil {
				middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
				return
			}
			if strings.TrimSpace(token) == "" {
				middleware.WriteError(w, r, http.StatusUnauthorized, "unauthorized", http.StatusText(http.StatusUnauthorized))
				return
			}
			scheme, credential, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") || credential != token {
				middleware.WriteError(w, r, http.StatusUnauthorized, "unauthorized", http.StatusText(http.StatusUnauthorized))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

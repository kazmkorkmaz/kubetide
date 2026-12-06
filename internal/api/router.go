package api

import (
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/kubetide/kubetide/internal/api/handlers"
	"github.com/kubetide/kubetide/internal/audit"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/batch"
	"github.com/kubetide/kubetide/internal/config"
	"github.com/kubetide/kubetide/internal/coord"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/releases"
	"github.com/kubetide/kubetide/internal/settings"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/tunnel"
	"github.com/kubetide/kubetide/internal/upgrade"
)

// Deps is everything the API serves.
type Deps struct {
	Config      *config.Config
	Store       *store.Store
	K8s         *k8s.Manager
	Inventory   *inventory.Service
	Engine      *upgrade.Engine
	Broadcaster *upgrade.Broadcaster
	Batches     *batch.Runner
	Hub         *tunnel.Hub
	Coord       *coord.Coordinator
	Settings    *settings.Service
	Releases    *releases.Service
	Notify      *notify.Service
	Audit       *audit.Recorder
	LDAP        *auth.LDAP // nil = disabled
	OIDC        *auth.OIDC // nil = disabled
}

func NewRouter(d Deps) http.Handler {
	cfg, s, inv := d.Config, d.Store, d.Inventory
	r := chi.NewRouter()

	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:5173", "http://localhost:8080"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
	}))
	r.Use(securityHeaders)

	authH := handlers.NewAuthHandler(cfg, d.LDAP, d.OIDC, d.Audit)
	clusterH := handlers.NewClusterHandler(s, d.K8s, inv, d.Hub, handlers.AgentConfig{PublicURL: cfg.PublicURL, Image: cfg.AgentImage})
	upgradeH := handlers.NewUpgradeHandler(s, d.K8s, inv, d.Engine)
	wsH := handlers.NewWSHandler(s, d.Broadcaster)
	versionH := handlers.NewVersionHandler()
	plannerH := handlers.NewPlannerHandler()
	bundleH := handlers.NewBundleHandler()
	registryH := handlers.NewRegistryHandler(s)
	batchH := handlers.NewBatchHandler(s, inv, d.Batches)
	settingsH := handlers.NewSettingsHandler(d.Settings, d.Releases)
	auditH := handlers.NewAuditHandler(s)
	notifyH := handlers.NewNotificationHandler(s, d.Notify)
	intelH := handlers.NewIntelHandler(s, inv)

	// ── public ──
	r.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	r.Get("/api/auth/providers", authH.Providers)
	r.Post("/api/auth/login", authH.Login)
	r.Get("/api/auth/oidc/login", authH.OIDCLogin)
	r.Get("/api/auth/oidc/callback", authH.OIDCCallback)

	// agents in clusters dial in here (authenticated by their cluster token)
	r.Get("/api/agent/connect", d.Hub.Connect)
	// replica-to-replica forwarding of agent requests (authenticated by the internal secret;
	// not routed by the frontend proxy)
	r.HandleFunc("/internal/agent/*", d.Hub.ServeInternal)

	// ── signed in ──
	// authentication → audit (records refused attempts too) → admin check for changes
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(cfg.JWTSecret))
		r.Use(d.Audit.Middleware)
		r.Use(auth.RequireAdminForChanges)

		r.Get("/api/auth/me", authH.Me)

		// clusters
		r.Get("/api/clusters", clusterH.List)
		r.Post("/api/clusters", clusterH.Create)
		r.Get("/api/clusters/{id}", clusterH.Get)
		r.Put("/api/clusters/{id}", clusterH.Update)
		r.Delete("/api/clusters/{id}", clusterH.Delete)
		r.Get("/api/clusters/{id}/info", clusterH.GetInfo)
		r.Get("/api/clusters/{id}/preflight", upgradeH.RunPreflight)
		r.Get("/api/clusters/{id}/versions", clusterH.GetVersions)
		r.Get("/api/clusters/{id}/mirrors", clusterH.GetMirrors)
		r.Get("/api/clusters/{id}/workloads", clusterH.GetWorkloads)
		r.Get("/api/clusters/{id}/intelligence", intelH.Report)
		r.Post("/api/clusters/{id}/agent/token", clusterH.RotateAgentToken)

		// distro version info
		r.Get("/api/versions", versionH.GetAll)
		r.Get("/api/versions/{distro}", versionH.Get)
		r.Get("/api/versions/{distro}/releases", versionH.ListReleases)

		// upgrades
		r.Get("/api/upgrades", upgradeH.List)
		r.Post("/api/upgrades", upgradeH.Create)
		r.Get("/api/upgrades/options", upgradeH.OptionDefaults)
		r.Post("/api/upgrades/options/preview", upgradeH.PreviewManifests)
		r.Get("/api/upgrades/{id}/manifests", upgradeH.Manifests)
		r.Get("/api/upgrades/{id}", upgradeH.Get)
		r.Post("/api/upgrades/{id}/approve", upgradeH.Approve)
		r.Post("/api/upgrades/{id}/cancel", upgradeH.Cancel)
		r.Post("/api/upgrades/{id}/rollback", upgradeH.Rollback)
		r.Get("/api/upgrades/{id}/logs", upgradeH.GetLogs)

		// multi-cluster batch upgrades (waves)
		r.Get("/api/batches", batchH.List)
		r.Post("/api/batches", batchH.Create)
		r.Get("/api/batches/suggest", batchH.Suggest)
		r.Get("/api/batches/{id}", batchH.Get)
		r.Post("/api/batches/{id}/approve", batchH.Approve)
		r.Post("/api/batches/{id}/continue", batchH.Continue)
		r.Post("/api/batches/{id}/cancel", batchH.Cancel)

		// upgrade intelligence
		r.Get("/api/intelligence", intelH.Report)

		// websocket (token via query param)
		r.Get("/ws/upgrades/{id}/logs", wsH.StreamLogs)

		r.Get("/api/plan", plannerH.Calculate)
		r.Get("/api/bundle", bundleH.Generate)

		// registries
		r.Get("/api/registries", registryH.List)
		r.Post("/api/registries", registryH.Create)
		r.Delete("/api/registries/{id}", registryH.Delete)
		r.Get("/api/registries/{id}/check", registryH.Check)

		r.Get("/api/notifications/events", notifyH.EventTypes)
		r.Get("/api/settings/releases", settingsH.Releases)

		// ── admin only, also for reading: secrets, the audit trail, deployment internals ──
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAdmin)
			r.Get("/api/settings", settingsH.Get)
			r.Put("/api/settings", settingsH.Put)
			r.Post("/api/settings/releases/check", settingsH.CheckReleases)

			r.Get("/api/audit", auditH.List)

			r.Get("/api/notifications/channels", notifyH.List)
			r.Post("/api/notifications/channels", notifyH.Save)
			r.Put("/api/notifications/channels/{id}", notifyH.Save)
			r.Delete("/api/notifications/channels/{id}", notifyH.Delete)
			r.Post("/api/notifications/channels/{id}/test", notifyH.Test)

			r.Get("/api/system", func(w http.ResponseWriter, _ *http.Request) {
				replicas, _ := s.LiveReplicas(30 * time.Second)
				ic := inv.Config()
				db := "sqlite"
				if s.IsPostgres() {
					db = "postgres"
				}
				handlers.WriteJSON(w, map[string]interface{}{
					"replica_id": d.Coord.ID, "replicas": replicas, "database": db,
					"shared_cache": inv.SharedCache(), "sharded": d.Coord.Shard,
					"inventory": map[string]interface{}{
						"interval_seconds": ic.Interval.Seconds(), "stats_interval_seconds": ic.StatsInterval.Seconds(),
						"workers": ic.Workers, "max_backoff_seconds": ic.MaxBackoff.Seconds(),
					},
					"max_concurrent_upgrades": d.Engine.MaxConcurrent,
					"auth":                    map[string]bool{"local": cfg.LocalAuth, "ldap": d.LDAP != nil, "oidc": d.OIDC != nil},
				})
			})
		})
	})

	// Serve frontend SPA (only if dist exists - production mode)
	if _, err := os.Stat("dist"); err == nil {
		fs := http.FileServer(http.Dir("dist"))
		r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
			if _, err := os.Stat("dist" + r.URL.Path); os.IsNotExist(err) {
				http.ServeFile(w, r, "dist/index.html")
				return
			}
			fs.ServeHTTP(w, r)
		})
	}

	return r
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

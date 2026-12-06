package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kubetide/kubetide/internal/api"
	"github.com/kubetide/kubetide/internal/audit"
	"github.com/kubetide/kubetide/internal/auth"
	"github.com/kubetide/kubetide/internal/batch"
	"github.com/kubetide/kubetide/internal/config"
	"github.com/kubetide/kubetide/internal/coord"
	"github.com/kubetide/kubetide/internal/inventory"
	"github.com/kubetide/kubetide/internal/k8s"
	"github.com/kubetide/kubetide/internal/notify"
	"github.com/kubetide/kubetide/internal/releases"
	"github.com/kubetide/kubetide/internal/seed"
	"github.com/kubetide/kubetide/internal/settings"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/tunnel"
	"github.com/kubetide/kubetide/internal/upgrade"
)

func main() {
	cfg := config.Load()

	db, err := store.New(cfg.DatabaseURL)
	if err != nil {
		log.Fatal("failed to init db:", err)
	}
	// one replica at a time runs the one-off start-up work (migration, demo data), so replicas
	// starting together do not both copy or seed
	startupID, _ := os.Hostname()
	for !db.TryLease("startup", startupID, 5*time.Minute) {
		time.Sleep(time.Second)
	}
	if db.IsPostgres() {
		log.Printf("database: PostgreSQL")
		migrateFromSQLite(db, cfg.MigrateFromSQLite)
	} else {
		log.Printf("database: SQLite %s (single replica only — set DATABASE_URL=postgres://… to run several)", cfg.DatabaseURL)
	}
	// seed demo data if DB is empty
	if cfg.SeedDemoData {
		if err := seed.Run(db); err != nil {
			log.Printf("warn: seed failed: %v", err)
		}
	}
	db.ReleaseLease("startup", startupID)

	var cache inventory.Cache = inventory.NewMemoryCache()
	if cfg.CacheURL != "" {
		rc, err := inventory.NewRedisCache(cfg.CacheURL)
		if err != nil {
			log.Fatalf("inventory cache: %v", err)
		}
		cache = rc
		log.Printf("inventory cache: shared (%s)", cfg.CacheURL)
	}

	// with a shared cache each cluster is refreshed by one replica only
	co := coord.New(db, cfg.Port, cache.Shared())
	log.Printf("replica %s (%s)", co.ID, co.Addr)

	// admin-editable settings (proxy, release checks, audit retention), shared by replicas
	set := settings.New(db)
	set.OnChange(settings.ApplyProxy)

	ldapProvider, oidcProvider := authProviders(cfg)

	k8sMgr := k8s.NewManager()
	hub := tunnel.NewHub(db, co.ID, cfg.InternalSecret, co.ReplicaAddr)

	clients := &clientSync{mgr: k8sMgr, hub: hub, seen: map[string]time.Time{}}
	clients.sync(db, true)

	inv := inventory.New(db, k8sMgr, cache, inventory.Config{
		Interval:      cfg.InventoryInterval,
		StatsInterval: cfg.InventoryStatsInterval,
		Workers:       cfg.InventoryWorkers,
	}, co.ID)
	inv.Owns = func(c store.Cluster) bool {
		if c.Mode == "agent" {
			if hub.HasLocal(c.ID) {
				return true // cheapest path: the tunnel is here
			}
			if hub.Status(c.ID) != nil {
				return false // the replica holding the tunnel refreshes it
			}
		}
		return co.Owns(c.ID)
	}
	hub.OnConnect = func(clusterID string) { _, _ = inv.Fresh(context.Background(), clusterID) }

	notifier := notify.New(db, func() string { return cfg.PublicURL })
	inv.Events = notifier
	auditRec := audit.New(db)
	rel := releases.New(db, set, func() bool { return co.Leader("release-check", 2*time.Minute) })

	broadcaster := upgrade.NewBroadcaster()
	engine := upgrade.NewEngine(db, k8sMgr, broadcaster)
	engine.ReplicaID = co.ID
	engine.MaxConcurrent = cfg.MaxConcurrentUpgrades
	engine.Events = notifier
	// re-read the cluster as soon as an upgrade stops, so pages show the new version
	engine.OnJobDone = func(clusterID string) { _, _ = inv.Fresh(context.Background(), clusterID) }

	batchRunner := batch.NewRunner(db, inv, engine)
	// one replica drives batch waves at a time; the lease moves if it dies
	batchRunner.Leader = func() bool { return co.Leader("batch-runner", 20*time.Second) }
	batchRunner.Events = notifier

	router := api.NewRouter(api.Deps{
		Config: cfg, Store: db, K8s: k8sMgr, Inventory: inv, Engine: engine, Broadcaster: broadcaster,
		Batches: batchRunner, Hub: hub, Coord: co, Settings: set, Releases: rel, Notify: notifier,
		Audit: auditRec, LDAP: ldapProvider, OIDC: oidcProvider,
	})

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 0, // 0 for WebSocket streaming
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go co.Run(ctx)
	go hub.Run(ctx)
	go clients.run(ctx, db)
	go inv.Run(ctx)
	go engine.Run(ctx)
	go batchRunner.Run(ctx)
	go set.Run(ctx)
	go rel.Run(ctx)
	go notifier.Run(ctx)
	go auditRec.Prune(ctx, func() int { return set.Get().Audit.RetentionDays }, func() bool { return co.Leader("audit-prune", 10*time.Minute) })

	go func() {
		log.Printf("kubetide starting on http://localhost:%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("server error:", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("shutting down...")
	cancel()
	db.ReleaseLease("batch-runner", co.ID)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
	_ = db.DeleteReplica(co.ID)
	log.Println("done")
}

// authProviders sets up the enabled directory / SSO logins. A misconfigured provider stops
// the start: silently falling back to local logins would hide the mistake.
func authProviders(cfg *config.Config) (*auth.LDAP, *auth.OIDC) {
	var (
		l *auth.LDAP
		o *auth.OIDC
	)
	if cfg.LDAP.Enabled {
		p, err := auth.NewLDAP(cfg.LDAP)
		if err != nil {
			log.Fatalf("LDAP: %v", err)
		}
		l = p
		log.Printf("auth: LDAP enabled (%s)", cfg.LDAP.URL)
	}
	if cfg.OIDC.Enabled {
		p, err := auth.NewOIDC(cfg.OIDC, cfg.JWTSecret)
		if err != nil {
			log.Fatalf("OIDC: %v", err)
		}
		o = p
		log.Printf("auth: OIDC enabled (%s)", cfg.OIDC.Issuer)
	}
	if !cfg.LocalAuth && l == nil && o == nil {
		log.Fatal("auth: every login method is disabled — enable LOCAL_AUTH_ENABLED, LDAP or OIDC")
	}
	if cfg.LocalAuth && cfg.AdminPass == "admin" {
		log.Printf("WARNING: the local admin password is the default — set ADMIN_PASS (or LOCAL_AUTH_ENABLED=false with LDAP/OIDC)")
	}
	if cfg.JWTSecret == "change-me-in-production" {
		log.Printf("WARNING: JWT_SECRET is the default — anyone could forge sessions; set a long random value")
	}
	return l, o
}

// migrateFromSQLite copies an existing SQLite database into an empty PostgreSQL database once.
func migrateFromSQLite(db *store.Store, path string) {
	if path == "" || !db.Empty() {
		return
	}
	if _, err := os.Stat(path); err != nil {
		log.Printf("migrate: %s not found, starting with an empty database", path)
		return
	}
	src, err := store.New(path)
	if err != nil {
		log.Printf("migrate: open %s: %v", path, err)
		return
	}
	counts, err := db.CopyFrom(src)
	if err != nil {
		// another replica may have copied at the same moment
		log.Printf("migrate: copy from %s: %v", path, err)
		return
	}
	log.Printf("migrate: copied SQLite %s into PostgreSQL: %v", path, counts)
}

// clientSync keeps this replica's API clients in step with the cluster table: clusters added,
// changed or deleted through another replica are picked up within seconds.
type clientSync struct {
	mgr  *k8s.Manager
	hub  *tunnel.Hub
	seen map[string]time.Time // cluster ID → UpdatedAt of the registered client
}

func (c *clientSync) run(ctx context.Context, db *store.Store) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.sync(db, false)
		}
	}
}

func (c *clientSync) sync(db *store.Store, verbose bool) {
	clusters, err := db.ListClusters()
	if err != nil {
		return
	}
	present := map[string]bool{}
	for _, cl := range clusters {
		present[cl.ID] = true
		if at, ok := c.seen[cl.ID]; ok && at.Equal(cl.UpdatedAt) {
			if _, err := c.mgr.GetClient(cl.ID); err == nil {
				continue
			}
		}
		var err error
		if cl.Mode == "agent" {
			err = c.mgr.AddAgentCluster(cl.ID, c.hub.Transport(cl.ID))
		} else {
			c.mgr.RemoveCluster(cl.ID)
			err = c.mgr.AddCluster(cl.ID, cl.APIEndpoint, cl.CACert, cl.Token,
				k8s.ClusterProxyFrom(cl.ProxyMode, cl.ProxyURL, cl.ProxyUsername, cl.ProxyPassword, cl.NoProxy))
		}
		if err != nil {
			log.Printf("warn: could not set up client for cluster %s: %v", cl.Name, err)
			continue
		}
		c.seen[cl.ID] = cl.UpdatedAt
		if verbose {
			log.Printf("cluster registered: %s (%s)", cl.Name, cl.Mode)
		}
	}
	for id := range c.seen {
		if !present[id] {
			c.mgr.RemoveCluster(id)
			c.hub.Disconnect(id)
			delete(c.seen, id)
		}
	}
}

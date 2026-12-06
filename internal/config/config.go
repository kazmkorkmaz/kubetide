package config

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kubetide/kubetide/internal/auth"
)

type Config struct {
	Port      string
	JWTSecret string
	AdminUser string
	AdminPass string

	// DatabaseURL is a postgres:// URL (required for several replicas) or a SQLite file path.
	DatabaseURL string
	// MigrateFromSQLite, with a PostgreSQL DatabaseURL, copies this SQLite file into the
	// empty PostgreSQL database once.
	MigrateFromSQLite string

	// CacheURL is a redis:// URL (Redis or Dragonfly) for the shared inventory cache. Empty:
	// in-memory cache (single replica).
	CacheURL string

	InventoryInterval      time.Duration // summary refresh per cluster
	InventoryStatsInterval time.Duration // pods/metrics/events refresh per cluster
	InventoryWorkers       int           // concurrent summary reads per replica

	// MaxConcurrentUpgrades caps the upgrades one replica runs at once.
	MaxConcurrentUpgrades int

	// InternalSecret authenticates replica-to-replica calls (agent tunnel forwarding).
	// Defaults to JWTSecret, which every replica already shares.
	InternalSecret string

	// PublicURL is the address agents in clusters use to reach Kubetide (put into agent
	// manifests). Empty: derived from the request.
	PublicURL string
	// AgentImage is the agent container image put into agent manifests.
	AgentImage string

	// Local accounts (break-glass admin, optional read-only user).
	LocalAuth    bool
	ReadOnlyUser string
	ReadOnlyPass string

	// SeedDemoData fills an empty database with example clusters and upgrade history.
	SeedDemoData bool

	LDAP auth.LDAPConfig
	OIDC auth.OIDCConfig
}

func Load() *Config {
	cfg := &Config{
		Port:      getEnv("PORT", "8080"),
		JWTSecret: getSecret("JWT_SECRET", "change-me-in-production"),
		AdminUser: getEnv("ADMIN_USER", "admin"),
		AdminPass: getSecret("ADMIN_PASS", "admin"),

		DatabaseURL:       getEnv("DATABASE_URL", getEnv("DB_PATH", "kubecase.db")),
		MigrateFromSQLite: os.Getenv("MIGRATE_FROM_SQLITE"),
		CacheURL:          os.Getenv("CACHE_URL"),

		InventoryInterval:      getDuration("INVENTORY_INTERVAL", 30*time.Second),
		InventoryStatsInterval: getDuration("INVENTORY_STATS_INTERVAL", 5*time.Minute),
		InventoryWorkers:       getInt("INVENTORY_WORKERS", 32),
		MaxConcurrentUpgrades:  getInt("MAX_CONCURRENT_UPGRADES", 20),
		PublicURL:              os.Getenv("PUBLIC_URL"),
		AgentImage:             getEnv("AGENT_IMAGE", "kubetide-agent:latest"),
	}
	cfg.InternalSecret = getSecret("INTERNAL_SECRET", cfg.JWTSecret)

	cfg.LocalAuth = getBool("LOCAL_AUTH_ENABLED", true)
	cfg.SeedDemoData = getBool("SEED_DEMO_DATA", true)
	cfg.ReadOnlyUser = os.Getenv("READONLY_USER")
	cfg.ReadOnlyPass = getSecret("READONLY_PASS", "")

	cfg.LDAP = auth.LDAPConfig{
		Enabled:            getBool("LDAP_ENABLED", false),
		Label:              os.Getenv("LDAP_LABEL"),
		URL:                os.Getenv("LDAP_URL"),
		StartTLS:           getBool("LDAP_START_TLS", false),
		InsecureSkipVerify: getBool("LDAP_INSECURE_SKIP_VERIFY", false),
		CAFile:             os.Getenv("LDAP_CA_FILE"),
		BindDN:             os.Getenv("LDAP_BIND_DN"),
		BindPassword:       getSecret("LDAP_BIND_PASSWORD", ""),
		UserBaseDN:         os.Getenv("LDAP_USER_BASE_DN"),
		UserFilter:         os.Getenv("LDAP_USER_FILTER"),
		UsernameAttr:       os.Getenv("LDAP_USERNAME_ATTR"),
		DisplayNameAttr:    os.Getenv("LDAP_DISPLAY_NAME_ATTR"),
		EmailAttr:          os.Getenv("LDAP_EMAIL_ATTR"),
		GroupBaseDN:        os.Getenv("LDAP_GROUP_BASE_DN"),
		GroupFilter:        os.Getenv("LDAP_GROUP_FILTER"),
		GroupNameAttr:      os.Getenv("LDAP_GROUP_NAME_ATTR"),
		Groups: auth.GroupMapping{
			AdminGroups:    auth.SplitList(os.Getenv("LDAP_ADMIN_GROUPS")),
			ReadOnlyGroups: auth.SplitList(os.Getenv("LDAP_READONLY_GROUPS")),
		},
	}
	cfg.OIDC = auth.OIDCConfig{
		Enabled:            getBool("OIDC_ENABLED", false),
		Label:              os.Getenv("OIDC_LABEL"),
		Issuer:             os.Getenv("OIDC_ISSUER"),
		DiscoveryURL:       os.Getenv("OIDC_DISCOVERY_URL"),
		ClientID:           os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret:       getSecret("OIDC_CLIENT_SECRET", ""),
		RedirectURL:        os.Getenv("OIDC_REDIRECT_URL"),
		Scopes:             auth.SplitList(strings.ReplaceAll(os.Getenv("OIDC_SCOPES"), " ", ",")),
		UsernameClaim:      os.Getenv("OIDC_USERNAME_CLAIM"),
		GroupsClaim:        os.Getenv("OIDC_GROUPS_CLAIM"),
		InsecureSkipVerify: getBool("OIDC_INSECURE_SKIP_VERIFY", false),
		CAFile:             os.Getenv("OIDC_CA_FILE"),
		Groups: auth.GroupMapping{
			AdminGroups:    auth.SplitList(os.Getenv("OIDC_ADMIN_GROUPS")),
			ReadOnlyGroups: auth.SplitList(os.Getenv("OIDC_READONLY_GROUPS")),
		},
	}
	if cfg.OIDC.RedirectURL == "" && cfg.PublicURL != "" {
		cfg.OIDC.RedirectURL = strings.TrimRight(cfg.PublicURL, "/") + "/api/auth/oidc/callback"
	}
	return cfg
}

// getSecret reads KEY, or the file named by KEY_FILE (mounted Kubernetes secrets).
func getSecret(key, fallback string) string {
	if f := os.Getenv(key + "_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return getEnv(key, fallback)
}

func getBool(key string, fallback bool) bool {
	if b, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return b
	}
	return fallback
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil && d > 0 {
		return d
	}
	return fallback
}

func getInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n >= 0 {
		return n
	}
	return fallback
}

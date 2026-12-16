package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type persistedKeystore struct {
	JWTSecret      string `json:"jwt_secret"`
	VaultAESKeyHex string `json:"vault_aes_key_hex"`
	CDKHMACSecret  string `json:"cdk_hmac_secret"`
}

type Config struct {
	Port               string
	Env                string   // "development", "test", or "production"
	TrustedProxies     []string // Strictly restrict X-Forwarded-For trust to prevent IP spoofing!
	AllowSandboxFlags  bool     // Disabled automatically in production to block user JSON flag injection!
	MaxBodyBytes       int64    // Hard request body cap against memory exhaustion DoS
	DBDriver           string   // "sqlite" or "postgres"
	DatabaseURL        string
	RedisAddr          string
	RedisPassword      string
	AdminUsername      string
	AdminPassword      string
	AdminEntryPath     string // Secret stealth admin URL prefix (e.g. "/xl-console-..."); defaults to "/ops" when unset
	JWTSecret          string
	VaultAESKeyHex     string // 32-byte hex (64 chars) for AES-256-GCM ephemeral credential encryption
	CDKHMACSecret      string
	TurnstileEnabled   bool
	TurnstileSecretKey string
	TurnstileSiteKey   string
	FrontendDistDir    string

	// Security thresholds
	MaxPreflightPerCDK     int
	CircuitBreakerWindow   int
	CircuitBreakerMinTx    int
	CircuitBreakerMaxRatio float64
	WorkerConcurrency      int
}

func Load() *Config {
	env := strings.ToLower(getEnv("APP_ENV", "development"))
	dbDriver := getEnv("DB_DRIVER", "sqlite")
	dbURL := getEnv("DATABASE_URL", "data/cdk_station.db")

	ksPath := getEnv("KEYSTORE_PATH", "data/.keystore.json")
	if dbDriver != "postgres" && os.Getenv("KEYSTORE_PATH") == "" {
		ksPath = filepath.Join(filepath.Dir(dbURL), ".keystore.json")
	}
	ks := loadOrInitKeystore(ksPath, env == "test")

	jwtSecret := getEnv("JWT_SECRET", ks.JWTSecret)
	vaultKey := getEnv("VAULT_AES_KEY", ks.VaultAESKeyHex)
	if len(vaultKey) != 64 {
		vaultKey = ks.VaultAESKeyHex
	}
	cdkSecret := getEnv("CDK_HMAC_SECRET", ks.CDKHMACSecret)

	adminPwd := getEnv("ADMIN_PASSWORD", "")
	if adminPwd == "" {
		if env == "production" {
			adminPwd = "Adm!" + randomHex(10)
			log.Printf("[SECURITY] ADMIN_PASSWORD not set in production; generated random bootstrap password: %s", adminPwd)
		} else {
			adminPwd = "Admin@2026!Secure"
		}
	}

	trustedRaw := getEnv("TRUSTED_PROXIES", "127.0.0.1,::1")
	var trusted []string
	for _, p := range strings.Split(trustedRaw, ",") {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			trusted = append(trusted, trimmed)
		}
	}

	allowSandbox := env != "production" && getEnvBool("ALLOW_SANDBOX_FLAGS", true)

	adminEntry := NormalizeAdminEntryPath(getEnv("ADMIN_ENTRY_PATH", "/ops"))

	return &Config{
		Port:                   getEnv("PORT", "8080"),
		Env:                    env,
		TrustedProxies:         trusted,
		AllowSandboxFlags:      allowSandbox,
		MaxBodyBytes:           int64(getEnvInt("MAX_BODY_BYTES", 512*1024)), // 512 KB hard ceiling
		DBDriver:               dbDriver,
		DatabaseURL:            dbURL,
		RedisAddr:              getEnv("REDIS_ADDR", ""),
		RedisPassword:          getEnv("REDIS_PASSWORD", ""),
		AdminUsername:          getEnv("ADMIN_USERNAME", "admin"),
		AdminPassword:          adminPwd,
		AdminEntryPath:         adminEntry,
		JWTSecret:              jwtSecret,
		VaultAESKeyHex:         vaultKey,
		CDKHMACSecret:          cdkSecret,
		TurnstileEnabled:       getEnvBool("TURNSTILE_ENABLED", env == "production"),
		TurnstileSecretKey:     getEnv("TURNSTILE_SECRET_KEY", ""),
		TurnstileSiteKey:       getEnv("TURNSTILE_SITE_KEY", ""),
		FrontendDistDir:        getEnv("FRONTEND_DIST_DIR", "../frontend/dist"),
		MaxPreflightPerCDK:     getEnvInt("MAX_PREFLIGHT_PER_CDK", 3),
		CircuitBreakerWindow:   getEnvInt("CB_WINDOW_SIZE", 20),
		CircuitBreakerMinTx:    getEnvInt("CB_MIN_TX", 5),
		CircuitBreakerMaxRatio: getEnvFloat("CB_MAX_DECLINE_RATIO", 0.12),
		WorkerConcurrency:      getEnvInt("WORKER_CONCURRENCY", 16),
	}
}

// loadOrInitKeystore ensures cryptographic secrets are never predictable static defaults
// and remain stable across restarts without requiring manual dev setup.
func loadOrInitKeystore(path string, ephemeralOnly bool) persistedKeystore {
	fresh := persistedKeystore{
		JWTSecret:      randomHex(32),
		VaultAESKeyHex: randomHex(32),
		CDKHMACSecret:  randomHex(32),
	}
	if ephemeralOnly {
		return fresh
	}
	if raw, err := os.ReadFile(path); err == nil {
		var loaded persistedKeystore
		if json.Unmarshal(raw, &loaded) == nil && len(loaded.VaultAESKeyHex) == 64 && len(loaded.CDKHMACSecret) >= 32 && len(loaded.JWTSecret) >= 32 {
			return loaded
		}
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0700)
	}
	if data, err := json.MarshalIndent(fresh, "", "  "); err == nil {
		_ = os.WriteFile(path, data, 0600)
	}
	return fresh
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func getEnvFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

// NormalizeAdminEntryPath sanitizes a custom admin route prefix (e.g. "/xk9m-7v4q") and rejects reserved public prefixes.
func NormalizeAdminEntryPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || p == "/" {
		return "/ops"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/ops"
	}
	for _, ch := range p[1:] {
		valid := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '/'
		if !valid {
			return "/ops"
		}
	}
	low := strings.ToLower(p)
	for _, reserved := range []string{"/api", "/assets", "/billing", "/session-guide", "/recharge", "/batch", "/history", "/partner"} {
		if low == reserved || strings.HasPrefix(low, reserved+"/") {
			return "/ops"
		}
	}
	return p
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

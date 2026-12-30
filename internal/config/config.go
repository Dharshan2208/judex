package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Dharshan2208/judex/internal/middleware"
	"github.com/joho/godotenv"
)

type Config struct {
	LogLevel        slog.Level
	Redis           RedisConfig
	API             APIConfig
	Worker          WorkerConfig
	Sandbox         SandboxConfig
	ShutdownTimeout time.Duration
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type APIConfig struct {
	Addr                string
	TrustedProxies      []netip.Prefix
	CORSAllowedOrigins  string
	RateLimitEnabled    bool
	RateLimitCapacity   float64
	RateLimitRefillRate float64
	RateLimitTTL        time.Duration
	ReadHeaderTimeout   time.Duration
	ReadTimeout         time.Duration
	WriteTimeout        time.Duration
	IdleTimeout         time.Duration
}

type WorkerConfig struct {
	Count             int
	QueueCapacity     int64
	MetricsAddr       string
	JobTTL            time.Duration
	JobTimeout        time.Duration
	CleanupAge        time.Duration
	CleanupInterval   time.Duration
	RecoveryAge       time.Duration
	RecoveryInterval  time.Duration
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

type SandboxConfig struct {
	MemoryBytes int64
	NanoCPUs    int64
	PidsLimit   int64
	Languages   map[string]string
}

func DefaultLanguageImages() map[string]string {
	return map[string]string{
		"python": envOrDefault("SANDBOX_IMAGE_PYTHON", "judex-python"),
		"c":      envOrDefault("SANDBOX_IMAGE_C", "judex-c"),
		"cpp":    envOrDefault("SANDBOX_IMAGE_CPP", "judex-cpp"),
		"go":     envOrDefault("SANDBOX_IMAGE_GO", "judex-go"),
		"java":   envOrDefault("SANDBOX_IMAGE_JAVA", "judex-java"),
	}
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	logLevel, err := parseLogLevel(envOrDefault("LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, err
	}

	redisDB, err := envInt("REDIS_DB", 0)
	if err != nil {
		return Config{}, err
	}
	if redisDB < 0 {
		return Config{}, fmt.Errorf("REDIS_DB must be >= 0, got %d", redisDB)
	}

	trustedProxies, err := middleware.ParseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return Config{}, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}

	rlEnabled, err := envBool("RATE_LIMIT_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	rlCap, err := envFloat("RATE_LIMIT_CAPACITY", 10)
	if err != nil {
		return Config{}, err
	}
	rlRefill, err := envFloat("RATE_LIMIT_REFILL_RATE", 1)
	if err != nil {
		return Config{}, err
	}
	rlTTL, err := envDuration("RATE_LIMIT_TTL", 1800*time.Second)
	if err != nil {
		return Config{}, err
	}

	readHeaderTimeout, err := envDuration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second)
	if err != nil {
		return Config{}, err
	}
	readTimeout, err := envDuration("HTTP_READ_TIMEOUT", 15*time.Second)
	if err != nil {
		return Config{}, err
	}
	writeTimeout, err := envDuration("HTTP_WRITE_TIMEOUT", 30*time.Second)
	if err != nil {
		return Config{}, err
	}
	idleTimeout, err := envDuration("HTTP_IDLE_TIMEOUT", 60*time.Second)
	if err != nil {
		return Config{}, err
	}

	workerCount, err := envInt("WORKER_COUNT", 4)
	if err != nil {
		return Config{}, err
	}
	queueCapacity, err := envQueueCapacity("QUEUE_CAPACITY", 1000)
	if err != nil {
		return Config{}, err
	}
	jobTTL, err := envDuration("JOB_TTL", 24*time.Hour)
	if err != nil {
		return Config{}, err
	}
	jobTimeout, err := envDuration("JOB_TIMEOUT", 30*time.Second)
	if err != nil {
		return Config{}, err
	}
	cleanupAge, err := envDuration("CLEANUP_AGE", 15*time.Minute)
	if err != nil {
		return Config{}, err
	}
	cleanupInterval, err := envDuration("CLEANUP_INTERVAL", time.Minute)
	if err != nil {
		return Config{}, err
	}
	recoveryAge, err := envDuration("RECOVERY_AGE", 5*time.Minute)
	if err != nil {
		return Config{}, err
	}
	recoveryInterval, err := envDuration("RECOVERY_INTERVAL", time.Minute)
	if err != nil {
		return Config{}, err
	}

	memMB, err := envInt64("SANDBOX_MEMORY_MB", 256)
	if err != nil {
		return Config{}, err
	}
	cpus, err := envFloat("SANDBOX_CPUS", 1.0)
	if err != nil {
		return Config{}, err
	}
	pidsLimit, err := envInt64("SANDBOX_PIDS_LIMIT", 64)
	if err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := envDuration("SHUTDOWN_TIMEOUT", 15*time.Second)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		LogLevel: logLevel,
		Redis: RedisConfig{
			Addr:     envOrDefault("REDIS_ADDR", "localhost:6379"),
			Password: os.Getenv("REDIS_PASSWORD"),
			DB:       redisDB,
		},
		API: APIConfig{
			Addr:                envOrDefault("API_ADDR", ":8080"),
			TrustedProxies:      trustedProxies,
			CORSAllowedOrigins:  envOrDefault("CORS_ALLOWED_ORIGINS", "*"),
			RateLimitEnabled:    rlEnabled,
			RateLimitCapacity:   rlCap,
			RateLimitRefillRate: rlRefill,
			RateLimitTTL:        rlTTL,
			ReadHeaderTimeout:   readHeaderTimeout,
			ReadTimeout:         readTimeout,
			WriteTimeout:        writeTimeout,
			IdleTimeout:         idleTimeout,
		},
		Worker: WorkerConfig{
			Count:             workerCount,
			QueueCapacity:     queueCapacity,
			MetricsAddr:       envOrDefault("WORKER_METRICS_ADDR", ":8081"),
			JobTTL:            jobTTL,
			JobTimeout:        jobTimeout,
			CleanupAge:        cleanupAge,
			CleanupInterval:   cleanupInterval,
			RecoveryAge:       recoveryAge,
			RecoveryInterval:  recoveryInterval,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
		Sandbox: SandboxConfig{
			MemoryBytes: memMB * 1024 * 1024,
			NanoCPUs:    int64(cpus * 1e9),
			PidsLimit:   pidsLimit,
			Languages:   DefaultLanguageImages(),
		},
		ShutdownTimeout: shutdownTimeout,
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.API.RateLimitEnabled {
		if c.API.RateLimitCapacity <= 0 {
			return fmt.Errorf("RATE_LIMIT_CAPACITY must be > 0, got %v", c.API.RateLimitCapacity)
		}
		if c.API.RateLimitRefillRate <= 0 {
			return fmt.Errorf("RATE_LIMIT_REFILL_RATE must be > 0, got %v", c.API.RateLimitRefillRate)
		}
		if c.API.RateLimitTTL <= 0 {
			return fmt.Errorf("RATE_LIMIT_TTL must be > 0, got %s", c.API.RateLimitTTL)
		}
	}
	if c.Worker.Count <= 0 {
		return fmt.Errorf("WORKER_COUNT must be > 0, got %d", c.Worker.Count)
	}
	if c.Worker.QueueCapacity <= 0 {
		return fmt.Errorf("QUEUE_CAPACITY must be > 0, got %d", c.Worker.QueueCapacity)
	}
	if c.Worker.JobTTL <= 0 || c.Worker.JobTimeout <= 0 {
		return errors.New("JOB_TTL and JOB_TIMEOUT must be > 0")
	}
	if c.Worker.CleanupAge <= 0 || c.Worker.CleanupInterval <= 0 {
		return errors.New("CLEANUP_AGE and CLEANUP_INTERVAL must be > 0")
	}
	if c.Worker.RecoveryAge <= 0 || c.Worker.RecoveryInterval <= 0 {
		return errors.New("RECOVERY_AGE and RECOVERY_INTERVAL must be > 0")
	}
	if c.Sandbox.MemoryBytes <= 0 || c.Sandbox.NanoCPUs <= 0 || c.Sandbox.PidsLimit <= 0 {
		return errors.New("SANDBOX_MEMORY_MB, SANDBOX_CPUS, and SANDBOX_PIDS_LIMIT must be > 0")
	}
	if c.ShutdownTimeout <= 0 {
		return errors.New("SHUTDOWN_TIMEOUT must be > 0")
	}
	return nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("invalid LOG_LEVEL %q", raw)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}

func envBool(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}

func envQueueCapacity(key string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	if strings.EqualFold(raw, "max") {
		return int64(math.MaxInt), nil
	}
	return envInt64(key, fallback)
}

func envInt64(key string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}

func envFloat(key string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}

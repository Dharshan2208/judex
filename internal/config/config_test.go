package config

import (
	"log/slog"
	"math"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Fatalf("expected info log level, got %v", cfg.LogLevel)
	}
	if cfg.Redis.Addr != "localhost:6379" || cfg.API.Addr != ":8080" || cfg.Worker.MetricsAddr != ":8081" {
		t.Fatalf("unexpected default addrs: %+v", cfg)
	}
	if cfg.Worker.Count != 4 || cfg.Worker.QueueCapacity != 1000 {
		t.Fatalf("unexpected worker defaults: %+v", cfg.Worker)
	}
	if !cfg.API.RateLimitEnabled {
		t.Fatalf("expected RateLimitEnabled default true")
	}
	if cfg.Sandbox.MemoryBytes != 256*1024*1024 || cfg.Sandbox.NanoCPUs != 1e9 || cfg.Sandbox.PidsLimit != 64 {
		t.Fatalf("unexpected sandbox defaults: %+v", cfg.Sandbox)
	}
	if cfg.ShutdownTimeout != 15*time.Second {
		t.Fatalf("unexpected shutdown timeout: %s", cfg.ShutdownTimeout)
	}
}

func TestLoadOverridesAndValidation(t *testing.T) {
	t.Run("valid_overrides", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "debug")
		t.Setenv("REDIS_ADDR", "redis:6379")
		t.Setenv("REDIS_DB", "2")
		t.Setenv("API_ADDR", ":9091")
		t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8,127.0.0.1")
		t.Setenv("CORS_ALLOWED_ORIGINS", "https://example.com")
		t.Setenv("WORKER_COUNT", "8")
		t.Setenv("QUEUE_CAPACITY", "500")
		t.Setenv("JOB_TIMEOUT", "45s")
		t.Setenv("SANDBOX_MEMORY_MB", "512")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("load overrides: %v", err)
		}
		if cfg.LogLevel != slog.LevelDebug || cfg.Redis.Addr != "redis:6379" || cfg.Redis.DB != 2 {
			t.Fatalf("unexpected redis/log overrides: %+v", cfg)
		}
		if cfg.API.Addr != ":9091" || len(cfg.API.TrustedProxies) != 2 || cfg.API.CORSAllowedOrigins != "https://example.com" {
			t.Fatalf("unexpected API overrides: %+v", cfg.API)
		}
		if cfg.Worker.Count != 8 || cfg.Worker.QueueCapacity != 500 || cfg.Worker.JobTimeout != 45*time.Second {
			t.Fatalf("unexpected worker overrides: %+v", cfg.Worker)
		}
		if cfg.Sandbox.MemoryBytes != 512*1024*1024 {
			t.Fatalf("unexpected sandbox memory: %d", cfg.Sandbox.MemoryBytes)
		}
	})

	t.Run("benchmark_overrides", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_ENABLED", "false")
		t.Setenv("RATE_LIMIT_CAPACITY", "0")
		t.Setenv("QUEUE_CAPACITY", "max")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("load benchmark overrides: %v", err)
		}
		if cfg.API.RateLimitEnabled {
			t.Fatalf("expected RateLimitEnabled false")
		}
		if cfg.Worker.QueueCapacity != int64(math.MaxInt) {
			t.Fatalf("expected max queue capacity %d, got %d", int64(math.MaxInt), cfg.Worker.QueueCapacity)
		}
	})

	t.Run("invalid_values", func(t *testing.T) {
		badCases := []struct {
			key string
			val string
		}{
			{"LOG_LEVEL", "verbose"},
			{"REDIS_DB", "-1"},
			{"RATE_LIMIT_ENABLED", "maybe"},
			{"WORKER_COUNT", "0"},
			{"QUEUE_CAPACITY", "abc"},
			{"TRUSTED_PROXIES", "not-a-cidr"},
			{"JOB_TIMEOUT", "-5s"},
		}
		for _, tc := range badCases {
			t.Run(tc.key, func(t *testing.T) {
				t.Setenv(tc.key, tc.val)
				if _, err := Load(); err == nil {
					t.Fatalf("expected error for %s=%q", tc.key, tc.val)
				}
			})
		}
	})
}

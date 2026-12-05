package config_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/platform/config"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(map[string]string{"DATABASE_URL": "postgres://x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := config.Config{
		DatabaseURL:         "postgres://x",
		HTTPAddr:            ":8080",
		LogLevel:            slog.LevelInfo,
		LogFormat:           config.LogFormatJSON,
		DBMaxConnsPerModule: 4,
		ShutdownTimeout:     25 * time.Second,
		WorkerConcurrency:   4,
		WorkerBatchSize:     10,
		NodesSMTPAddr:       "127.0.0.1:51025",
	}
	if cfg != want {
		t.Errorf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadAllowsPrivateNetworksOnlyWhenAskedTo(t *testing.T) {
	cfg, err := config.Load(map[string]string{"DATABASE_URL": "postgres://x", "NODES_HTTP_ALLOW_PRIVATE_NETWORKS": "true"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.NodesHTTPAllowPrivateNetworks {
		t.Error("NODES_HTTP_ALLOW_PRIVATE_NETWORKS=true was not read")
	}
}

func TestLoadReportsEveryMalformedVariable(t *testing.T) {
	_, err := config.Load(map[string]string{
		"LOG_LEVEL":                         "loud",
		"LOG_FORMAT":                        "xml",
		"WORKER_CONCURRENCY":                "many",
		"WORKER_BATCH_SIZE":                 "lots",
		"SHUTDOWN_TIMEOUT":                  "soon",
		"NODES_HTTP_ALLOW_PRIVATE_NETWORKS": "maybe",
	})
	assertMentions(t, err, "DATABASE_URL", "LOG_LEVEL", "LOG_FORMAT", "WORKER_CONCURRENCY", "WORKER_BATCH_SIZE", "SHUTDOWN_TIMEOUT", "NODES_HTTP_ALLOW_PRIVATE_NETWORKS")
}

func TestLoadReportsEveryOutOfRangeValue(t *testing.T) {
	_, err := config.Load(map[string]string{
		"DATABASE_URL":            "postgres://x",
		"DB_MAX_CONNS_PER_MODULE": "0",
		"WORKER_CONCURRENCY":      "-1",
		"WORKER_BATCH_SIZE":       "0",
		"SHUTDOWN_TIMEOUT":        "-1s",
		"NODES_SMTP_ADDR":         "mailpit",
	})
	assertMentions(t, err, "DB_MAX_CONNS_PER_MODULE", "WORKER_CONCURRENCY", "WORKER_BATCH_SIZE", "SHUTDOWN_TIMEOUT", "NODES_SMTP_ADDR")
}

func TestLoadReadsTheSMTPAddress(t *testing.T) {
	cfg, err := config.Load(map[string]string{"DATABASE_URL": "postgres://x", "NODES_SMTP_ADDR": "smtp.example.com:587"})
	if err != nil || cfg.NodesSMTPAddr != "smtp.example.com:587" {
		t.Errorf("Load = %q, %v; want the address read", cfg.NodesSMTPAddr, err)
	}
}

func TestLoadRefusesAnSMTPAddressThatIsNotHostAndPort(t *testing.T) {
	for _, addr := range []string{"mailpit", "mailpit:", ":", ":25", "mailpit:abc", "mailpit:0", "mailpit:65536", "mailpit:-1"} {
		t.Run(addr, func(t *testing.T) {
			_, err := config.Load(map[string]string{"DATABASE_URL": "postgres://x", "NODES_SMTP_ADDR": addr})
			assertMentions(t, err, "NODES_SMTP_ADDR")
		})
	}
}

func TestLoadAcceptsAnSMTPAddressByNameOrIP(t *testing.T) {
	for _, addr := range []string{"mailpit:1025", "127.0.0.1:25", "[::1]:587", "smtp.example.com:65535"} {
		if _, err := config.Load(map[string]string{"DATABASE_URL": "postgres://x", "NODES_SMTP_ADDR": addr}); err != nil {
			t.Errorf("Load(%q) = %v, want it accepted", addr, err)
		}
	}
}

func assertMentions(t *testing.T, err error, keys ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, key := range keys {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s: %v", key, err)
		}
	}
}

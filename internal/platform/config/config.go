package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	DatabaseURL                   string        `env:"DATABASE_URL,required,notEmpty"`
	HTTPAddr                      string        `env:"HTTP_ADDR"                   envDefault:":8080"`
	LogLevel                      slog.Level    `env:"LOG_LEVEL"                   envDefault:"info"`
	LogFormat                     LogFormat     `env:"LOG_FORMAT"                  envDefault:"json"`
	DBMaxConnsPerModule           int32         `env:"DB_MAX_CONNS_PER_MODULE"     envDefault:"4"`
	ShutdownTimeout               time.Duration `env:"SHUTDOWN_TIMEOUT"            envDefault:"25s"`
	WorkerConcurrency             int           `env:"WORKER_CONCURRENCY"          envDefault:"4"`
	WorkerBatchSize               int           `env:"WORKER_BATCH_SIZE"           envDefault:"10"`
	NodesHTTPAllowPrivateNetworks bool          `env:"NODES_HTTP_ALLOW_PRIVATE_NETWORKS" envDefault:"false"`
	NodesSMTPAddr                 string        `env:"NODES_SMTP_ADDR"             envDefault:"127.0.0.1:51025"`
}

type LogFormat string

const (
	LogFormatJSON LogFormat = "json"
	LogFormatText LogFormat = "text"
)

func (f *LogFormat) UnmarshalText(b []byte) error {
	switch v := LogFormat(b); v {
	case LogFormatJSON, LogFormatText:
		*f = v
		return nil
	default:
		return fmt.Errorf("want json or text, got %q", b)
	}
}

func Load(environ map[string]string) (Config, error) {
	cfg, err := env.ParseAsWithOptions[Config](env.Options{Environment: environ})
	if err != nil {
		return Config{}, byVariableName(err)
	}
	return cfg, cfg.validate()
}

func FromEnv() (Config, error) { return Load(env.ToMap(os.Environ())) }

func (c Config) validate() error {
	var errs []error
	if c.DBMaxConnsPerModule <= 0 {
		errs = append(errs, errors.New("DB_MAX_CONNS_PER_MODULE must be positive"))
	}
	if c.WorkerConcurrency <= 0 {
		errs = append(errs, errors.New("WORKER_CONCURRENCY must be positive"))
	}
	if c.WorkerBatchSize <= 0 {
		errs = append(errs, errors.New("WORKER_BATCH_SIZE must be positive"))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("SHUTDOWN_TIMEOUT must be positive"))
	}
	if !isHostPort(c.NodesSMTPAddr) {
		errs = append(errs, fmt.Errorf("NODES_SMTP_ADDR must be host:port with a port from 1 to 65535, got %q", c.NodesSMTPAddr))
	}
	return errors.Join(errs...)
}

func isHostPort(s string) bool {
	host, port, err := net.SplitHostPort(s)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func byVariableName(err error) error {
	var agg env.AggregateError
	if !errors.As(err, &agg) {
		return err
	}
	fields := reflect.TypeFor[Config]()
	errs := make([]error, 0, len(agg.Errors))
	for _, e := range agg.Errors {
		var pe env.ParseError
		if errors.As(e, &pe) {
			if f, ok := fields.FieldByName(pe.Name); ok {
				key, _, _ := strings.Cut(f.Tag.Get("env"), ",")
				e = fmt.Errorf("%s: %w", key, pe.Err)
			}
		}
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}

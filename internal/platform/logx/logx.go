package logx

import (
	"io"
	"log/slog"
)

func New(w io.Writer, format string, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

func ForModule(l *slog.Logger, module string) *slog.Logger {
	return l.With(slog.String("module", module))
}

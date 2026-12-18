// Package logging is how openplan's binaries write log lines: one
// log/slog logger per process, set up once at startup (docs/operations.md,
// "Logs"), and the fields a context carries added to every line logged with
// it.
package logging

import (
	"context"
	"io"
	"log/slog"
	"slices"
)

// Options is how a process logs.
type Options struct {
	// JSON writes each line as one JSON object, for a log pipeline to parse.
	// Without it a line is text, for a person reading a terminal.
	JSON bool
	// Debug keeps debug lines, which are dropped otherwise.
	Debug bool
}

// New returns a logger that writes to w as options say.
func New(w io.Writer, options Options) *slog.Logger {
	handlerOptions := &slog.HandlerOptions{Level: slog.LevelInfo}
	if options.Debug {
		handlerOptions.Level = slog.LevelDebug
	}
	var handler slog.Handler = slog.NewTextHandler(w, handlerOptions)
	if options.JSON {
		handler = slog.NewJSONHandler(w, handlerOptions)
	}
	return slog.New(contextHandler{handler})
}

type fieldsKey struct{}

// With returns ctx carrying attrs, which every line logged with ctx, or with
// a context made from it, then carries. A request's id and the tenant it acts
// for are added once, where the request starts, rather than passed to every
// line it logs.
func With(ctx context.Context, attrs ...slog.Attr) context.Context {
	// Clipped, so contexts made from the same one never append into a shared
	// array and overwrite each other's fields.
	return context.WithValue(ctx, fieldsKey{}, append(slices.Clip(fields(ctx)), attrs...))
}

func fields(ctx context.Context) []slog.Attr {
	attrs, _ := ctx.Value(fieldsKey{}).([]slog.Attr)
	return attrs
}

// contextHandler adds what With put on a line's context to the line.
type contextHandler struct{ slog.Handler }

func (handler contextHandler) Handle(ctx context.Context, record slog.Record) error {
	record.AddAttrs(fields(ctx)...)
	return handler.Handler.Handle(ctx, record)
}

func (handler contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{handler.Handler.WithAttrs(attrs)}
}

func (handler contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{handler.Handler.WithGroup(name)}
}

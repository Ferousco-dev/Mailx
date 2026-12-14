package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/observability"
)

// newRequestID always generates the canonical, server-owned request ID —
// a client-supplied X-Request-Id is echoed back in logs for correlation
// but is NEVER trusted as this value, so it can never be used to spoof or
// guess another request's identity.
func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}

// RequestMeta is filled in as a request moves through the handler chain so
// the outermost middleware can log the matched route and authenticated
// tenant after the (context-copying) inner middleware have run.
type RequestMeta struct {
	Pattern  string
	TenantID string
}

type metaKey struct{}

func MetaFromContext(ctx context.Context) *RequestMeta {
	m, _ := ctx.Value(metaKey{}).(*RequestMeta)
	return m
}

// RecordRoute captures the /v1 sub-mux's matched pattern. mux sets
// r.Pattern on the request it is given, which is the pointer we hold here.
func RecordRoute(next *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if m := MetaFromContext(r.Context()); m != nil {
			m.Pattern = r.Pattern
		}
	})
}

// routeLabel turns a ServeMux pattern into a bounded route label: the method
// prefix is dropped and unmatched requests collapse to one value, so
// attacker-controlled paths and queries can never reach logs or labels.
func routeLabel(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	if pattern == "" {
		return "unmatched"
	}
	return pattern
}

// WithRequestIDMiddleware is the OUTERMOST middleware: it assigns every
// request a server-generated ID (exposed as X-Request-Id), and records one
// access log line plus metrics after the handler chain finishes — including
// after a recovered panic. It never logs headers, query strings, or bodies.
func WithRequestIDMiddleware(log *slog.Logger, metrics *observability.Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := newRequestID()
			w.Header().Set("X-Request-Id", id)
			meta := &RequestMeta{}
			ctx := context.WithValue(WithRequestID(r.Context(), id), metaKey{}, meta)
			r = r.WithContext(ctx)

			start := time.Now()
			sw := &StatusWriter{ResponseWriter: w, Status: http.StatusOK}
			next.ServeHTTP(sw, r)
			elapsed := time.Since(start)

			pattern := meta.Pattern
			if pattern == "" {
				pattern = r.Pattern
			}
			route := routeLabel(pattern)
			attrs := []any{"request_id", id, "method", r.Method, "route", route,
				"status", sw.Status, "duration_ms", elapsed.Milliseconds()}
			if meta.TenantID != "" {
				attrs = append(attrs, "tenant_id", meta.TenantID)
			}
			log.Info("http_request", attrs...)
			metrics.HTTPRequest(r.Method, route, sw.Status, elapsed)
		})
	}
}

type StatusWriter struct {
	http.ResponseWriter
	Status int
}

func (w *StatusWriter) WriteHeader(status int) {
	w.Status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer (Flush,
// deadlines) through this wrapper.
func (w *StatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// WithRecoverMiddleware stops one panicking handler from crashing the
// whole server; the client gets a generic 500. The panic value is not
// logged (it could contain request-derived data); the request ID is enough
// to find the stack via the access log and to correlate the client's error.
func WithRecoverMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("http_panic", "request_id", RequestIDFromContext(r.Context()))
					WriteError(w, r, NewError(ErrInternal, "internal_error", "an internal error occurred"))
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// MaxBodyBytes bounds ordinary /v1 request bodies; email send endpoints allow
// larger bodies to carry up to 10 MiB of base64-encoded attachments.
const (
	MaxBodyBytes      = 5 << 20  // 5 MiB
	MaxEmailBodyBytes = 20 << 20 // 20 MiB (10 MiB decoded attachments base64 + bodies)
	MaxBatchBodyBytes = 32 << 20 // 32 MiB
)

func LimitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(MaxBodyBytes)
		if r.Method == http.MethodPost {
			switch r.URL.Path {
			case "/v1/emails":
				limit = MaxEmailBodyBytes
			case "/v1/emails/batch":
				limit = MaxBatchBodyBytes
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

package internal

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Response is the unified envelope returned by every endpoint.
type Response struct {
	Code      int          `json:"code"` // 0 = success, non-zero = business error code
	Message   string       `json:"message"`
	Data      any          `json:"data,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
}

type ctxKey string

const reqIDKey ctxKey = "request_id"

func reqIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(reqIDKey).(string); ok {
		return v
	}
	return ""
}

// writeJSON serialises payload as JSON with the given HTTP status.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// ok writes a success envelope.
func ok(w http.ResponseWriter, data any, r *http.Request) {
	writeJSON(w, http.StatusOK, Response{Code: 0, Message: "ok", Data: data, RequestID: reqIDFrom(r.Context())})
}

// created writes a 201 success envelope.
func created(w http.ResponseWriter, data any, r *http.Request) {
	writeJSON(w, http.StatusCreated, Response{Code: 0, Message: "created", Data: data, RequestID: reqIDFrom(r.Context())})
}

// writeErr translates any error into the unified error envelope.
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	rid := reqIDFrom(r.Context())
	if err == nil {
		writeJSON(w, http.StatusOK, Response{Code: 0, Message: "ok", RequestID: rid})
		return
	}
	if ae, ok := err.(*APIError); ok {
		writeJSON(w, ae.Status, Response{Code: ae.Code, Message: ae.Message, Errors: ae.Fields, RequestID: rid})
		return
	}
	slog.Error("unhandled error", "error", err, "request_id", rid)
	writeJSON(w, http.StatusInternalServerError, Response{Code: 50000, Message: "internal server error", RequestID: rid})
}

// queryInt parses an integer query parameter with a default fallback.
func queryInt(r *http.Request, name string, def int) int {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}

// queryStr returns the trimmed query parameter or def.
func queryStr(r *http.Request, name, def string) string {
	s := strings.TrimSpace(r.URL.Query().Get(name))
	if s == "" {
		return def
	}
	return s
}

func decode[T any](r *http.Request) (T, *APIError) {
	var v T
	if r.Body == nil {
		return v, nil
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&v); err != nil {
		if err.Error() == "EOF" {
			return v, nil
		}
		return v, BadRequest("invalid JSON body: " + err.Error())
	}
	return v, nil
}

// statusRecorder captures the HTTP status written by the handler for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// LoggingMiddleware emits one structured JSON log line per request.
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rid := r.Header.Get("X-Request-ID")
		if rid == "" {
			rid = strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		}
		ctx := context.WithValue(r.Context(), reqIDKey, rid)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", rid)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		slog.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"query", r.URL.RawQuery,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", rid,
			"remote", r.RemoteAddr,
		)
	})
}

// RecoverMiddleware converts panics into 500 responses and logs the stack.
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "panic", rec, "path", r.URL.Path, "request_id", reqIDFrom(r.Context()))
				writeErr(w, r, Internal("internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// logger sets up a JSON structured logger writing to stdout.
func init() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
}

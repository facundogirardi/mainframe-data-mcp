// Comando mainframe-data-mcp: servidor MCP con herramientas para datos de mainframe.
//
//	mainframe-data-mcp            # HTTP (Streamable HTTP en /mcp), puerto $PORT o 8080
//	mainframe-data-mcp -stdio     # stdio, para Claude Desktop / Claude Code local
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/facundogirardi/mainframe-data-mcp/internal/server"
	"github.com/facundogirardi/mainframe-data-mcp/internal/web"
)

func main() {
	stdio := flag.Bool("stdio", false, "usar transporte stdio en lugar de HTTP")
	addr := flag.String("addr", "", "dirección HTTP (por defecto :$PORT o :8080)")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *stdio {
		if err := server.New().Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			log.Error("stdio", "err", err)
			os.Exit(1)
		}
		return
	}

	if *addr == "" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8080"
		}
		*addr = ":" + port
	}
	srv := &http.Server{Addr: *addr, Handler: Handler(log), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sh)
	}()
	log.Info("escuchando", "addr", *addr, "version", server.Version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("http", "err", err)
		os.Exit(1)
	}
}

// Handler arma las rutas HTTP.
func Handler(log *slog.Logger) http.Handler {
	s := server.New()
	// Stateless: cada POST es independiente; escala horizontalmente y a cero en Cloud Run.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	limiter := newLimiter(60, time.Minute) // 60 llamadas por minuto por IP
	mux := http.NewServeMux()
	mux.Handle("/mcp", limiter.wrap(http.MaxBytesHandler(mcpHandler, 1<<20)))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"` + server.Version + `"}`))
	})
	mux.HandleFunc("GET /samples.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"copybook": server.SampleCopybook, "record": server.SampleRecord, "jcl": server.SampleJCL,
		})
	})
	mux.Handle("/", web.Handler())
	return logging(log, mux)
}

func logging(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &status{ResponseWriter: w, code: 200}
		h.ServeHTTP(rw, r)
		if r.URL.Path != "/health" {
			log.Info("req", "method", r.Method, "path", r.URL.Path, "status", rw.code, "ms", time.Since(start).Milliseconds())
		}
	})
}

type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }
func (s *status) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// limiter es un rate limit de ventana fija por IP, suficiente para una instancia pública de demo.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	start  time.Time
	hits   map[string]int
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, start: time.Now(), hits: map[string]int{}}
}

func (l *limiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.start) > l.window {
		l.start, l.hits = time.Now(), map[string]int{}
	}
	l.hits[ip]++
	return l.hits[ip] <= l.max
}

func (l *limiter) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "demasiadas solicitudes", http.StatusTooManyRequests)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	// En Cloud Run el balanceador agrega la IP real al final de X-Forwarded-For.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

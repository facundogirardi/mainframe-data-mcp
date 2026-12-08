package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	srv := httptest.NewServer(Handler(slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer srv.Close()

	for _, path := range []string{"/", "/health", "/samples.json"} {
		r, err := http.Get(srv.URL + path)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("GET %s: %v %v", path, r.Status, err)
		}
		r.Body.Close()
	}

	// tools/call directo, sin initialize: así lo usa el playground (modo stateless).
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"packed_decimal","arguments":{"operation":"encode","value":"-1520.75","digits":13,"scale":2}}}`
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || !strings.Contains(string(b), "0000000152075D") {
		t.Fatalf("tools/call: %d %s", r.StatusCode, b)
	}
}

func TestRateLimit(t *testing.T) {
	l := newLimiter(2, 60e9)
	first, second, third := l.allow("a"), l.allow("a"), l.allow("a")
	if !first || !second || third {
		t.Error("el tercer pedido debería rechazarse")
	}
	if !l.allow("b") {
		t.Error("otra IP no debería verse afectada")
	}
}

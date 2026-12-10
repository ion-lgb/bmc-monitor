package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestValidateIP(t *testing.T) {
	if ip, ok := ValidateIP(" 10.20.30.40 "); !ok || ip != "10.20.30.40" {
		t.Fatalf("expected valid IPv4, got %q %v", ip, ok)
	}
	if ip, ok := ValidateIP("::1"); !ok || ip != "::1" {
		t.Fatalf("expected valid IPv6, got %q %v", ip, ok)
	}
	for _, bad := range []string{"", "not-an-ip", "10.0.0.999", `10.0.0.1"; rm -rf /`} {
		if _, ok := ValidateIP(bad); ok {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestParseAndValidateServerPayload(t *testing.T) {
	zid := uuid.New().String()

	in, msg := parseAndValidateServerPayload(serverPayload{
		ZoneID:        zid,
		BMCIP:         "192.168.10.20",
		Username:      "admin",
		Password:      "secret",
		ProtocolMode:  "mock",
		IPMIDriver:    "LAN_2_0",
		IPMIPrivilege: "administrator",
	}, true)
	if msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	if !in.Authcap || !in.Enabled || len(in.EnabledCollectors) != 4 {
		t.Fatalf("unexpected defaults: %+v", in)
	}

	// 非法枚举必须被拒绝
	_, msg = parseAndValidateServerPayload(serverPayload{
		ZoneID:       zid,
		BMCIP:        "192.168.10.20",
		Username:     "admin",
		Password:     "secret",
		ProtocolMode: "telnet",
	}, true)
	if msg == "" {
		t.Fatalf("expected invalid protocol_mode error")
	}

	_, msg = parseAndValidateServerPayload(serverPayload{
		ZoneID:            zid,
		BMCIP:             "192.168.10.20",
		Username:          "admin",
		Password:          "secret",
		EnabledCollectors: []string{"ipmi", "evil_exec"},
	}, true)
	if msg == "" {
		t.Fatalf("expected invalid collector error")
	}
}

func TestWithGzip(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/servers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"hello": "world"})
	})
	mux.HandleFunc("DELETE /api/v1/servers/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/v1/events/stream", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Flusher); !ok {
			t.Errorf("SSE handler lost http.Flusher")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: ok\n\n"))
	})

	h := withGzip(mux)

	// 1) 普通 JSON 响应应返回 gzip
	req := httptest.NewRequest(http.MethodGet, "/api/v1/servers", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", rec.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("invalid gzip body: %v", err)
	}
	raw, _ := io.ReadAll(zr)
	_ = zr.Close()
	if string(raw) != "{\"hello\":\"world\"}\n" {
		t.Fatalf("unexpected gunzip body: %q", string(raw))
	}

	// 2) 204 No Content 不应返回 Content-Encoding 且响应体为空
	req2 := httptest.NewRequest(http.MethodDelete, "/api/v1/servers/1", nil)
	req2.Header.Set("Accept-Encoding", "gzip")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNoContent || rec2.Header().Get("Content-Encoding") != "" || rec2.Body.Len() != 0 {
		t.Fatalf("unexpected 204 response: code=%d enc=%q len=%d", rec2.Code, rec2.Header().Get("Content-Encoding"), rec2.Body.Len())
	}

	// 3) SSE 流必须跳过 gzip 保持 http.Flusher
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream", nil)
	req3.Header.Set("Accept-Encoding", "gzip")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Header().Get("Content-Encoding") != "" || rec3.Body.String() != "data: ok\n\n" {
		t.Fatalf("SSE should bypass gzip: enc=%q body=%q", rec3.Header().Get("Content-Encoding"), rec3.Body.String())
	}
}

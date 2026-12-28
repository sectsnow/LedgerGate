package app

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestClientIPCaptureAndSearch(t *testing.T) {
	a := testApp(t)
	const token = "sk-request-ip-test"
	if err := a.DB.Create(&APIKey{Name: "IP test", Enabled: true, Digest: digest(token)}).Error; err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name, remote, forwarded, want string
		trusted                       []string
	}{
		{"direct", "198.51.100.42", "203.0.113.8", "198.51.100.42", nil},
		{"ipv6", "2001:db8:0:0:1::7", "", "2001:db8::1:0:0:7", nil},
		{"mapped", "::ffff:192.0.2.9", "", "192.0.2.9", nil},
		{"proxy", "10.0.0.2", "198.51.100.42, 10.0.0.3", "198.51.100.42", []string{"10.0.0.0/24"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a.trustedProxies = scenario.trusted
			h := a.Router()
			for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models/test:generateContent"} {
				req := httptest.NewRequest("POST", path, strings.NewReader("{"))
				req.RemoteAddr = net.JoinHostPort(scenario.remote, "1234")
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("X-Forwarded-For", scenario.forwarded)
				req.Header.Set("X-Real-IP", "203.0.113.9")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != 400 {
					t.Fatal(w.Code, w.Body.String())
				}
				log := latestRequestForTest(t, a)
				if log.ClientIP != scenario.want {
					t.Fatalf("%s: got %q, want %q", path, log.ClientIP, scenario.want)
				}
			}
		})
	}
	h := a.Router()
	cookie := loginForTest(t, h)
	for _, endpoint := range []string{"requests", "request-summaries"} {
		w := call(h, "GET", "/api/"+endpoint+"?q=198.51.100.42&state=failed", "", cookie)
		var result struct {
			Items []RequestLog
			Total int
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 8 {
			t.Fatal(w.Code, w.Body.String())
		}
		for _, row := range result.Items {
			if row.ClientIP != "198.51.100.42" {
				t.Fatal("IP search returned another client", row.ClientIP)
			}
		}
	}
}

func TestRequestClientIPPersistenceAndUpgrade(t *testing.T) {
	config := Config{DataDir: t.TempDir(), AdminPassword: "test-password-12345"}
	a, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	legacy := RequestLog{RequestID: "legacy-without-ip", Status: 200}
	trace := a.beginRequestTrace(&legacy)
	if err := a.finishRequestTrace(trace, &legacy); err != nil {
		t.Fatal(err)
	}
	// 在隔离测试库中还原升级前的表结构。
	if err := a.DB.Exec("DROP INDEX IF EXISTS idx_request_summaries_client_ip").Error; err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"request_logs", "request_summaries"} {
		if err := a.DB.Exec("ALTER TABLE " + table + " DROP COLUMN client_ip").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	log := RequestLog{RequestID: "new-with-ip", ClientIP: "2001:db8::42", Status: http.StatusOK}
	trace = a.beginRequestTrace(&log)
	if err := a.finishRequestTrace(trace, &log); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	h := a.Router()
	cookie := loginForTest(t, h)
	for _, expected := range []RequestLog{legacy, log} {
		w := call(h, "GET", fmt.Sprintf("/api/request-summaries/%d", expected.ID), "", cookie)
		var result struct{ Request RequestLog }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Request.ClientIP != expected.ClientIP {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := call(h, "GET", "/api/request-summaries?q=2001:DB8::42", "", cookie)
	var result struct {
		Items []RequestLog
		Total int
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 1 || result.Items[0].ClientIP != log.ClientIP {
		t.Fatal(w.Code, w.Body.String())
	}
}

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type geoIPTransport func(*http.Request) (*http.Response, error)

func (f geoIPTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGeoIPUpdateSchedule(t *testing.T) {
	last := time.Date(2026, 11, 30, 9, 30, 0, 0, usageDay(time.Now()).Location())
	options := RuntimeOptions{GeoIPUpdateDays: 7, GeoIPUpdateTime: "04:00"}
	task := SyncTask{StartedAt: &last}
	if next := nextGeoIPUpdate(options, task, &last, last); next.Format(time.RFC3339) != "2026-12-07T04:00:00+08:00" {
		t.Fatal(next)
	}
	task.Error = "failed"
	if next := nextGeoIPUpdate(options, task, nil, last); next.Format(time.RFC3339) != "2026-12-01T04:00:00+08:00" {
		t.Fatal(next)
	}
	options.GeoIPUpdateDays = 0
	if nextGeoIPUpdate(options, task, nil, last) != nil {
		t.Fatal("disabled task is due")
	}
	options.GeoIPUpdateDays = 7
	if next := nextGeoIPUpdate(options, SyncTask{}, nil, last); !next.Equal(last) {
		t.Fatal("missing database is not immediately due")
	}
}

func TestGeoIPScheduleUpgradeAndPersistence(t *testing.T) {
	config := Config{DataDir: t.TempDir(), AdminPassword: "test-password-12345"}
	a, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if a != nil {
			a.Close()
		}
	})
	for _, column := range []string{"geo_ip_update_days", "geo_ip_update_time"} {
		if err := a.DB.Exec("ALTER TABLE settings DROP COLUMN " + column).Error; err != nil {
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
	if options := a.runtimeOptions(); options.GeoIPUpdateDays != 7 || options.GeoIPUpdateTime != "04:00" {
		t.Fatal("upgrade did not apply weekly default", options)
	}
	h := a.Router()
	if w := call(h, "PUT", "/api/geoip", `{"update_days":0,"update_time":"23:30"}`, loginForTest(t, h)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if status := a.readGeoIPStatus(); status.UpdateDays != 0 || status.UpdateTime != "23:30" || status.NextUpdateAt != nil {
		t.Fatal("saved plan changed after restart", status)
	}
}

func TestGeoIPUpdateValidationAndAtomicReplacement(t *testing.T) {
	a := testApp(t)
	fixture, err := os.ReadFile("testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	data, length := fixture, int64(len(fixture))
	a.client.Transport = geoIPTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != geoIPDownloadURL && r.URL.Hostname() != "release-assets.githubusercontent.com" {
			t.Fatal("wrong download source", r.URL)
		}
		if r.URL.Hostname() == "github.com" {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://release-assets.githubusercontent.com/test.mmdb"}}, Body: io.NopCloser(bytes.NewReader(nil)), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: length, Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
	})
	if options := a.runtimeOptions(); options.GeoIPUpdateDays != 7 || options.GeoIPUpdateTime != "04:00" {
		t.Fatal("wrong defaults", options)
	}
	a.syncGeoIPDatabase(context.Background())
	status := a.readGeoIPStatus()
	if !status.Available || status.Updating || status.Task.LastSuccessAt == nil || status.NextUpdateAt == nil {
		t.Fatal(status)
	}
	if calls.Load() != 2 {
		t.Fatal("redirect was not followed", calls.Load())
	}
	a.syncGeoIPDatabase(context.Background())
	if calls.Load() != 2 {
		t.Fatal("update repeated before deadline")
	}
	path := filepath.Join(a.dataDir, geoIPDatabaseFile)
	for _, invalid := range [][]byte{[]byte("<html>not a database</html>"), fixture[:len(fixture)/2], bytes.ReplaceAll(fixture, []byte("GeoIP2-City"), []byte("GeoIP2-ASN!"))} {
		data, length = invalid, int64(len(invalid))
		if err := a.downloadGeoIPDatabase(context.Background()); err == nil {
			t.Fatal("accepted invalid download")
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, fixture) {
			t.Fatal("failed update replaced original database", err)
		}
	}
	data, length = fixture, geoIPDownloadLimit+1
	if err := a.downloadGeoIPDatabase(context.Background()); err == nil {
		t.Fatal("oversized download accepted")
	}
	if files, _ := filepath.Glob(filepath.Join(a.dataDir, ".geoip-download-*")); len(files) != 0 {
		t.Fatal("temporary downloads leaked", files)
	}
	length = int64(len(fixture))
	if err := a.downloadGeoIPDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status := a.readGeoIPStatus(); status.Task.Error != "" || status.Task.Summary != "已是镜像提供的最新数据库" {
		t.Fatal(status)
	}
	for _, address := range []string{"http://github.com/test", "https://evil.example/test"} {
		u, _ := url.Parse(address)
		if geoIPRedirect(&http.Request{URL: u}, nil) == nil {
			t.Fatal("untrusted redirect accepted")
		}
	}
}

func TestGeoIPConcurrentUpdatesAndAdminAPI(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	for _, endpoint := range []struct{ method, path string }{{"GET", "/api/geoip"}, {"PUT", "/api/geoip"}, {"POST", "/api/geoip/update"}} {
		if w := call(h, endpoint.method, endpoint.path, "{}", ""); w.Code != 401 {
			t.Fatal("GeoIP API is not protected", w.Code)
		}
	}
	cookie := loginForTest(t, h)
	w := call(h, "PUT", "/api/geoip", `{"update_days":3,"update_time":"02:15"}`, cookie)
	var status geoIPStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.UpdateDays != 3 || status.UpdateTime != "02:15" {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, body := range []string{`{"update_days":-1,"update_time":"04:00"}`, `{"update_days":91,"update_time":"04:00"}`, `{"update_days":7,"update_time":"25:00"}`, `{}`} {
		if w := call(h, "PUT", "/api/geoip", body, cookie); w.Code != 400 {
			t.Fatal("invalid plan accepted", w.Code)
		}
	}
	req := httptest.NewRequest("POST", "/api/geoip/update", nil)
	req.Header.Set("Cookie", cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("manual update accepted without CSRF header", w.Code)
	}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	a.client.Transport = geoIPTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return nil, errors.New("fixture download failed")
	})
	go func() { done <- a.downloadGeoIPDatabase(context.Background()) }()
	<-started
	if status := a.readGeoIPStatus(); !status.Updating {
		t.Fatal("active update not reported")
	}
	if w := call(h, "POST", "/api/geoip/update", "{}", cookie); w.Code != 409 {
		t.Fatal("parallel update accepted", w.Code)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("failed download reported success")
	}
	if status := a.readGeoIPStatus(); status.Updating || status.Task.Error == "" {
		t.Fatal("failed update did not finish", status)
	}
	if w := call(h, "PUT", "/api/geoip", `{"update_days":0,"update_time":"04:00"}`, cookie); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if status := a.readGeoIPStatus(); status.NextUpdateAt != nil {
		t.Fatal("auto update was not disabled")
	}
}

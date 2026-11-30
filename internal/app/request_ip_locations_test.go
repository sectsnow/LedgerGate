package app

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRequestIPLocationsPrivateValidationAndAccess(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	const path = "/api/requests/ip-locations"
	if response := call(h, "POST", path, `{"ips":["10.0.0.51"]}`, ""); response.Code != 401 {
		t.Fatal("anonymous location lookup accepted", response.Code)
	}
	cookie := loginForTest(t, h)
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"ips":["10.0.0.51"]}`))
	req.Header.Set("Cookie", cookie)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	if response.Code != 403 {
		t.Fatal("location lookup bypassed CSRF protection", response.Code)
	}
	for _, body := range []string{
		`{}`, `{"ips":[]}`, `{"ips":["not-an-ip"]}`, `{"ips":["fe80::1%eth0"]}`, `{"ips":["10.0.0.0/24"]}`,
		jsonString(object{"ips": slices.Repeat([]string{"10.0.0.51"}, 201)}),
	} {
		if response := call(h, "POST", path, body, cookie); response.Code != 400 {
			t.Fatal("invalid input accepted", body, response.Code)
		}
	}
	response = call(h, "POST", path, `{"ips":["10.0.0.51","::ffff:10.0.0.51","fc00::1","127.0.0.1","fe80::1","0.0.0.0"]}`, cookie)
	var result struct {
		Items []requestIPLocation `json:"items"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Items) != 5 {
		t.Fatal(response.Code, response.Body.String())
	}
	for i, expected := range []string{"内网 IP", "内网 IP", "本机回环地址", "本地链路地址", "特殊用途地址"} {
		if result.Items[i].Location != expected {
			t.Fatal(result.Items[i])
		}
	}
	if result.Items[0].IP != "10.0.0.51" {
		t.Fatal("mapped IP not normalized", result.Items[0])
	}
	response = call(h, "POST", path, `{"ips":["81.2.69.142"]}`, cookie)
	if response.Code != 503 || !strings.Contains(response.Body.String(), "GeoIP") {
		t.Fatal("missing db hidden", response.Code, response.Body.String())
	}
}

func TestRequestIPLocationsCityDatabase(t *testing.T) {
	a := testApp(t)
	fixture, err := os.ReadFile("testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.dataDir, geoIPDatabaseFile), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	h := a.Router()
	cookie := loginForTest(t, h)
	response := call(h, "POST", "/api/requests/ip-locations", `{"ips":["81.2.69.142","175.16.199.1","203.0.113.8","2001:250::1","175.16.199.1"]}`, cookie)
	var result struct {
		Items []requestIPLocation `json:"items"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Items) != 4 {
		t.Fatal(response.Code, response.Body.String())
	}
	for i, expected := range []string{"英国", "中国 / 吉林", "未识别地区", "中国"} {
		if !strings.HasPrefix(result.Items[i].Location, expected) {
			t.Fatalf("location mismatch: %+v, expected %s", result.Items[i], expected)
		}
	}
	if err := os.WriteFile(filepath.Join(a.dataDir, geoIPDatabaseFile), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	response = call(h, "POST", "/api/requests/ip-locations", `{"ips":["81.2.69.142"]}`, cookie)
	if response.Code != 503 {
		t.Fatal("corrupt db hidden", response.Code, response.Body.String())
	}
}

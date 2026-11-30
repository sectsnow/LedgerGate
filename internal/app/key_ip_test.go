package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestChinaProvinceISOCodes(t *testing.T) {
	if len(chinaProvinceISO) != len(chinaRegions) {
		t.Fatal("incomplete province mapping")
	}
	for iso, legacy := range chinaProvinceISO {
		if chinaProvinceCode(iso) != legacy || chinaProvinceCode(legacy) != legacy {
			t.Fatal("province mapping", iso, legacy)
		}
		mode := "allow"
		input := keyInput{IPMode: &mode, IPRegions: []string{"CN-" + iso}}
		if err := input.validateIPRules(); err != nil || input.IPRegions[0] != "CN-"+legacy {
			t.Fatal("ISO province input", iso, err)
		}
	}
	data, err := os.ReadFile("testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	// 将合成测试库的两字节省份字符串替换为现代代码，不改变编码长度。
	modern := bytes.ReplaceAll(data, []byte{0x42, '2', '2'}, []byte{0x42, 'G', 'D'})
	if bytes.Equal(data, modern) {
		t.Fatal("province fixture was not replaced")
	}
	a := &App{dataDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(a.dataDir, geoIPDatabaseFile), modern, 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/v1/models", nil)
	c.Request.RemoteAddr = "175.16.199.1:1234"
	if !a.checkKeyIP(c, APIKey{IPMode: "allow", IPRegions: []string{"CN-44"}}) {
		t.Fatal("modern database did not match existing province rule", w.Body.String())
	}
}

func TestKeyIPRegionChoices(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	if response := call(h, "GET", "/api/keys/regions", "", ""); response.Code != 401 {
		t.Fatal("region choices require admin login", response.Code)
	}
	response := call(h, "GET", "/api/keys/regions", "", loginForTest(t, h))
	var choices struct {
		Countries []string                      `json:"countries"`
		Provinces []struct{ Code, Name string } `json:"provinces"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &choices) != nil {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, code := range []string{"CN", "US", "HK", "MO", "TW"} {
		if !slices.Contains(choices.Countries, code) {
			t.Fatal("missing region", code)
		}
	}
	regions := slices.Clone(choices.Countries)
	if len(choices.Provinces) != len(chinaRegions) {
		t.Fatal("incomplete province options")
	}
	for _, province := range choices.Provinces {
		if province.Code != "CN-"+chinaRegions[province.Name] {
			t.Fatal("province option differs from validator", province)
		}
		regions = append(regions, province.Code)
	}
	mode := "allow"
	input := keyInput{IPMode: &mode, IPRegions: regions}
	if err := input.validateIPRules(); err != nil {
		t.Fatal("picker returned invalid options", err)
	}
}

func TestKeyIPRestrictions(t *testing.T) {
	if validateTrustedProxies([]string{"not-an-address"}) == nil || validateTrustedProxies([]string{"192.0.2.0/24", "2001:db8::1"}) != nil {
		t.Fatal("invalid proxy validation")
	}
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	response := call(h, "POST", "/api/keys", `{"name":"restricted","ip_mode":"allow","ip_ranges":["192.0.2.0/24"],"ip_regions":["吉林"]}`, cookie)
	var created struct {
		Key   APIKey `json:"key"`
		Token string `json:"token"`
	}
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &created) != nil {
		t.Fatal(response.Code, response.Body.String())
	}
	if len(created.Key.IPRegions) != 1 || created.Key.IPRegions[0] != "CN-22" {
		t.Fatal(created.Key.IPRegions)
	}
	request := func(handler interface {
		ServeHTTP(http.ResponseWriter, *http.Request)
	}, addr, forwarded, path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = net.JoinHostPort(addr, "1234")
		req.Header.Set("Authorization", "Bearer "+created.Token)
		req.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	if got := request(h, "198.51.100.5", "192.0.2.1", "/v1/models"); got != 503 {
		t.Fatalf("untrusted proxy or missing db: %d", got)
	}
	if got := request(h, "192.0.2.5", "", "/v1beta/models"); got != 200 {
		t.Fatalf("IP match: %d", got)
	}
	bytes, err := os.ReadFile("testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(a.dataDir, "GeoIP-City.mmdb"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		ip, path string
		want     int
	}{{"175.16.199.1", "/v1/models", 200}, {"81.2.69.142", "/v1beta/models", 403}, {"203.0.113.1", "/v1/models", 403}} {
		if got := request(h, scenario.ip, "", scenario.path); got != scenario.want {
			t.Errorf("%s: got %d want %d", scenario.ip, got, scenario.want)
		}
	}
	// Old clients that omit the new fields must not remove existing restrictions.
	response = call(h, "PUT", fmt.Sprintf("/api/keys/%d", created.Key.ID), `{"name":"renamed"}`, cookie)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var stored APIKey
	if err := a.DB.First(&stored, created.Key.ID).Error; err != nil || stored.IPMode != "allow" {
		t.Fatal(stored, err)
	}
	response = call(h, "PUT", fmt.Sprintf("/api/keys/%d", created.Key.ID), `{"name":"renamed","ip_mode":"deny","ip_ranges":["192.0.2.0/24"],"ip_regions":["吉林"]}`, cookie)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if got := request(h, "175.16.199.1", "", "/v1/models"); got != 403 {
		t.Fatal("province deny", got)
	}
	if got := request(h, "81.2.69.142", "", "/v1/models"); got != 200 {
		t.Fatal("other country", got)
	}
	if got := request(h, "192.0.2.5", "", "/v1/models"); got != 403 {
		t.Fatal("IP deny", got)
	}
	if got := request(h, "2001:250::1", "", "/v1/models"); got != 403 {
		t.Fatal("unknown province must fail closed", got)
	}
	response = call(h, "PUT", fmt.Sprintf("/api/keys/%d", created.Key.ID), `{"name":"renamed","ip_mode":"deny","ip_regions":["GB"]}`, cookie)
	if response.Code != 200 || request(h, "81.2.69.142", "", "/v1/models") != 403 || request(h, "175.16.199.1", "", "/v1/models") != 200 {
		t.Fatal("country rule failed", response.Code, response.Body.String())
	}
	response = call(h, "PUT", fmt.Sprintf("/api/keys/%d", created.Key.ID), `{"name":"renamed","ip_mode":"deny","ip_ranges":["192.0.2.0/24"]}`, cookie)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	a.trustedProxies = []string{"198.51.100.5"}
	trusted := a.Router()
	if got := request(trusted, "198.51.100.5", "192.0.2.5", "/v1/models"); got != 403 {
		t.Fatal("trusted proxy did not resolve client", got)
	}
	for _, input := range []string{`{"name":"x","ip_mode":"allow"}`, `{"name":"x","ip_mode":"deny","ip_ranges":["bad"]}`, `{"name":"x","ip_mode":"allow","ip_regions":["CN-99"]}`, `{"name":"x","ip_mode":"allow","ip_regions":["ZZ"]}`} {
		if got := call(h, "POST", "/api/keys", input, cookie); got.Code != 400 {
			t.Fatal("accepted invalid rule", input, got.Code)
		}
	}
}

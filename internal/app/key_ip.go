package app

import (
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/oschwald/maxminddb-golang"
	"golang.org/x/text/language"
)

var chinaRegions = map[string]string{
	"北京": "11", "天津": "12", "河北": "13", "山西": "14", "内蒙古": "15", "辽宁": "21", "吉林": "22", "黑龙江": "23", "上海": "31", "江苏": "32", "浙江": "33", "安徽": "34", "福建": "35", "江西": "36", "山东": "37", "河南": "41", "湖北": "42", "湖南": "43", "广东": "44", "广西": "45", "海南": "46", "重庆": "50", "四川": "51", "贵州": "52", "云南": "53", "西藏": "54", "陕西": "61", "甘肃": "62", "青海": "63", "宁夏": "64", "新疆": "65",
}

var chinaProvinceISO = map[string]string{
	"BJ": "11", "TJ": "12", "HE": "13", "SX": "14", "NM": "15", "LN": "21", "JL": "22", "HL": "23", "SH": "31", "JS": "32", "ZJ": "33", "AH": "34", "FJ": "35", "JX": "36", "SD": "37", "HA": "41", "HB": "42", "HN": "43", "GD": "44", "GX": "45", "HI": "46", "CQ": "50", "SC": "51", "GZ": "52", "YN": "53", "XZ": "54", "SN": "61", "GS": "62", "QH": "63", "NX": "64", "XJ": "65",
}

// 同时兼容旧库数字省份代码和新版 ISO 字母代码，保持已保存规则不变。
func chinaProvinceCode(code string) string {
	if legacy, ok := chinaProvinceISO[code]; ok {
		return legacy
	}
	if slices.Contains(mapValues(chinaRegions), code) {
		return code
	}
	return ""
}

func (a *App) keyIPRegions(c *gin.Context) {
	countries := []string{}
	for _, region := range language.Supported.Regions() {
		code := region.String()
		if !region.IsCountry() || len(code) != 2 || region.Canonicalize() != region || region.ISO3() == "ZZZ" {
			continue
		}
		// 已拆分的历史地区没有单一替代代码，CLDR 仍保留这些条目。
		if slices.Contains([]string{"CS", "FQ", "NT", "PC", "SU", "YU"}, code) {
			continue
		}
		countries = append(countries, code)
	}
	type province struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	provinces := []province{}
	for name, code := range chinaRegions {
		provinces = append(provinces, province{Code: "CN-" + code, Name: name})
	}
	slices.SortFunc(provinces, func(a, b province) int { return strings.Compare(a.Code, b.Code) })
	c.JSON(200, gin.H{"countries": countries, "provinces": provinces})
}

func validateTrustedProxies(proxies []string) error {
	if err := gin.New().SetTrustedProxies(proxies); err != nil {
		return errors.New("可信反向代理地址或网段无效")
	}
	return nil
}

func (input *keyInput) validateIPRules() error {
	if input.IPMode == nil {
		if len(input.IPRanges)+len(input.IPRegions) != 0 {
			return errors.New("请指定 IP 限制模式")
		}
		return nil
	}
	if *input.IPMode != "" && *input.IPMode != "allow" && *input.IPMode != "deny" || len(input.IPRanges) > 500 || len(input.IPRegions) > 300 {
		return errors.New("IP 限制模式或规则数量无效")
	}
	if *input.IPMode == "" {
		input.IPRanges, input.IPRegions = nil, nil
		return nil
	}
	if len(input.IPRanges)+len(input.IPRegions) == 0 {
		return errors.New("启用 IP 限制时请至少填写一条规则")
	}
	for i, raw := range input.IPRanges {
		raw = strings.TrimSpace(raw)
		if addr, err := netip.ParseAddr(raw); err == nil && addr.Zone() == "" {
			input.IPRanges[i] = addr.Unmap().String()
		} else if prefix, err := netip.ParsePrefix(raw); err == nil && !prefix.Addr().Is4In6() {
			input.IPRanges[i] = prefix.Masked().String()
		} else {
			return errors.New("IP 地址或 CIDR 网段无效")
		}
	}
	for i, raw := range input.IPRegions {
		raw = strings.TrimSpace(raw)
		if code, ok := map[string]string{"香港": "HK", "澳门": "MO", "台湾": "TW"}[raw]; ok {
			raw = code
		} else if code, ok := chinaRegions[raw]; ok {
			raw = "CN-" + code
		} else {
			raw = strings.ToUpper(raw)
		}
		if strings.HasPrefix(raw, "CN-") {
			code := chinaProvinceCode(strings.TrimPrefix(raw, "CN-"))
			if code == "" {
				return errors.New("中国省份代码无效")
			}
			raw = "CN-" + code
		} else {
			if _, err := language.ParseRegion(raw); err != nil || len(raw) != 2 || raw == "ZZ" {
				return errors.New("区域请输入有效的国家或地区两位代码，或中国省份名称")
			}
		}
		input.IPRegions[i] = raw
	}
	return nil
}

func mapValues(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func (a *App) checkKeyIP(c *gin.Context, key APIKey) bool {
	if code, reason := a.keyIPFailure(c.ClientIP(), key); code != 0 {
		a.rejectGateway(c, key, code, reason)
		return false
	}
	return true
}

func (a *App) keyIPFailure(clientIP string, key APIKey) (int, string) {
	if key.IPMode == "" {
		return 0, ""
	}
	if key.IPMode != "allow" && key.IPMode != "deny" {
		return 403, "密钥 IP 限制配置无效"
	}
	ip, err := netip.ParseAddr(clientIP)
	if err != nil {
		return 403, "无法识别客户端 IP"
	}
	ip = ip.Unmap()
	matched := false
	for _, rule := range key.IPRanges {
		if addr, err := netip.ParseAddr(rule); err == nil && addr.Unmap() == ip {
			matched = true
			break
		}
		if prefix, err := netip.ParsePrefix(rule); err == nil && prefix.Contains(ip) {
			matched = true
			break
		}
	}
	if !matched && len(key.IPRegions) > 0 {
		db, err := maxminddb.Open(filepath.Join(a.dataDir, geoIPDatabaseFile))
		if err != nil {
			return 503, "IP 归属地数据库不可用"
		}
		var location struct {
			Country struct {
				Code string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
			Subdivisions []struct {
				Code string `maxminddb:"iso_code"`
			} `maxminddb:"subdivisions"`
		}
		err = db.Lookup(net.IP(ip.AsSlice()), &location)
		db.Close()
		if err != nil || location.Country.Code == "" {
			return 403, "无法识别 IP 归属地"
		}
		matched = slices.Contains(key.IPRegions, location.Country.Code)
		if !matched && location.Country.Code == "CN" {
			hasProvince := false
			for _, subdivision := range location.Subdivisions {
				code := chinaProvinceCode(subdivision.Code)
				if code != "" {
					hasProvince = true
				}
				if code != "" && slices.Contains(key.IPRegions, "CN-"+code) {
					matched = true
					break
				}
			}
			if !matched && !hasProvince && slices.ContainsFunc(key.IPRegions, func(region string) bool { return strings.HasPrefix(region, "CN-") }) {
				return 403, "无法识别 IP 所在省份"
			}
		}
	}
	if (key.IPMode == "allow") != matched {
		return 403, "客户端 IP 不符合密钥访问限制"
	}
	return 0, ""
}

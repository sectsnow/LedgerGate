package app

import (
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/oschwald/maxminddb-golang"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

type requestIPLocation struct {
	IP       string `json:"ip"`
	Location string `json:"location"`
}

type geoIPPlace struct {
	Code  string            `maxminddb:"iso_code"`
	Names map[string]string `maxminddb:"names"`
}

func geoIPPlaceName(place geoIPPlace) string {
	if name := place.Names["zh-CN"]; name != "" {
		return name
	}
	return place.Names["en"]
}

func (a *App) requestIPLocations(c *gin.Context) {
	var input struct {
		IPs []string `json:"ips"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.IPs) == 0 || len(input.IPs) > 200 {
		fail(c, 400, "每次请选择 1–200 个 IP")
		return
	}
	ips := []netip.Addr{}
	for _, raw := range input.IPs {
		ip, err := netip.ParseAddr(raw)
		if err != nil || ip.Zone() != "" {
			fail(c, 400, "请求 IP 格式无效")
			return
		}
		ip = ip.Unmap()
		if !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
	}
	var db *maxminddb.Reader
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	items := make([]requestIPLocation, 0, len(ips))
	for _, ip := range ips {
		item := requestIPLocation{IP: ip.String()}
		switch {
		case ip.IsPrivate():
			item.Location = "内网 IP"
		case ip.IsLoopback():
			item.Location = "本机回环地址"
		case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
			item.Location = "本地链路地址"
		case !ip.IsGlobalUnicast():
			item.Location = "特殊用途地址"
		default:
			if db == nil {
				var err error
				db, err = maxminddb.Open(filepath.Join(a.dataDir, geoIPDatabaseFile))
				if err != nil {
					fail(c, 503, "GeoIP 城市数据库不可用，请先在运行参数中下载或更新")
					return
				}
			}
			var record struct {
				Country      geoIPPlace   `maxminddb:"country"`
				Subdivisions []geoIPPlace `maxminddb:"subdivisions"`
				City         geoIPPlace   `maxminddb:"city"`
			}
			if err := db.Lookup(net.IP(ip.AsSlice()), &record); err != nil {
				fail(c, 503, "IP 地区查询失败，请检查 GeoIP 数据库")
				return
			}
			parts := []string{}
			country := geoIPPlaceName(record.Country)
			if region, err := language.ParseRegion(record.Country.Code); err == nil && record.Country.Code != "" {
				country = display.SimplifiedChinese.Regions().Name(region)
			}
			if country != "" {
				parts = append(parts, country)
			}
			for _, subdivision := range record.Subdivisions {
				name := geoIPPlaceName(subdivision)
				if record.Country.Code == "CN" {
					for label, code := range chinaRegions {
						if code == subdivision.Code {
							name = label
							break
						}
					}
				}
				if name != "" && !slices.Contains(parts, name) {
					parts = append(parts, name)
				}
			}
			if city := geoIPPlaceName(record.City); city != "" && !slices.Contains(parts, city) {
				parts = append(parts, city)
			}
			item.Location = strings.Join(parts, " / ")
			if item.Location == "" {
				item.Location = "未识别地区"
			}
		}
		items = append(items, item)
	}
	c.JSON(200, gin.H{"items": items})
}

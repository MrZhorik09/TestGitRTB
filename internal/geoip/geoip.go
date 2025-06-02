package geoip

import (
	"net"

	"github.com/oschwald/maxminddb-golang"
)

// GeoIPRecord отражает структуру записи из MaxMind DB (only ISOCode).
type GeoIPRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// GeoIPService оборачивает maxminddb.Reader и даёт возможность получить ISOCode.
type GeoIPService struct {
	db *maxminddb.Reader
}

// NewGeoIPService открывает файл MMDB по указанному пути.
func NewGeoIPService(dbPath string) (*GeoIPService, error) {
	reader, err := maxminddb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	return &GeoIPService{db: reader}, nil
}

// Close закрывает maxminddb.Reader (если нужно).
func (g *GeoIPService) Close() {
	if g.db != nil {
		g.db.Close()
	}
}

// GetCountryISO возвращает двухбуквенный ISO-код страны по IP-строке.
// Если IP некорректен или ошибка при Lookup, вернётся пустая строка.
func (g *GeoIPService) GetCountryISO(ipStr string) (string, error) {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return "", nil
	}
	var rec GeoIPRecord
	if err := g.db.Lookup(ip, &rec); err != nil {
		return "", err
	}
	return rec.Country.ISOCode, nil
}

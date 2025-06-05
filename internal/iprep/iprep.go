package iprep

import (
	"net"

	"github.com/oschwald/maxminddb-golang"
)

// Record соответствует схеме GeoIP2 Anonymous IP.
type Record struct {
	IsAnonymous       bool `maxminddb:"is_anonymous"`
	IsPublicProxy     bool `maxminddb:"is_public_proxy"`
	IsTorExitNode     bool `maxminddb:"is_tor_exit_node"`
	IsHostingProvider bool `maxminddb:"is_hosting_provider"`
	IsVPN             bool `maxminddb:"is_anonymous_vpn"`
	IsResidentialVPN  bool `maxminddb:"is_residential_proxy"`
}

// Service даёт метод IsBad для IP-адресов.
type Service struct {
	db *maxminddb.Reader
}

// New открывает mmdb-файл.
func New(dbPath string) (*Service, error) {
	reader, err := maxminddb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	return &Service{db: reader}, nil
}

// Close закрывает базу.
func (s *Service) Close() { s.db.Close() }

// IsBad возвращает (true, причина) если IP относится к Tor/VPN/Proxy.
func (s *Service) IsBad(ipStr string) (bool, string) {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return true, "bad-ip-format"
	}
	var rec Record
	if err := s.db.Lookup(ip, &rec); err != nil {
		return false, "lookup-error"
	}
	switch {
	case rec.IsTorExitNode:
		return true, "tor-exit"
	case rec.IsPublicProxy:
		return true, "public-proxy"
	case rec.IsAnonymous || rec.IsVPN || rec.IsHostingProvider || rec.IsResidentialVPN:
		return true, "anonymous-ip"
	default:
		return false, ""
	}
}

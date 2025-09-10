package config

type ServerConfig struct {
	Addr             string             `yaml:"addr"`               // ":8080"
	RequestTimeoutMs int                `yaml:"request_timeout_ms"` // 80..120 мс
	LogBids          bool               `yaml:"log_bids"`           // вкл/выкл подробных логов
	AllowCurrencies  []string           `yaml:"allow_currencies"`   // ["USD","RUB"]
	BaseCurrency     string             `yaml:"base_currency"`      // "USD"
	FXRates          map[string]float64 `yaml:"fx_rates"`           // {"RUB":0.011,"USD":1}
	PublicBaseURL    string             `yaml:"public_base_url"`    // "https://mediator.example.com"
}

type DSPFilters struct {
	OS []string `yaml:"os"` // глобальный whitelist OS: ["Android","iOS"] и т.п.
}

type TTLConfig struct {
	RateWindow int `yaml:"rate_window"` // сек для AF-лимита
	ImpTTL     int `yaml:"imp_ttl"`     // сек TTL ключей IMP
	ClkTTL     int `yaml:"clk_ttl"`     // сек TTL ключей CLK
}

type RedisConfig struct {
	Addr     string    `yaml:"addr"`
	DB       int       `yaml:"db"`
	Password string    `yaml:"password"`
	TTL      TTLConfig `yaml:"ttl_sec"`
}

type ClickHouseConfig struct {
	Addr     string `yaml:"addr"` // "tcp://host:9000"
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Database string `yaml:"database"`
}

type DSPConfig struct {
	Name      string `yaml:"name"`
	Endpoint  string `yaml:"endpoint"`
	TimeoutMs int    `yaml:"timeout_ms"`
}

type AntiFraudConfig struct {
	IPRatePerMinute  int  `yaml:"ip_rate_per_minute"` // лимит /мин на /bid
	BlockBotUA       bool `yaml:"block_bot_ua"`
	BlockAnonymousIP bool `yaml:"block_anonymous_ip"`
}

type DataFiles struct {
	GeoIPDB       string `yaml:"geoip_db"`        // путь к Country.mmdb
	AnonymousIPDB string `yaml:"anonymous_ip_db"` // путь к GeoIP2-Anonymous-IP.mmdb
}

type Config struct {
	Server     ServerConfig     `yaml:"server"`
	DSPFilters DSPFilters       `yaml:"dsp_filters"`
	Redis      RedisConfig      `yaml:"redis"`
	ClickHouse ClickHouseConfig `yaml:"clickhouse"`
	AntiFraud  AntiFraudConfig  `yaml:"antifraud"`
	Data       DataFiles        `yaml:"data"`
	DSP        []DSPConfig      `yaml:"dsp"`
}

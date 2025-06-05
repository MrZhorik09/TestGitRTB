package config

import (
	"io/ioutil"

	"gopkg.in/yaml.v3"
)

// -------- YAML-конфигурация --------

// Config описывает весь YAML-файл.
type Config struct {
	Server struct {
		Port int `yaml:"port"`
	} `yaml:"server"`

	GeoIPDatabase       string `yaml:"geoip_db"`        // GeoLite2 для страны
	AnonymousIPDatabase string `yaml:"anonymous_ip_db"` // GeoIP2 Anonymous-IP

	// Redis
	Redis struct {
		Addr     string `yaml:"addr"`
		DB       int    `yaml:"db"`
		Password string `yaml:"password"`
	} `yaml:"redis"`

	// Параметры антифрода
	AntiFraud struct {
		IPRatePerMinute  int  `yaml:"ip_rate_per_minute"`
		BlockBotUA       bool `yaml:"block_bot_ua"`
		BlockAnonymousIP bool `yaml:"block_anonymous_ip"`
	} `yaml:"antifraud"`

	// DSP-список
	DSPs []DSPConfig `yaml:"dsp"`
}

// DSPConfig — один DSP и его фильтры.
type DSPConfig struct {
	Name     string     `yaml:"name"`
	Endpoint string     `yaml:"endpoint"`
	Filters  DSPFilters `yaml:"filters"`
}

// DSPFilters — условия участия DSP.
type DSPFilters struct {
	Countries   []string `yaml:"countries"`
	DeviceTypes []string `yaml:"device_types"`
}

// LoadConfig читает YAML и заполняет Config.
func LoadConfig(path string) (*Config, error) {
	data, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

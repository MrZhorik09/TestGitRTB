package config

import (
	"io/ioutil"

	"gopkg.in/yaml.v3"
)

// Config описывает весь YAML-файл конфигурации.
type Config struct {
	Server struct {
		Port int `yaml:"port"`
	} `yaml:"server"`

	GeoIPDatabase string      `yaml:"geoip_db"`
	DSPs          []DSPConfig `yaml:"dsp"`
}

// DSPConfig описывает один DSP и его фильтры.
type DSPConfig struct {
	Name     string     `yaml:"name"`
	Endpoint string     `yaml:"endpoint"`
	Filters  DSPFilters `yaml:"filters"`
}

// DSPFilters — фильтры для DSP (список стран и типов устройств).
type DSPFilters struct {
	Countries   []string `yaml:"countries"`
	DeviceTypes []string `yaml:"device_types"`
}

// LoadConfig читает указанный YAML-файл и разворачивает его в Config.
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

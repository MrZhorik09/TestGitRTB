package conf

import (
	"io/ioutil"
	"log"
	"strings"
	"sync"
	"time"
)

type Config struct {
	blocklist    map[string]struct{}
	dspEndpoints []string
	blocklistMux sync.RWMutex
	dspMux       sync.RWMutex
}

func NewConfig() *Config {
	cfg := &Config{
		blocklist:    make(map[string]struct{}),
		dspEndpoints: []string{},
	}
	cfg.Load()
	go cfg.refresh()
	return cfg
}

func (c *Config) Load() {
	c.loadBlocklist()
	c.loadDSPs()
}

func (c *Config) IsBlocked(sspID string) bool {
	c.blocklistMux.RLock()
	defer c.blocklistMux.RUnlock()
	_, ok := c.blocklist[sspID]
	return ok
}

func (c *Config) GetDSPs() []string {
	c.dspMux.RLock()
	defer c.dspMux.RUnlock()
	return append([]string(nil), c.dspEndpoints...)
}

func (c *Config) loadBlocklist() {
	data, err := ioutil.ReadFile("config/ssp_blocklist.conf")
	if err != nil {
		log.Println("Error reading blocklist:", err)
		return
	}

	newBlocklist := make(map[string]struct{})
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			newBlocklist[line] = struct{}{}
		}
	}

	c.blocklistMux.Lock()
	c.blocklist = newBlocklist
	c.blocklistMux.Unlock()
}

func (c *Config) loadDSPs() {
	data, err := ioutil.ReadFile("config/dsp.conf")
	if err != nil {
		log.Println("Error reading DSP config:", err)
		return
	}

	var endpoints []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			endpoints = append(endpoints, line)
		}
	}

	c.dspMux.Lock()
	c.dspEndpoints = endpoints
	c.dspMux.Unlock()
}

func (c *Config) refresh() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			c.Load()
			log.Println("Configs reloaded")
		}
	}
}

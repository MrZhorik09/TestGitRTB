package main

import (
	"flag"
	"log"
	"os"

	"gopkg.in/yaml.v3"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/server"
)

var configPath = flag.String("config", "config.yaml", "path to config file")

func main() {
	flag.Parse()

	data, err := os.ReadFile(*configPath)
	if err != nil {
		log.Fatalf("read config: %v", err)
	}

	var cfg config.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		log.Fatalf("parse config: %v", err)
	}

	log.Printf("starting RTB exchange server...")
	if err := server.Run(&cfg); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
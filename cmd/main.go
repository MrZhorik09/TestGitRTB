package main

import (
	"log"
	"net/http"

	"rtbbridge/internal/api"
	"rtbbridge/internal/conf"
)

func main() {
	cfg := conf.NewConfig()
	// for i in range()
	// TODO:
	http.HandleFunc("/bid", api.NewHandler(cfg))
	log.Println("Starting server on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

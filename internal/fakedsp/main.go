package main

import (
	"encoding/json"
	"flag"
	"log"
	"math/rand"
	"net/http"
	"time"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

var port = flag.String("port", ":18081", "listen address")
var cur = flag.String("cur", "USD", "currency (USD|RUB|EUR)")
var mult = flag.Float64("mult", 1.0, "multiplier for price")

func main() {
	flag.Parse()
	rand.Seed(time.Now().UnixNano())

	http.HandleFunc("/bid", func(w http.ResponseWriter, r *http.Request) {
		var req openrtb.OpenRTBRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = r.Body.Close()

		impid := "imp-1"
		if len(req.Imp) > 0 {
			impid = req.Imp[0].ID
		}

		price := (0.3 + rand.Float64()*0.7) * (*mult) // 0.3..1.0 * mult

		resp := openrtb.BidResponse{
			ID:    req.ID,
			Cur:   *cur, // можно ставить "EUR" чтобы проверить фильтрацию
			BidID: "bid-" + *port,
			SeatBid: []openrtb.SeatBid{{
				Bid: []openrtb.Bid{{
					ID: "b1", ImpID: impid, Price: price,
					AdM:  `<html><body><a href="https://example.org/">Buy</a></body></html>`,
					NURL: "https://dsp-win.example/win?x=1",
				}},
			}},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	log.Printf("fake dsp %s cur=%s mult=%.2f", *port, *cur, *mult)
	log.Fatal(http.ListenAndServe(*port, nil))
}

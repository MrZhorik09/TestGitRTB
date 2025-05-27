package api

import (
	"context"
	"encoding/json"
	"io/ioutil"
	"log"
	"net/http"
	"rtbbridge/internal/conf"
	"rtbbridge/internal/model"
	"strings"
	"sync"
	"time"
)

var httpClient = &http.Client{Timeout: 25 * time.Millisecond}

func NewHandler(cfg *conf.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		startTime := time.Now()
		log.Printf("Received request at %s", startTime.Format(time.RFC3339Nano))

		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := ioutil.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Error reading request body", http.StatusBadRequest)
			return
		}

		var bidRequest model.BidRequest
		if err := json.Unmarshal(body, &bidRequest); err != nil {
			http.Error(w, "Invalid JSON format", http.StatusBadRequest)
			return
		}

		if cfg.IsBlocked(bidRequest.Source.SSPID) {
			http.Error(w, "SSP blocked", http.StatusForbidden)
			return
		}

		dspList := cfg.GetDSPs()

		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Millisecond)
		defer cancel()

		respCh := make(chan *model.BidResponse, len(dspList))
		var wg sync.WaitGroup

		for _, dsp := range dspList {
			wg.Add(1)
			go func(url string) {
				defer wg.Done()
				req, _ := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(string(body)))
				req.Header.Set("Content-Type", "application/json")

				resp, err := httpClient.Do(req)
				if err != nil {
					return
				}
				defer resp.Body.Close()

				var bidResp model.BidResponse
				if err := json.NewDecoder(resp.Body).Decode(&bidResp); err != nil {
					return
				}

				select {
				case respCh <- &bidResp:
				case <-ctx.Done():
				}
			}(dsp)
		}

		go func() {
			wg.Wait()
			close(respCh)
		}()

		var maxBid *model.BidResponse
		for bidResp := range respCh {
			if bidResp != nil && (maxBid == nil || bidResp.Bid.Price > maxBid.Bid.Price) {
				maxBid = bidResp
			}
		}

		if maxBid != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(maxBid)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}

		log.Printf("Request processed in %v", time.Since(startTime))
	}
}

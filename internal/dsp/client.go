package dsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	cfg "gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

type DSPResult struct {
	DSP     cfg.DSPConfig
	BidResp openrtb.BidResponse
	Err     error
}

var transport = &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	MaxIdleConns:        512,
	MaxIdleConnsPerHost: 128,
	IdleConnTimeout:     30 * time.Second,
	DialContext: (&net.Dialer{
		Timeout:   25 * time.Millisecond,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	TLSHandshakeTimeout:   25 * time.Millisecond,
	ExpectContinueTimeout: 0,
	DisableCompression:    true,
}

func SendBids(ctx context.Context, rawJSON []byte, dsps []cfg.DSPConfig) []DSPResult {
	results := make([]DSPResult, len(dsps))
	if len(dsps) == 0 {
		return results
	}

	client := &http.Client{Transport: transport, Timeout: 50 * time.Millisecond}
	
	// Launch all goroutines at once for maximum parallelism
	done := make(chan int, len(dsps))
	for i, d := range dsps {
		go func(ix int, dsp cfg.DSPConfig) {
			results[ix].DSP = dsp
			
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, dsp.Endpoint, bytes.NewReader(rawJSON))
			if err != nil {
				results[ix].Err = fmt.Errorf("req %s: %w", dsp.Name, err)
				done <- ix
				return
			}
			req.Header.Set("Content-Type", "application/json")

			resp, err := client.Do(req)
			if err != nil {
				results[ix].Err = fmt.Errorf("call %s: %w", dsp.Name, err)
				done <- ix
				return
			}
			defer resp.Body.Close()
			
			if resp.StatusCode != http.StatusOK {
				results[ix].Err = fmt.Errorf("status %s: %d", dsp.Name, resp.StatusCode)
				done <- ix
				return
			}
			
			if err := json.NewDecoder(resp.Body).Decode(&results[ix].BidResp); err != nil {
				results[ix].Err = fmt.Errorf("decode %s: %w", dsp.Name, err)
				done <- ix
				return
			}
			
			done <- ix
		}(i, d)
	}
	
	// Wait for all goroutines to complete
	for i := 0; i < len(dsps); i++ {
		<-done
	}
	
	return results
}

package dsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"sync"
	"time"

	cfg "gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

// DSPResult объединяет DSPConfig (из config) и ответ BidResponse/ошибку.
type DSPResult struct {
	DSP     cfg.DSPConfig
	BidResp openrtb.BidResponse
	Err     error
}

// SendBids параллельно отправляет один и тот же OpenRTB-запрос (rawJSON) всем DSP,
// прошедшим фильтрацию, и возвращает срез DSPResult в том же порядке, что и входящий список.
func SendBids(ctx context.Context, rawJSON []byte, dsps []cfg.DSPConfig) []DSPResult {
	client := &http.Client{
		Timeout: 500 * time.Millisecond,
	}

	results := make([]DSPResult, len(dsps))
	var wg sync.WaitGroup

	for i, dsp := range dsps {
		wg.Add(1)
		go func(i int, dsp cfg.DSPConfig) {
			defer wg.Done()
			results[i].DSP = dsp

			req, err := http.NewRequestWithContext(ctx, http.MethodPost, dsp.Endpoint, bytes.NewReader(rawJSON))
			if err != nil {
				results[i].Err = fmt.Errorf("error forming request to DSP %s: %w", dsp.Name, err)
				return
			}
			req.Header.Set("Content-Type", "application/json")

			resp, err := client.Do(req)
			if err != nil {
				results[i].Err = fmt.Errorf("error calling DSP %s: %w", dsp.Name, err)
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				results[i].Err = fmt.Errorf("unexpected status code from DSP %s: %d", dsp.Name, resp.StatusCode)
				return
			}

			body, err := ioutil.ReadAll(resp.Body)
			if err != nil {
				results[i].Err = fmt.Errorf("error reading response from DSP %s: %w", dsp.Name, err)
				return
			}

			var bidResp openrtb.BidResponse
			if err := json.Unmarshal(body, &bidResp); err != nil {
				results[i].Err = fmt.Errorf("error unmarshalling JSON from DSP %s: %w", dsp.Name, err)
				return
			}

			results[i].BidResp = bidResp
		}(i, dsp)
	}

	wg.Wait()
	return results
}

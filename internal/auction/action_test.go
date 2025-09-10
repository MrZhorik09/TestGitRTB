package auction

import (
	"testing"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

func res(name, cur string, price float64) openrtb.DSPResult {
	return openrtb.DSPResult{
		DSP: openrtb.DSPConfig{Name: name},
		BidResp: openrtb.BidResponse{
			Cur:     cur,
			SeatBid: []openrtb.SeatBid{{Bid: []openrtb.Bid{{ID: "b1", ImpID: "imp-1", Price: price}}}},
			BidID:   "bid-" + name,
		},
	}
}

func TestSecondPriceAndFloor(t *testing.T) {
	results := []openrtb.DSPResult{
		res("A", "USD", 0.60),
		res("B", "USD", 0.80),
		res("C", "EUR", 1.50), // будет отброшен
	}

	imp := openrtb.Impression{ID: "imp-1", BidFloor: 0.50, BidFloorCur: "USD"}
	fx := map[string]float64{"USD": 1, "RUB": 0.011}
	allow := map[string]bool{"USD": true, "RUB": true} // EUR нет

	win, name := FindWinnerSecondPrice(results, imp, "USD", fx, allow)
	if name != "B" {
		t.Fatalf("winner want B, got %s", name)
	}
	// second price => цена победителя == 0.60 (вторая по величине)
	if got, want := win.Price, 0.60; (got - want) > 1e-9 {
		t.Fatalf("clearing want %.2f, got %.2f", want, got)
	}
}

func TestRUBConversion(t *testing.T) {
	results := []openrtb.DSPResult{
		res("A", "RUB", 100.0), // 100 RUB * 0.011 = 1.1 USD
		res("B", "USD", 0.90),
	}
	imp := openrtb.Impression{ID: "imp-1", BidFloor: 0.5, BidFloorCur: "USD"}
	fx := map[string]float64{"USD": 1, "RUB": 0.01}
	allow := map[string]bool{"USD": true, "RUB": true}

	win, name := FindWinnerSecondPrice(results, imp, "USD", fx, allow)
	if name != "A" {
		t.Fatalf("winner want A, got %s", name)
	}
	// second price = max(0.90, floor 0.5) = 0.90
	if got, want := win.Price, 0.90; (got - want) > 1e-9 {
		t.Fatalf("clearing want %.2f, got %.2f", want, got)
	}
}

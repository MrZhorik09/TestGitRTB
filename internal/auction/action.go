package auction

import (
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

// FindHighestBid перебирает результаты из DSP и выбирает победителя по самой высокой цене.
// Если ни у кого нет ставки (или все Err != nil), возвращает пустой Bid и пустую строку.
func FindHighestBid(results []openrtb.DSPResult) (openrtb.Bid, string) {
	var winningBid openrtb.Bid
	var winnerName string

	for _, res := range results {
		if res.Err != nil {
			continue
		}
		if len(res.BidResp.SeatBid) == 0 || len(res.BidResp.SeatBid[0].Bid) == 0 {
			continue
		}
		bid := res.BidResp.SeatBid[0].Bid[0]
		if bid.Price > winningBid.Price {
			winningBid = bid
			winnerName = res.DSP.Name
		}
	}
	return winningBid, winnerName
}

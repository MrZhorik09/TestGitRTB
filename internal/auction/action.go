package auction

import (
	"sort"
	"strings"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
)

// ----- Простейший максимум (оставляем для совместимости сервера) -----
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

// ----- Вспомогательная конверсия валюты -----
func convert(price float64, cur, base string, fx map[string]float64) (float64, bool) {
	c := strings.ToUpper(cur)
	b := strings.ToUpper(base)
	if c == "" {
		c = b
	}
	if c == b {
		return price, true
	}
	rate, ok := fx[c]
	if !ok || rate <= 0 {
		return 0, false
	}
	return price * rate, true
}

// ----- Second-price с фильтрами валюты и bidfloor -----
func FindWinnerSecondPrice(
	results []openrtb.DSPResult,
	imp openrtb.Impression,
	baseCurrency string,
	fx map[string]float64, // например: {"USD":1,"RUB":0.011}
	allow map[string]bool, // whitelist валют: {"USD":true,"RUB":true}
) (openrtb.Bid, string) {

	// 1) bidfloor в базовой валюте
	floorCur := imp.BidFloorCur
	if floorCur == "" {
		floorCur = baseCurrency
	}
	floorBase := imp.BidFloor
	if strings.ToUpper(floorCur) != strings.ToUpper(baseCurrency) {
		if v, ok := convert(imp.BidFloor, floorCur, baseCurrency, fx); ok {
			floorBase = v
		} else {
			floorBase = 0
		}
	}

	// 2) собираем кандидатов (учитывая валюту и bidfloor)
	type cand struct {
		name      string
		bid       openrtb.Bid
		priceBase float64
	}
	var cs []cand

	for _, res := range results {
		if res.Err != nil {
			continue
		}
		if len(res.BidResp.SeatBid) == 0 || len(res.BidResp.SeatBid[0].Bid) == 0 {
			continue
		}
		cur := strings.ToUpper(res.BidResp.Cur)
		if cur == "" {
			cur = baseCurrency
		}
		if !allow[cur] {
			continue // например, EUR — выкидываем
		}

		b := res.BidResp.SeatBid[0].Bid[0]
		pb, ok := convert(b.Price, cur, baseCurrency, fx)
		if !ok {
			continue
		}
		if pb < floorBase {
			continue
		}
		cs = append(cs, cand{name: res.DSP.Name, bid: b, priceBase: pb})
	}

	if len(cs) == 0 {
		return openrtb.Bid{}, ""
	}

	// 3) сортируем по цене и применяем second-price
	sort.Slice(cs, func(i, j int) bool { return cs[i].priceBase > cs[j].priceBase })

	win := cs[0]
	clearing := win.priceBase
	if len(cs) >= 2 {
		second := cs[1].priceBase
		if second > floorBase {
			clearing = second
		} else {
			clearing = floorBase
		}
	}
	win.bid.Price = clearing // цена победителя = вторая цена (или floor)
	return win.bid, win.name
}

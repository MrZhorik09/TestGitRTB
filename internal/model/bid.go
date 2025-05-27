package model

type BidRequest struct {
	ID     string       `json:"id"`
	Imp    []Impression `json:"imp"`
	Device Device       `json:"device"`
	Source Source       `json:"source"`
}

type Impression struct {
	Format string `json:"format"`
}

type Device struct {
	Geo Geo `json:"geo"`
}

type Geo struct {
	Country string `json:"country"`
}

type Source struct {
	SSPID string `json:"sspid"`
}

type BidResponse struct {
	ID  string `json:"id"`
	Bid Bid    `json:"bid"`
}

type Bid struct {
	Price float64 `json:"price"`
	Adm   string  `json:"adm"`
}

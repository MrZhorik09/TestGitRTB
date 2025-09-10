package openrtb

// ---- Request ----

type OpenRTBRequest struct {
	ID     string       `json:"id"`
	Imp    []Impression `json:"imp,omitempty"`
	Device *Device      `json:"device,omitempty"`
	User   *User        `json:"user,omitempty"`
	App    *App         `json:"app,omitempty"`
	Site   *Site        `json:"site,omitempty"`
}

type Impression struct {
	ID          string  `json:"id"`
	BidFloor    float64 `json:"bidfloor,omitempty"`
	BidFloorCur string  `json:"bidfloorcur,omitempty"`
}

type Device struct {
	IP         string `json:"ip,omitempty"`
	IPv6       string `json:"ipv6,omitempty"`
	UA         string `json:"ua,omitempty"`
	DeviceType int    `json:"devicetype,omitempty"`
}

type User struct {
	ID string `json:"id,omitempty"`
}
type App struct {
	ID, Name string `json:"id,omitempty" json:"name,omitempty"`
}
type Site struct {
	ID, Domain string `json:"id,omitempty" json:"domain,omitempty"`
}

// ---- Response ----

type BidResponse struct {
	ID      string    `json:"id"`
	SeatBid []SeatBid `json:"seatbid,omitempty"`
	BidID   string    `json:"bidid,omitempty"`
	Cur     string    `json:"cur,omitempty"`
}

type SeatBid struct {
	Bid  []Bid  `json:"bid"`
	Seat string `json:"seat,omitempty"`
}

type Bid struct {
	ID    string  `json:"id,omitempty"`
	ImpID string  `json:"impid,omitempty"`
	Price float64 `json:"price"`
	AdM   string  `json:"adm,omitempty"`
	NURL  string  `json:"nurl,omitempty"`
}

// ---- Вспомогательные типы для обмена между пакетами ----

type DSPResult struct {
	DSP     DSPConfig
	BidResp BidResponse
	Err     error
}

// Упрощённый DSPConfig (чтобы не тянуть internal/config и не ловить циклический импорт)
type DSPConfig struct {
	Name     string
	Endpoint string
	Filters  struct {
		Countries   []string
		DeviceTypes []string
	}
}

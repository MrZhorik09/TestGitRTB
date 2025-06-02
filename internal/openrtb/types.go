package openrtb

// Здесь описаны только минимальные поля, нужные для работы.
// Структуры взяты из PDF :contentReference[oaicite:6]{index=6} (упрощённые OpenRTB).

type OpenRTBRequest struct {
	ID     string       `json:"id"`
	Imp    []Impression `json:"imp,omitempty"`
	Device *Device      `json:"device,omitempty"`
	User   *User        `json:"user,omitempty"`
	App    *App         `json:"app,omitempty"`
	Site   *Site        `json:"site,omitempty"`
}

type Impression struct {
	ID string `json:"id"`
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
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type Site struct {
	ID     string `json:"id,omitempty"`
	Domain string `json:"domain,omitempty"`
}

// --------------------------------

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

// DSPResult используется для сбора ответа от каждого DSP.
type DSPResult struct {
	DSP     DSPConfig
	BidResp BidResponse
	Err     error
}

// Повторяем DSPConfig здесь для удобства импорта в auction/dsp.
// Но можно просто импортировать из internal/config, если нужен полный тип:
// type DSPConfig = config.DSPConfig

type DSPConfig struct {
	Name     string
	Endpoint string
	Filters  struct {
		Countries   []string
		DeviceTypes []string
	}
}

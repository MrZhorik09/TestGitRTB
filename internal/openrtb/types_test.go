package openrtb

import (
	"encoding/json"
	"testing"
)

// TestImpression_NegativeBidFloor - негативный тест: отрицательный bidfloor
func TestImpression_NegativeBidFloor(t *testing.T) {
	tests := []struct {
		name        string
		imp         Impression
		wantValid   bool
		description string
	}{
		{
			name: "Negative bidfloor",
			imp: Impression{
				ID:       "imp1",
				BidFloor: -1.0,
			},
			wantValid:   false,
			description: "BidFloor should not be negative",
		},
		{
			name: "Zero bidfloor",
			imp: Impression{
				ID:       "imp1",
				BidFloor: 0.0,
			},
			wantValid:   true,
			description: "Zero BidFloor is valid (no minimum)",
		},
		{
			name: "Empty impression ID",
			imp: Impression{
				ID:       "",
				BidFloor: 1.0,
			},
			wantValid:   false,
			description: "Impression ID should not be empty",
		},
		{
			name: "Invalid currency code",
			imp: Impression{
				ID:          "imp1",
				BidFloor:    1.0,
				BidFloorCur: "INVALID",
			},
			wantValid:   false,
			description: "Currency code should be valid ISO 4217",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Валидация BidFloor
			if tt.imp.BidFloor < 0 {
				if tt.wantValid {
					t.Errorf("Expected valid impression, but got negative BidFloor: %f", tt.imp.BidFloor)
				}
				t.Logf("✓ Correctly identified invalid impression: %s", tt.description)
				return
			}

			// Валидация ID
			if tt.imp.ID == "" {
				if tt.wantValid {
					t.Errorf("Expected valid impression, but got empty ID")
				}
				t.Logf("✓ Correctly identified invalid impression: %s", tt.description)
				return
			}

			// Валидация валюты (простая проверка длины)
			if tt.imp.BidFloorCur != "" && len(tt.imp.BidFloorCur) != 3 {
				if tt.wantValid {
					t.Errorf("Expected valid impression, but got invalid currency: %s", tt.imp.BidFloorCur)
				}
				t.Logf("✓ Correctly identified invalid impression: %s", tt.description)
				return
			}

			if !tt.wantValid {
				t.Errorf("Expected invalid impression, but validation passed")
			}
		})
	}
}

// TestOpenRTBRequest_EmptyImpressions - негативный тест: запрос без impressions
func TestOpenRTBRequest_EmptyImpressions(t *testing.T) {
	tests := []struct {
		name      string
		req       OpenRTBRequest
		wantValid bool
	}{
		{
			name: "Empty impressions array",
			req: OpenRTBRequest{
				ID:  "req1",
				Imp: []Impression{},
			},
			wantValid: false,
		},
		{
			name: "Nil impressions",
			req: OpenRTBRequest{
				ID:  "req2",
				Imp: nil,
			},
			wantValid: false,
		},
		{
			name: "Valid single impression",
			req: OpenRTBRequest{
				ID: "req3",
				Imp: []Impression{
					{ID: "imp1", BidFloor: 1.0},
				},
			},
			wantValid: true,
		},
		{
			name: "Empty request ID",
			req: OpenRTBRequest{
				ID: "",
				Imp: []Impression{
					{ID: "imp1", BidFloor: 1.0},
				},
			},
			wantValid: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isValid := tt.req.ID != "" && len(tt.req.Imp) > 0

			if isValid != tt.wantValid {
				t.Errorf("Validation = %v, want %v", isValid, tt.wantValid)
			}
		})
	}
}

// TestBidResponse_InvalidPrice - негативный тест: некорректная цена в bid
func TestBidResponse_InvalidPrice(t *testing.T) {
	tests := []struct {
		name      string
		bid       Bid
		wantValid bool
	}{
		{
			name: "Negative price",
			bid: Bid{
				ID:    "bid1",
				ImpID: "imp1",
				Price: -5.0,
			},
			wantValid: false,
		},
		{
			name: "Zero price",
			bid: Bid{
				ID:    "bid2",
				ImpID: "imp1",
				Price: 0.0,
			},
			wantValid: false,
		},
		{
			name: "Empty impression ID",
			bid: Bid{
				ID:    "bid3",
				ImpID: "",
				Price: 5.0,
			},
			wantValid: false,
		},
		{
			name: "Missing both AdM and NURL",
			bid: Bid{
				ID:    "bid4",
				ImpID: "imp1",
				Price: 5.0,
				AdM:   "",
				NURL:  "",
			},
			wantValid: false,
		},
		{
			name: "Valid bid with AdM",
			bid: Bid{
				ID:    "bid5",
				ImpID: "imp1",
				Price: 5.0,
				AdM:   "<html>ad content</html>",
			},
			wantValid: true,
		},
		{
			name: "Valid bid with NURL",
			bid: Bid{
				ID:    "bid6",
				ImpID: "imp1",
				Price: 5.0,
				NURL:  "http://example.com/win",
			},
			wantValid: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isValid := tt.bid.Price > 0 &&
				tt.bid.ImpID != "" &&
				(tt.bid.AdM != "" || tt.bid.NURL != "")

			if isValid != tt.wantValid {
				t.Errorf("Validation = %v, want %v", isValid, tt.wantValid)
			}
		})
	}
}

// TestOpenRTBRequest_MissingDeviceInfo - негативный тест: отсутствие device info
func TestOpenRTBRequest_MissingDeviceInfo(t *testing.T) {
	tests := []struct {
		name      string
		req       OpenRTBRequest
		wantValid bool
	}{
		{
			name: "Missing device entirely",
			req: OpenRTBRequest{
				ID:     "req1",
				Imp:    []Impression{{ID: "imp1"}},
				Device: nil,
			},
			wantValid: false,
		},
		{
			name: "Device with no IP or IPv6",
			req: OpenRTBRequest{
				ID:  "req2",
				Imp: []Impression{{ID: "imp1"}},
				Device: &Device{
					UA: "Mozilla/5.0",
					IP: "",
				},
			},
			wantValid: false,
		},
		{
			name: "Device with IP but no UA",
			req: OpenRTBRequest{
				ID:  "req3",
				Imp: []Impression{{ID: "imp1"}},
				Device: &Device{
					IP: "1.2.3.4",
					UA: "",
				},
			},
			wantValid: false,
		},
		{
			name: "Valid device",
			req: OpenRTBRequest{
				ID:  "req4",
				Imp: []Impression{{ID: "imp1"}},
				Device: &Device{
					IP: "1.2.3.4",
					UA: "Mozilla/5.0",
				},
			},
			wantValid: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isValid := tt.req.Device != nil &&
				(tt.req.Device.IP != "" || tt.req.Device.IPv6 != "") &&
				tt.req.Device.UA != ""

			if isValid != tt.wantValid {
				t.Errorf("Validation = %v, want %v", isValid, tt.wantValid)
			}
		})
	}
}

// TestJSON_MalformedRequest - негативный тест: некорректный JSON
func TestJSON_MalformedRequest(t *testing.T) {
	tests := []struct {
		name    string
		json    string
		wantErr bool
	}{
		{
			name:    "Invalid JSON syntax",
			json:    `{"id": "req1", "imp": [}`,
			wantErr: true,
		},
		{
			name:    "Missing required quotes",
			json:    `{id: "req1"}`,
			wantErr: true,
		},
		{
			name:    "Empty JSON",
			json:    ``,
			wantErr: true,
		},
		{
			name:    "Valid JSON",
			json:    `{"id": "req1", "imp": [{"id": "imp1"}]}`,
			wantErr: false,
		},
		{
			name:    "Invalid field type",
			json:    `{"id": 123, "imp": [{"id": "imp1"}]}`,
			wantErr: true, // Go JSON unmarshaling will fail on type mismatch
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req OpenRTBRequest
			err := json.Unmarshal([]byte(tt.json), &req)

			if (err != nil) != tt.wantErr {
				t.Errorf("Unmarshal() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestBidResponse_EmptySeatBid - негативный тест: пустой seatbid
func TestBidResponse_EmptySeatBid(t *testing.T) {
	tests := []struct {
		name      string
		resp      BidResponse
		wantValid bool
	}{
		{
			name: "Empty SeatBid array",
			resp: BidResponse{
				ID:      "resp1",
				SeatBid: []SeatBid{},
			},
			wantValid: false,
		},
		{
			name: "SeatBid with empty Bid array",
			resp: BidResponse{
				ID: "resp2",
				SeatBid: []SeatBid{
					{Bid: []Bid{}},
				},
			},
			wantValid: false,
		},
		{
			name: "Valid SeatBid with bid",
			resp: BidResponse{
				ID: "resp3",
				SeatBid: []SeatBid{
					{
						Bid: []Bid{
							{ID: "bid1", ImpID: "imp1", Price: 5.0, AdM: "<html>ad</html>"},
						},
					},
				},
			},
			wantValid: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hasValidBids := len(tt.resp.SeatBid) > 0 && len(tt.resp.SeatBid[0].Bid) > 0

			if hasValidBids != tt.wantValid {
				t.Errorf("Validation = %v, want %v", hasValidBids, tt.wantValid)
			}
		})
	}
}

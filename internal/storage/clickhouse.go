package storage

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// UserEvent - событие пользователя
type UserEvent struct {
	EventTime   time.Time
	UserID      string
	EventType   string // "view", "click", "conversion", "sync"
	IP          string
	UserAgent   string
	Country     string
	OS          string
	DSPName     string
	ImpID       string
	CreativeID  string
	RequestID   string
}

// AuctionEvent - событие аукциона
type AuctionEvent struct {
	AuctionTime       time.Time
	RequestID         string
	SSPID             string
	SiteDomain        string
	DeviceIP          string
	Country           string
	OS                string
	BidFloor          float64
	BannerWidth       int32
	BannerHeight      int32
	WinnerDSP         string
	WinnerPrice       float64
	Currency          string
	DSPCount          int8
	ResponseTimeMs    int32
	AntifraudBlocked  bool
	AntifraudReason   string
}

// DSPResponse - ответ DSP
type DSPResponse struct {
	ResponseTime time.Time
	RequestID    string
	DSPName      string
	DSPEndpoint  string
	Price        float64
	Currency     string
	CreativeID   string
	BidID        string
	LatencyMs    int32
	Error        string
	Won          bool
}

// WinLog - лог выигрыша в аукционе
type WinLog struct {
	WinTime            time.Time
	RequestID          string
	AuctionID          string
	WinnerDSP          string
	WinnerBidID        string
	WinnerPrice        float64
	Currency           string
	BidFloor           float64
	SecondPrice        float64
	TotalBidders       int8
	ImpID              string
	CreativeID         string
	RevenueUSD         float64
	CostUSD            float64
	MarginUSD          float64
	DeviceIP           string
	UserAgent          string
	Country            string
	OS                 string
	SSPID              string
	SiteDomain         string
	AuctionDurationMs  int32
	ImpressionTracked  bool
	ClickTracked       bool
	ConversionTracked  bool
}

// BidHistory - история ставки
type BidHistory struct {
	BidTime           time.Time
	RequestID         string
	ImpID             string
	DSPName           string
	DSPEndpoint       string
	BidID             string
	BidPrice          float64
	Currency          string
	CreativeID        string
	BidFloor          float64
	WinningPrice      float64
	Won               bool
	LossReason        string
	LatencyMs         int32
	ResponseSizeBytes int32
	ErrorCode         string
	ErrorMessage      string
	DeviceIP          string
	Country           string
	OS                string
	SiteDomain        string
}

// ParticipantLog - лог активности участника
type ParticipantLog struct {
	LogTime          time.Time
	ParticipantType  string
	ParticipantID    string
	ParticipantName  string
	ActionType       string
	RequestID        string
	StatusCode       int16
	ResponseTimeMs   int32
	ErrorMessage     string
	ErrorCount       int32
	QPS              float64
	SuccessRate      float64
	AvgLatencyMs     int32
	HealthStatus     string
	Metadata         string
}

// ClickHouseStorage - хранилище для ClickHouse с батчингом
type ClickHouseStorage struct {
	conn driver.Conn

	userEventsBatch    []UserEvent
	auctionEventsBatch []AuctionEvent
	dspResponsesBatch  []DSPResponse
	winLogsBatch       []WinLog
	bidHistoryBatch    []BidHistory
	participantLogsBatch []ParticipantLog

	userEventsMu    sync.Mutex
	auctionEventsMu sync.Mutex
	dspResponsesMu  sync.Mutex
	winLogsMu       sync.Mutex
	bidHistoryMu    sync.Mutex
	participantLogsMu sync.Mutex

	batchSize       int
	flushInterval   time.Duration
	stopChan        chan struct{}
	wg              sync.WaitGroup
}

// NewClickHouseStorage создаёт новое хранилище с батчингом
func NewClickHouseStorage(addr, user, password, database string, batchSize int, flushInterval time.Duration) (*ClickHouseStorage, error) {
	opts := &clickhouse.Options{
		Addr: []string{addr},
		Auth: clickhouse.Auth{
			Database: database,
			Username: user,
			Password: password,
		},
		Settings: clickhouse.Settings{
			"max_execution_time": 60,
		},
		DialTimeout:      5 * time.Second,
		MaxOpenConns:     10,
		MaxIdleConns:     5,
		ConnMaxLifetime:  time.Hour,
		ConnOpenStrategy: clickhouse.ConnOpenInOrder,
	}

	// Включаем TLS для Yandex Cloud
	if strings.Contains(addr, "mdb.yandexcloud.net") || strings.Contains(addr, ":9440") {
		opts.TLS = &tls.Config{
			InsecureSkipVerify: true, // Пропускаем проверку сертификата для Yandex Cloud
		}
		log.Printf("ClickHouse TLS enabled for Yandex Cloud")
	}

	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("clickhouse connect: %w", err)
	}

	// Проверка соединения
	if err := conn.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("clickhouse ping: %w", err)
	}

	s := &ClickHouseStorage{
		conn:                 conn,
		userEventsBatch:      make([]UserEvent, 0, batchSize),
		auctionEventsBatch:   make([]AuctionEvent, 0, batchSize),
		dspResponsesBatch:    make([]DSPResponse, 0, batchSize),
		winLogsBatch:         make([]WinLog, 0, batchSize),
		bidHistoryBatch:      make([]BidHistory, 0, batchSize),
		participantLogsBatch: make([]ParticipantLog, 0, batchSize),
		batchSize:            batchSize,
		flushInterval:        flushInterval,
		stopChan:             make(chan struct{}),
	}

	// Запуск периодического флаша
	s.wg.Add(1)
	go s.periodicFlush()

	log.Printf("ClickHouse storage initialized: addr=%s db=%s batch_size=%d flush_interval=%v", addr, database, batchSize, flushInterval)
	return s, nil
}

// AddUserEvent добавляет пользовательское событие в батч
func (s *ClickHouseStorage) AddUserEvent(evt UserEvent) {
	s.userEventsMu.Lock()
	s.userEventsBatch = append(s.userEventsBatch, evt)
	shouldFlush := len(s.userEventsBatch) >= s.batchSize
	s.userEventsMu.Unlock()

	if shouldFlush {
		s.flushUserEvents()
	}
}

// AddAuctionEvent добавляет событие аукциона в батч
func (s *ClickHouseStorage) AddAuctionEvent(evt AuctionEvent) {
	s.auctionEventsMu.Lock()
	s.auctionEventsBatch = append(s.auctionEventsBatch, evt)
	shouldFlush := len(s.auctionEventsBatch) >= s.batchSize
	s.auctionEventsMu.Unlock()

	if shouldFlush {
		s.flushAuctionEvents()
	}
}

// AddDSPResponse добавляет ответ DSP в батч
func (s *ClickHouseStorage) AddDSPResponse(resp DSPResponse) {
	s.dspResponsesMu.Lock()
	s.dspResponsesBatch = append(s.dspResponsesBatch, resp)
	shouldFlush := len(s.dspResponsesBatch) >= s.batchSize
	s.dspResponsesMu.Unlock()

	if shouldFlush {
		s.flushDSPResponses()
	}
}

// periodicFlush периодически сбрасывает батчи
func (s *ClickHouseStorage) periodicFlush() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.flushUserEvents()
			s.flushAuctionEvents()
			s.flushDSPResponses()
			s.flushWinLogs()
			s.flushBidHistory()
			s.flushParticipantLogs()
		case <-s.stopChan:
			// Финальный флаш перед выходом
			s.flushUserEvents()
			s.flushAuctionEvents()
			s.flushDSPResponses()
			s.flushWinLogs()
			s.flushBidHistory()
			s.flushParticipantLogs()
			return
		}
	}
}

// flushUserEvents сбрасывает батч пользовательских событий
func (s *ClickHouseStorage) flushUserEvents() {
	s.userEventsMu.Lock()
	if len(s.userEventsBatch) == 0 {
		s.userEventsMu.Unlock()
		return
	}
	batch := s.userEventsBatch
	s.userEventsBatch = make([]UserEvent, 0, s.batchSize)
	s.userEventsMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.user_events")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch user_events: %v", err)
		return
	}

	for _, evt := range batch {
		err := b.Append(
			evt.EventTime,
			evt.EventTime.Truncate(24*time.Hour),
			evt.UserID,
			evt.EventType,
			evt.IP,
			evt.UserAgent,
			evt.Country,
			evt.OS,
			evt.DSPName,
			evt.ImpID,
			evt.CreativeID,
			evt.RequestID,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append user_event: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send user_events batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d user events to ClickHouse", len(batch))
	}
}

// flushAuctionEvents сбрасывает батч торговых событий
func (s *ClickHouseStorage) flushAuctionEvents() {
	s.auctionEventsMu.Lock()
	if len(s.auctionEventsBatch) == 0 {
		s.auctionEventsMu.Unlock()
		return
	}
	batch := s.auctionEventsBatch
	s.auctionEventsBatch = make([]AuctionEvent, 0, s.batchSize)
	s.auctionEventsMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.auction_events")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch auction_events: %v", err)
		return
	}

	for _, evt := range batch {
		err := b.Append(
			evt.AuctionTime,
			evt.AuctionTime.Truncate(24*time.Hour),
			evt.RequestID,
			evt.SSPID,
			evt.SiteDomain,
			evt.DeviceIP,
			evt.Country,
			evt.OS,
			evt.BidFloor,
			evt.BannerWidth,
			evt.BannerHeight,
			evt.WinnerDSP,
			evt.WinnerPrice,
			evt.Currency,
			evt.DSPCount,
			evt.ResponseTimeMs,
			evt.AntifraudBlocked,
			evt.AntifraudReason,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append auction_event: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send auction_events batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d auction events to ClickHouse", len(batch))
	}
}

// flushDSPResponses сбрасывает батч ответов DSP
func (s *ClickHouseStorage) flushDSPResponses() {
	s.dspResponsesMu.Lock()
	if len(s.dspResponsesBatch) == 0 {
		s.dspResponsesMu.Unlock()
		return
	}
	batch := s.dspResponsesBatch
	s.dspResponsesBatch = make([]DSPResponse, 0, s.batchSize)
	s.dspResponsesMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.dsp_responses")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch dsp_responses: %v", err)
		return
	}

	for _, resp := range batch {
		err := b.Append(
			resp.ResponseTime,
			resp.ResponseTime.Truncate(24*time.Hour),
			resp.RequestID,
			resp.DSPName,
			resp.DSPEndpoint,
			resp.Price,
			resp.Currency,
			resp.CreativeID,
			resp.BidID,
			resp.LatencyMs,
			resp.Error,
			resp.Won,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append dsp_response: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send dsp_responses batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d DSP responses to ClickHouse", len(batch))
	}
}

// Close закрывает соединение и сбрасывает все батчи
func (s *ClickHouseStorage) Close() error {
	close(s.stopChan)
	s.wg.Wait()
	return s.conn.Close()
}

// GetConn возвращает соединение с ClickHouse для выполнения запросов
func (s *ClickHouseStorage) GetConn() driver.Conn {
	return s.conn
}

// AddWinLog добавляет лог выигрыша в батч
func (s *ClickHouseStorage) AddWinLog(log WinLog) {
	s.winLogsMu.Lock()
	s.winLogsBatch = append(s.winLogsBatch, log)
	shouldFlush := len(s.winLogsBatch) >= s.batchSize
	s.winLogsMu.Unlock()

	if shouldFlush {
		s.flushWinLogs()
	}
}

// AddBidHistory добавляет историю ставки в батч
func (s *ClickHouseStorage) AddBidHistory(bid BidHistory) {
	s.bidHistoryMu.Lock()
	s.bidHistoryBatch = append(s.bidHistoryBatch, bid)
	shouldFlush := len(s.bidHistoryBatch) >= s.batchSize
	s.bidHistoryMu.Unlock()

	if shouldFlush {
		s.flushBidHistory()
	}
}

// AddParticipantLog добавляет лог участника в батч
func (s *ClickHouseStorage) AddParticipantLog(log ParticipantLog) {
	s.participantLogsMu.Lock()
	s.participantLogsBatch = append(s.participantLogsBatch, log)
	shouldFlush := len(s.participantLogsBatch) >= s.batchSize
	s.participantLogsMu.Unlock()

	if shouldFlush {
		s.flushParticipantLogs()
	}
}

// flushWinLogs сбрасывает батч логов выигрышей
func (s *ClickHouseStorage) flushWinLogs() {
	s.winLogsMu.Lock()
	if len(s.winLogsBatch) == 0 {
		s.winLogsMu.Unlock()
		return
	}
	batch := s.winLogsBatch
	s.winLogsBatch = make([]WinLog, 0, s.batchSize)
	s.winLogsMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.win_logs")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch win_logs: %v", err)
		return
	}

	for _, w := range batch {
		err := b.Append(
			w.WinTime,
			w.WinTime.Truncate(24*time.Hour),
			w.RequestID,
			w.AuctionID,
			w.WinnerDSP,
			w.WinnerBidID,
			w.WinnerPrice,
			w.Currency,
			w.BidFloor,
			w.SecondPrice,
			w.TotalBidders,
			w.ImpID,
			w.CreativeID,
			w.RevenueUSD,
			w.CostUSD,
			w.MarginUSD,
			w.DeviceIP,
			w.UserAgent,
			w.Country,
			w.OS,
			w.SSPID,
			w.SiteDomain,
			w.AuctionDurationMs,
			w.ImpressionTracked,
			w.ClickTracked,
			w.ConversionTracked,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append win_log: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send win_logs batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d win logs to ClickHouse", len(batch))
	}
}

// flushBidHistory сбрасывает батч истории ставок
func (s *ClickHouseStorage) flushBidHistory() {
	s.bidHistoryMu.Lock()
	if len(s.bidHistoryBatch) == 0 {
		s.bidHistoryMu.Unlock()
		return
	}
	batch := s.bidHistoryBatch
	s.bidHistoryBatch = make([]BidHistory, 0, s.batchSize)
	s.bidHistoryMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.bid_history")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch bid_history: %v", err)
		return
	}

	for _, bid := range batch {
		err := b.Append(
			bid.BidTime,
			bid.BidTime.Truncate(24*time.Hour),
			bid.RequestID,
			bid.ImpID,
			bid.DSPName,
			bid.DSPEndpoint,
			bid.BidID,
			bid.BidPrice,
			bid.Currency,
			bid.CreativeID,
			bid.BidFloor,
			bid.WinningPrice,
			bid.Won,
			bid.LossReason,
			bid.LatencyMs,
			bid.ResponseSizeBytes,
			bid.ErrorCode,
			bid.ErrorMessage,
			bid.DeviceIP,
			bid.Country,
			bid.OS,
			bid.SiteDomain,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append bid_history: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send bid_history batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d bid history records to ClickHouse", len(batch))
	}
}

// flushParticipantLogs сбрасывает батч логов участников
func (s *ClickHouseStorage) flushParticipantLogs() {
	s.participantLogsMu.Lock()
	if len(s.participantLogsBatch) == 0 {
		s.participantLogsMu.Unlock()
		return
	}
	batch := s.participantLogsBatch
	s.participantLogsBatch = make([]ParticipantLog, 0, s.batchSize)
	s.participantLogsMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO rtb.participant_logs")
	if err != nil {
		log.Printf("ERROR: clickhouse prepare batch participant_logs: %v", err)
		return
	}

	for _, p := range batch {
		err := b.Append(
			p.LogTime,
			p.LogTime.Truncate(24*time.Hour),
			p.ParticipantType,
			p.ParticipantID,
			p.ParticipantName,
			p.ActionType,
			p.RequestID,
			p.StatusCode,
			p.ResponseTimeMs,
			p.ErrorMessage,
			p.ErrorCount,
			p.QPS,
			p.SuccessRate,
			p.AvgLatencyMs,
			p.HealthStatus,
			p.Metadata,
		)
		if err != nil {
			log.Printf("ERROR: clickhouse append participant_log: %v", err)
		}
	}

	if err := b.Send(); err != nil {
		log.Printf("ERROR: clickhouse send participant_logs batch (size=%d): %v", len(batch), err)
	} else {
		log.Printf("Flushed %d participant logs to ClickHouse", len(batch))
	}
}

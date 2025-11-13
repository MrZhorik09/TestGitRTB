package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/cache"
)

// HandleDSPList возвращает список всех DSP
// GET /api/dsps
func (s *RTBServer) HandleDSPList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Получить DSP из Redis (кеш)
	dsps, err := s.dspCache.GetActiveDSPs()
	if err != nil {
		http.Error(w, fmt.Sprintf("Error getting DSPs: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"dsps":  dsps,
		"count": len(dsps),
	})
}

// HandleDSPCRUD обрабатывает CRUD операции для DSP
// POST /api/dsp - Создать DSP
// PUT /api/dsp - Обновить DSP
// DELETE /api/dsp/{id} - Удалить DSP
func (s *RTBServer) HandleDSPCRUD(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleCreateDSP(w, r)
	case http.MethodPut:
		s.handleUpdateDSP(w, r)
	case http.MethodDelete:
		s.handleDeleteDSP(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleCreateDSP создает новый DSP
func (s *RTBServer) handleCreateDSP(w http.ResponseWriter, r *http.Request) {
	var dsp cache.DSP
	if err := json.NewDecoder(r.Body).Decode(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}

	// Валидация
	if dsp.ID == "" || dsp.Name == "" || dsp.Endpoint == "" {
		http.Error(w, "Required fields: id, name, endpoint", http.StatusBadRequest)
		return
	}

	// Шаг 1: Сохранить в ClickHouse
	fmt.Printf("📝 Создание DSP: %s (%s)\n", dsp.Name, dsp.ID)
	fmt.Println("  Шаг 1/2: Сохранение в ClickHouse...")

	if err := s.saveDSPToClickHouse(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Error saving to ClickHouse: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Сохранено в ClickHouse")

	// Шаг 2: Обновить Redis (перезагрузить из ClickHouse)
	fmt.Println("  Шаг 2/2: Обновление Redis кеша...")

	if err := s.dspCache.RefreshCache(); err != nil {
		http.Error(w, fmt.Sprintf("Error refreshing cache: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Redis кеш обновлён")

	fmt.Printf("✅ DSP %s успешно создан\n\n", dsp.ID)

	w.Header().Set("Content-Type", "application/json")
	w.WriteStatus(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "DSP created successfully",
		"dsp_id":  dsp.ID,
	})
}

// handleUpdateDSP обновляет существующий DSP
func (s *RTBServer) handleUpdateDSP(w http.ResponseWriter, r *http.Request) {
	var dsp cache.DSP
	if err := json.NewDecoder(r.Body).Decode(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}

	if dsp.ID == "" {
		http.Error(w, "DSP ID is required", http.StatusBadRequest)
		return
	}

	// Шаг 1: Обновить в ClickHouse
	fmt.Printf("🔄 Обновление DSP: %s (%s)\n", dsp.Name, dsp.ID)
	fmt.Println("  Шаг 1/2: Обновление в ClickHouse...")

	if err := s.updateDSPInClickHouse(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Error updating in ClickHouse: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Обновлено в ClickHouse")

	// Шаг 2: Обновить Redis (перезагрузить из ClickHouse)
	fmt.Println("  Шаг 2/2: Обновление Redis кеша...")

	if err := s.dspCache.RefreshCache(); err != nil {
		http.Error(w, fmt.Sprintf("Error refreshing cache: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Redis кеш обновлён")

	fmt.Printf("✅ DSP %s успешно обновлён\n\n", dsp.ID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "DSP updated successfully",
		"dsp_id":  dsp.ID,
	})
}

// handleDeleteDSP удаляет DSP
func (s *RTBServer) handleDeleteDSP(w http.ResponseWriter, r *http.Request) {
	// Получить ID из URL: /api/dsp/{id}
	pathParts := strings.Split(r.URL.Path, "/")
	if len(pathParts) < 4 {
		http.Error(w, "DSP ID is required in URL", http.StatusBadRequest)
		return
	}
	dspID := pathParts[3]

	// Шаг 1: Удалить из ClickHouse (или пометить как inactive)
	fmt.Printf("🗑️  Удаление DSP: %s\n", dspID)
	fmt.Println("  Шаг 1/2: Пометка как inactive в ClickHouse...")

	if err := s.deleteDSPFromClickHouse(dspID); err != nil {
		http.Error(w, fmt.Sprintf("Error deleting from ClickHouse: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Помечен как inactive в ClickHouse")

	// Шаг 2: Обновить Redis (перезагрузить из ClickHouse)
	fmt.Println("  Шаг 2/2: Обновление Redis кеша...")

	if err := s.dspCache.RefreshCache(); err != nil {
		http.Error(w, fmt.Sprintf("Error refreshing cache: %v", err), http.StatusInternalServerError)
		return
	}
	fmt.Println("  ✅ Redis кеш обновлён (DSP удалён из кеша)")

	fmt.Printf("✅ DSP %s успешно удалён\n\n", dspID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "DSP deleted successfully",
		"dsp_id":  dspID,
	})
}

// HandleRefreshCache принудительно обновляет Redis кеш
// POST /api/dsp/refresh
func (s *RTBServer) HandleRefreshCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	fmt.Println("🔄 Принудительное обновление Redis кеша...")

	if err := s.dspCache.RefreshCache(); err != nil {
		http.Error(w, fmt.Sprintf("Error refreshing cache: %v", err), http.StatusInternalServerError)
		return
	}

	fmt.Println("✅ Redis кеш успешно обновлён\n")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Cache refreshed successfully",
	})
}

// saveDSPToClickHouse сохраняет DSP в ClickHouse
func (s *RTBServer) saveDSPToClickHouse(dsp *cache.DSP) error {
	query := `
		INSERT INTO rtb.dsp_registry (
			id, name, endpoint, timeout_ms, status, priority, qps,
			auth_api_key, auth_type, geo_allowed_countries, device_types,
			floor_price, revenue_share, currency, daily_budget, max_concurrent
		) VALUES (
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?, ?
		)
	`

	_, err := s.clickhouse.Exec(query,
		dsp.ID,
		dsp.Name,
		dsp.Endpoint,
		dsp.TimeoutMS,
		dsp.Status,
		dsp.Priority,
		dsp.QPS,
		dsp.AuthAPIKey,
		dsp.AuthType,
		dsp.GeoAllowedCountries,
		dsp.DeviceTypes,
		dsp.FloorPrice,
		dsp.RevenueShare,
		dsp.Currency,
		dsp.DailyBudget,
		dsp.MaxConcurrent,
	)

	return err
}

// updateDSPInClickHouse обновляет DSP в ClickHouse
func (s *RTBServer) updateDSPInClickHouse(dsp *cache.DSP) error {
	query := `
		ALTER TABLE rtb.dsp_registry
		UPDATE
			name = ?,
			endpoint = ?,
			timeout_ms = ?,
			status = ?,
			priority = ?,
			qps = ?,
			auth_api_key = ?,
			auth_type = ?,
			geo_allowed_countries = ?,
			device_types = ?,
			floor_price = ?,
			revenue_share = ?,
			currency = ?,
			daily_budget = ?,
			max_concurrent = ?
		WHERE id = ?
	`

	_, err := s.clickhouse.Exec(query,
		dsp.Name,
		dsp.Endpoint,
		dsp.TimeoutMS,
		dsp.Status,
		dsp.Priority,
		dsp.QPS,
		dsp.AuthAPIKey,
		dsp.AuthType,
		dsp.GeoAllowedCountries,
		dsp.DeviceTypes,
		dsp.FloorPrice,
		dsp.RevenueShare,
		dsp.Currency,
		dsp.DailyBudget,
		dsp.MaxConcurrent,
		dsp.ID,
	)

	return err
}

// deleteDSPFromClickHouse помечает DSP как inactive
func (s *RTBServer) deleteDSPFromClickHouse(dspID string) error {
	query := `
		ALTER TABLE rtb.dsp_registry
		UPDATE status = 'inactive'
		WHERE id = ?
	`

	_, err := s.clickhouse.Exec(query, dspID)
	return err
}

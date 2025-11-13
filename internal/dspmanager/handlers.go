package dspmanager

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// RegisterHandlers регистрирует HTTP handlers для управления DSP
func (m *DSPManager) RegisterHandlers(mux *http.ServeMux) {
	// POST /admin/dsp - добавить новый DSP
	mux.HandleFunc("/admin/dsp", m.handleDSP)

	// GET /admin/dsp/list - список всех DSP
	mux.HandleFunc("/admin/dsp/list", m.handleListDSPs)

	// GET /admin/dsp/{id} - получить DSP по ID
	// PUT /admin/dsp/{id} - обновить DSP
	// DELETE /admin/dsp/{id} - удалить DSP
	mux.HandleFunc("/admin/dsp/", m.handleDSPByID)

	// GET /admin/dsp/{id}/health - проверить здоровье DSP
	mux.HandleFunc("/admin/dsp/health/", m.handleDSPHealth)

	// POST /admin/dsp/import - импортировать из config
	mux.HandleFunc("/admin/dsp/import", m.handleImport)
}

// handleDSP - POST /admin/dsp
func (m *DSPManager) handleDSP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var dsp DSPInfo
	if err := json.NewDecoder(r.Body).Decode(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}

	// Генерируем ID если не указан
	if dsp.ID == "" {
		dsp.ID = uuid.New().String()
	}

	if err := m.AddDSP(&dsp); err != nil {
		http.Error(w, fmt.Sprintf("Failed to add DSP: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"dsp":    dsp,
	})
}

// handleListDSPs - GET /admin/dsp/list
func (m *DSPManager) handleListDSPs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	statusFilter := r.URL.Query().Get("status")
	dsps := m.ListDSPs(statusFilter)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"count":  len(dsps),
		"dsps":   dsps,
	})
}

// handleDSPByID - GET/PUT/DELETE /admin/dsp/{id}
func (m *DSPManager) handleDSPByID(w http.ResponseWriter, r *http.Request) {
	// Извлекаем ID из URL
	path := strings.TrimPrefix(r.URL.Path, "/admin/dsp/")
	id := strings.TrimSuffix(path, "/")

	if id == "" {
		http.Error(w, "DSP ID is required", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		m.handleGetDSP(w, r, id)
	case http.MethodPut:
		m.handleUpdateDSP(w, r, id)
	case http.MethodDelete:
		m.handleDeleteDSP(w, r, id)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// handleGetDSP - GET /admin/dsp/{id}
func (m *DSPManager) handleGetDSP(w http.ResponseWriter, r *http.Request, id string) {
	dsp, err := m.GetDSP(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"dsp":    dsp,
	})
}

// handleUpdateDSP - PUT /admin/dsp/{id}
func (m *DSPManager) handleUpdateDSP(w http.ResponseWriter, r *http.Request, id string) {
	var updates map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}

	if err := m.UpdateDSP(id, updates); err != nil {
		http.Error(w, fmt.Sprintf("Failed to update DSP: %v", err), http.StatusInternalServerError)
		return
	}

	// Получаем обновлённый DSP
	dsp, _ := m.GetDSP(id)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"dsp":    dsp,
	})
}

// handleDeleteDSP - DELETE /admin/dsp/{id}
func (m *DSPManager) handleDeleteDSP(w http.ResponseWriter, r *http.Request, id string) {
	if err := m.DeleteDSP(id); err != nil {
		http.Error(w, fmt.Sprintf("Failed to delete DSP: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "success",
		"message": fmt.Sprintf("DSP %s deleted", id),
	})
}

// handleDSPHealth - GET /admin/dsp/health/{id}
func (m *DSPManager) handleDSPHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	// Извлекаем ID из URL
	path := strings.TrimPrefix(r.URL.Path, "/admin/dsp/health/")
	id := strings.TrimSuffix(path, "/")

	if id == "" {
		http.Error(w, "DSP ID is required", http.StatusBadRequest)
		return
	}

	dsp, err := m.GetDSP(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Простая проверка health - можно улучшить
	health := map[string]interface{}{
		"dsp_id":      dsp.ID,
		"name":        dsp.Name,
		"endpoint":    dsp.Endpoint,
		"status":      dsp.Status,
		"last_update": dsp.UpdatedAt,
	}

	// Можно добавить реальный пинг к DSP endpoint
	// Пока возвращаем базовую информацию

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"health": health,
	})
}

// handleImport - POST /admin/dsp/import
func (m *DSPManager) handleImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		DSPs []struct {
			Name      string `json:"name"`
			Endpoint  string `json:"endpoint"`
			TimeoutMs int    `json:"timeout_ms"`
		} `json:"dsps"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}

	imported := 0
	for _, dsp := range req.DSPs {
		dspInfo := &DSPInfo{
			ID:        uuid.New().String(),
			Name:      dsp.Name,
			Endpoint:  dsp.Endpoint,
			TimeoutMs: dsp.TimeoutMs,
			Status:    "active",
			Priority:  50,
			QPS:       1000,
			Tags:      []string{"imported"},
		}

		if err := m.AddDSP(dspInfo); err != nil {
			// Логируем ошибку, но продолжаем
			fmt.Printf("Failed to import DSP %s: %v\n", dsp.Name, err)
			continue
		}
		imported++
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":   "success",
		"imported": imported,
		"total":    len(req.DSPs),
	})
}

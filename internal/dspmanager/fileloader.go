package dspmanager

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DSPFileConfig структура для загрузки DSP из файла
type DSPFileConfig struct {
	ID          string   `json:"id" yaml:"id"`
	Name        string   `json:"name" yaml:"name"`
	Endpoint    string   `json:"endpoint" yaml:"endpoint"`
	TimeoutMs   int      `json:"timeout_ms" yaml:"timeout_ms"`
	Status      string   `json:"status" yaml:"status"`
	Priority    int      `json:"priority" yaml:"priority"`
	QPS         int      `json:"qps" yaml:"qps"`
	Tags        []string `json:"tags" yaml:"tags"`
	Description string   `json:"description" yaml:"description"`
}

// DSPFileList структура для загрузки списка DSP из файла
type DSPFileList struct {
	DSPs []DSPFileConfig `json:"dsps" yaml:"dsps"`
}

// LoadDSPsFromDirectory загружает все DSP из указанной директории
// Поддерживает файлы .json и .yaml/.yml
func (m *DSPManager) LoadDSPsFromDirectory(dirPath string) error {
	if dirPath == "" {
		return nil
	}

	// Проверяем, существует ли директория
	if _, err := os.Stat(dirPath); os.IsNotExist(err) {
		fmt.Printf("INFO: DSP directory %s does not exist, skipping auto-load\n", dirPath)
		return nil
	}

	// Читаем все файлы в директории
	files, err := ioutil.ReadDir(dirPath)
	if err != nil {
		return fmt.Errorf("failed to read directory %s: %w", dirPath, err)
	}

	loaded := 0
	for _, file := range files {
		if file.IsDir() {
			continue
		}

		filePath := filepath.Join(dirPath, file.Name())
		ext := strings.ToLower(filepath.Ext(file.Name()))

		// Поддерживаем только JSON и YAML файлы
		if ext != ".json" && ext != ".yaml" && ext != ".yml" {
			continue
		}

		fmt.Printf("Loading DSPs from file: %s\n", filePath)

		if err := m.LoadDSPsFromFile(filePath); err != nil {
			fmt.Printf("WARNING: failed to load DSPs from %s: %v\n", filePath, err)
			continue
		}

		loaded++
	}

	if loaded > 0 {
		fmt.Printf("Successfully loaded DSP configurations from %d files\n", loaded)
	}

	return nil
}

// LoadDSPsFromFile загружает DSP из одного файла
func (m *DSPManager) LoadDSPsFromFile(filePath string) error {
	data, err := ioutil.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(filePath))

	// Попробуем загрузить как список DSP
	var dspList DSPFileList
	var singleDSP DSPFileConfig

	if ext == ".json" {
		// Попробуем сначала как список
		if err := json.Unmarshal(data, &dspList); err == nil && len(dspList.DSPs) > 0 {
			return m.importDSPList(dspList.DSPs, filePath)
		}

		// Если не список, попробуем как одиночный DSP
		if err := json.Unmarshal(data, &singleDSP); err == nil && singleDSP.Name != "" {
			return m.importSingleDSP(singleDSP, filePath)
		}

		return fmt.Errorf("invalid JSON format")
	}

	if ext == ".yaml" || ext == ".yml" {
		// Попробуем сначала как список
		if err := yaml.Unmarshal(data, &dspList); err == nil && len(dspList.DSPs) > 0 {
			return m.importDSPList(dspList.DSPs, filePath)
		}

		// Если не список, попробуем как одиночный DSP
		if err := yaml.Unmarshal(data, &singleDSP); err == nil && singleDSP.Name != "" {
			return m.importSingleDSP(singleDSP, filePath)
		}

		return fmt.Errorf("invalid YAML format")
	}

	return fmt.Errorf("unsupported file format: %s", ext)
}

// importDSPList импортирует список DSP
func (m *DSPManager) importDSPList(dsps []DSPFileConfig, source string) error {
	imported := 0
	for _, dspConfig := range dsps {
		if err := m.importSingleDSP(dspConfig, source); err != nil {
			fmt.Printf("WARNING: failed to import DSP %s from %s: %v\n", dspConfig.Name, source, err)
			continue
		}
		imported++
	}

	fmt.Printf("Imported %d DSPs from %s\n", imported, source)
	return nil
}

// importSingleDSP импортирует один DSP
func (m *DSPManager) importSingleDSP(dspConfig DSPFileConfig, source string) error {
	// Валидация обязательных полей
	if dspConfig.Name == "" {
		return fmt.Errorf("DSP name is required")
	}
	if dspConfig.Endpoint == "" {
		return fmt.Errorf("DSP endpoint is required")
	}

	// Генерируем ID если не указан
	if dspConfig.ID == "" {
		// Используем имя файла + имя DSP для генерации стабильного ID
		baseName := filepath.Base(source)
		dspConfig.ID = fmt.Sprintf("file_%s_%s",
			strings.TrimSuffix(baseName, filepath.Ext(baseName)),
			sanitizeForID(dspConfig.Name))
	}

	// Проверяем, не существует ли уже DSP с таким ID
	if existing, err := m.GetDSP(dspConfig.ID); err == nil {
		// DSP уже существует - проверим, нужно ли обновить
		if existing.Name == dspConfig.Name &&
		   existing.Endpoint == dspConfig.Endpoint &&
		   existing.TimeoutMs == dspConfig.TimeoutMs {
			// Конфигурация не изменилась, пропускаем
			fmt.Printf("DSP %s already exists with same config, skipping\n", dspConfig.Name)
			return nil
		}

		// Обновляем существующий DSP
		updates := make(map[string]interface{})
		if dspConfig.Name != "" {
			updates["name"] = dspConfig.Name
		}
		if dspConfig.Endpoint != "" {
			updates["endpoint"] = dspConfig.Endpoint
		}
		if dspConfig.TimeoutMs > 0 {
			updates["timeout_ms"] = float64(dspConfig.TimeoutMs)
		}
		if dspConfig.Status != "" {
			updates["status"] = dspConfig.Status
		}
		if dspConfig.Priority > 0 {
			updates["priority"] = float64(dspConfig.Priority)
		}
		if dspConfig.QPS > 0 {
			updates["qps"] = float64(dspConfig.QPS)
		}
		if dspConfig.Description != "" {
			updates["description"] = dspConfig.Description
		}

		fmt.Printf("Updating existing DSP %s (ID: %s)\n", dspConfig.Name, dspConfig.ID)
		return m.UpdateDSP(dspConfig.ID, updates)
	}

	// Создаём новый DSP
	dspInfo := &DSPInfo{
		ID:          dspConfig.ID,
		Name:        dspConfig.Name,
		Endpoint:    dspConfig.Endpoint,
		TimeoutMs:   dspConfig.TimeoutMs,
		Status:      dspConfig.Status,
		Priority:    dspConfig.Priority,
		QPS:         dspConfig.QPS,
		Tags:        append(dspConfig.Tags, "file-loaded"),
		Description: dspConfig.Description,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	// Устанавливаем дефолты
	if dspInfo.TimeoutMs <= 0 {
		dspInfo.TimeoutMs = 100
	}
	if dspInfo.Status == "" {
		dspInfo.Status = "active"
	}
	if dspInfo.QPS <= 0 {
		dspInfo.QPS = 1000
	}
	if dspInfo.Priority <= 0 {
		dspInfo.Priority = 50
	}

	fmt.Printf("Adding new DSP %s (ID: %s) from file\n", dspInfo.Name, dspInfo.ID)
	return m.AddDSP(dspInfo)
}

// sanitizeForID создаёт безопасный ID из строки
func sanitizeForID(s string) string {
	// Заменяем пробелы и спецсимволы на подчёркивания
	s = strings.ToLower(s)
	s = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, s)

	// Убираем множественные подчёркивания
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}

	return strings.Trim(s, "_")
}

// WatchDirectory запускает мониторинг директории на изменения (опционально)
// Эта функция будет периодически проверять директорию и перезагружать DSP
func (m *DSPManager) WatchDirectory(dirPath string, interval time.Duration) {
	if dirPath == "" || interval <= 0 {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	fmt.Printf("Started watching directory %s for DSP configuration changes (interval: %v)\n", dirPath, interval)

	for {
		select {
		case <-m.ctx.Done():
			fmt.Println("Stopping DSP directory watcher")
			return
		case <-ticker.C:
			if err := m.LoadDSPsFromDirectory(dirPath); err != nil {
				fmt.Printf("WARNING: failed to reload DSPs from directory: %v\n", err)
			}
		}
	}
}

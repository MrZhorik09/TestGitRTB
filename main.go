package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang"
	"gopkg.in/yaml.v3"
)

/*
Система посредника между SSP и DSP (Ad Exchange) на Go.
Основная логика:
1. Принимаем HTTP-запрос со стороны SSP (формат OpenRTB JSON).
2. Извлекаем IP-адрес пользователя и определяем страну через базу GeoIP.
3. Применяем фильтры: решаем, каким DSP отправить запрос (на основе страны,
типа устройства и т.д.).
4. Параллельно отправляем запрос всем подходящим DSP.
5. Получаем ответы от DSP, выбираем самую высокую ставку (first-price
аукцион).
6. Формируем OpenRTB-ответ с выигравшей ставкой и отсылаем обратно SSP.
*/
// Структуры OpenRTB (упрощённые до необходимых полей)
type OpenRTBRequest struct {
	ID     string       `json:"id"`               // уникальный ID запроса аукциона
	Imp    []Impression `json:"imp,omitempty"`    // список запрашиваемых показов (слотов) рекламы
	Device *Device      `json:"device,omitempty"` // информация об устройстве пользователя
	User   *User        `json:"user,omitempty"`   // информация о пользователе (может содержать ID, куки и т.д.)
	App    *App         `json:"app,omitempty"`    // информация о приложении (если реклама в приложении)
	Site   *Site        `json:"site,omitempty"`   // информация о сайте (если реклама на сайте)
}
type Impression struct {
	ID string `json:"id"` // идентификатор рекламного слота (импрессии)
	// Дополнительные поля (тип баннера, видео и т.д.) опущены для краткости
}
type Device struct {
	IP         string `json:"ip,omitempty"`         // IPv4-адрес устройства
	IPv6       string `json:"ipv6,omitempty"`       // IPv6-адрес устройства (если есть)
	UA         string `json:"ua,omitempty"`         // User-Agent браузера/приложения
	DeviceType int    `json:"devicetype,omitempty"` // тип устройства (напр.1-мобильный, 2-ПК, 3-TV и т.д.)
}
type User struct {
	ID string `json:"id,omitempty"`
	// Дополнительные поля User опущены
}
type App struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Дополнительные поля App опущены
}
type Site struct {
	ID     string `json:"id,omitempty"`
	Domain string `json:"domain,omitempty"`
	// Дополнительные поля Site опущены
}

// Структуры OpenRTB для ответа (упрощённые)
type BidResponse struct {
	ID      string    `json:"id"`                // ID запроса, на который отвечает
	SeatBid []SeatBid `json:"seatbid,omitempty"` // список ставок (от разных "сидений"/источников)
	BidID   string    `json:"bidid,omitempty"`   // ID ответа (может использоваться для трекинга)
	Cur     string    `json:"cur,omitempty"`     // Валюта ставок (например, "USD")
}
type SeatBid struct {
	Bid  []Bid  `json:"bid"`            // список ставок от одного источника
	Seat string `json:"seat,omitempty"` // идентификатор источника (например, DSP ID)
}
type Bid struct {
	ID    string  `json:"id,omitempty"`    // ID объявления / креатива
	ImpID string  `json:"impid,omitempty"` // ID импрессии, на которую сделана ставка
	Price float64 `json:"price"`           // цена ставки (CPM за показ)
	AdM   string  `json:"adm,omitempty"`   // код рекламного материала (HTML/JS или URL креатива)
	NURL  string  `json:"nurl,omitempty"`  // URL для уведомления о выигрыше(win notification)
}

// Структуры конфигурации (читаются из YAML)
type Config struct {
	Server struct {
		Port int `yaml:"port"` // порт HTTP-сервера
	} `yaml:"server"`
	GeoIPDatabase string      `yaml:"geoip_db"` // путь к файлу базы GeoIP(MMDB)
	DSPs          []DSPConfig `yaml:"dsp"`      // список DSP и их настроек
}
type DSPConfig struct {
	Name     string     `yaml:"name"`     // условное имя DSP
	Endpoint string     `yaml:"endpoint"` // URL адрес DSP для отправки запросов
	Filters  DSPFilters `yaml:"filters"`  // правила фильтрации для этого DSP
}
type DSPFilters struct {
	Countries   []string `yaml:"countries"`    // разрешённые страны (например, ["US","RU"]), пусто - любые
	DeviceTypes []string `yaml:"device_types"` // разрешённые типы устройств ("mobile", "desktop", ...), пусто - любые
}

// Структура записи GeoIP для извлечения кода страны (ISO-код)
type GeoIPRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// Результат запроса к DSP
type DSPResult struct {
	DSP     DSPConfig   // DSP, к которому отправлялся запрос
	BidResp BidResponse // полученный от DSP ответ (если есть)
	Err     error       // ошибка запроса (если произошла)
}

func main() {
	// Загрузка пути к config.yaml из аргумента командной строки (если не указан, берётся "config.yaml" по умолчанию)
	configPath := flag.String("config", "config.yaml", "путь до YAML файла сконфигурацией")
	flag.Parse()
	// Читаем YAML-файл конфигурации
	cfgData, err := ioutil.ReadFile(*configPath)
	if err != nil {
		log.Fatalf("Не удалось прочитать файл конфигурации: %v", err)
	}
	var config Config
	if err := yaml.Unmarshal(cfgData, &config); err != nil {
		log.Fatalf("Ошибка разбора YAML конфигурации: %v", err)
	}
	// Открываем базу GeoLite2 для геолокации (по пути, указанному в конфигурации)
	geoDB, err := maxminddb.Open(config.GeoIPDatabase)
	if err != nil {
		log.Fatalf("Не удалось открыть базу GeoIP: %v", err)
	}
	defer geoDB.Close()
	// Создаём HTTP-клиент для запросов к DSP с небольшим таймаутом (чтобы не ждать слишком долго)
	client := &http.Client{
		Timeout: 500 *
			time.Millisecond, // например, 500 мс таймаут на ответ DSP
	}
	// Регистрируем HTTP-обработчик для входящих bid-запросов
	http.HandleFunc("/bid", func(w http.ResponseWriter, r *http.Request) {
		// Принимаем только POST запросы
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		// Читаем тело запроса от SSP (OpenRTB JSON)
		body, err := ioutil.ReadAll(r.Body)
		if err != nil {
			log.Printf("Ошибка чтения тела запроса: %v", err)
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		defer r.Body.Close()
		// Парсим JSON в структуру OpenRTBRequest
		var bidReq OpenRTBRequest
		if err := json.Unmarshal(body, &bidReq); err != nil {
			log.Printf("Ошибка разбора JSON OpenRTB запроса: %v", err)
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		log.Printf("Получен OpenRTB-запрос ID=%s от SSP", bidReq.ID)
		// Извлекаем IP-адрес устройства из запроса (если отсутствует IPv4, берём IPv6)
		var ipStr string
		if bidReq.Device != nil && bidReq.Device.IP != "" {
			ipStr = bidReq.Device.IP
		} else if bidReq.Device != nil && bidReq.Device.IPv6 != "" {
			ipStr = bidReq.Device.IPv6
		} else {
			log.Printf("IP-адрес не указан в запросе ID=%s", bidReq.ID)
		}
		// По IP-адресу через GeoIP определяем страну
		var countryCode string
		if ipStr != "" {
			ip := net.ParseIP(ipStr)
			if ip != nil {
				var record GeoIPRecord
				if err := geoDB.Lookup(ip, &record); err != nil {
					log.Printf("Ошибка GeoIP при обработке IP %s: %v",
						ipStr, err)
				} else {
					countryCode = record.Country.ISOCode
					log.Printf("IP %s принадлежит стране: %s", ipStr,
						countryCode)
				}
			} else {
				log.Printf("Некорректный IP-адрес: %s", ipStr)
			}
		}
		// Определяем тип устройства пользователя (mobile, desktop, tv и т.д.) для фильтрации
		deviceTypeLabel := ""
		if bidReq.Device != nil {
			// Проверяем числовой код типа устройства (если задан по OpenRTB)
			switch bidReq.Device.DeviceType {
			case 2:
				deviceTypeLabel = "desktop"
			case 1, 4, 5:
				deviceTypeLabel = "mobile"
			case 3:
				deviceTypeLabel = "tv"
			default:
				deviceTypeLabel = ""
			}
			// Если тип не определён кодом, пробуем угадать по User-Agent
			if deviceTypeLabel == "" && bidReq.Device.UA != "" {
				ua := strings.ToLower(bidReq.Device.UA)
				if strings.Contains(ua, "mobile") || strings.Contains(ua,
					"android") || strings.Contains(ua, "iphone") {
					deviceTypeLabel = "mobile"
				} else {
					deviceTypeLabel = "desktop"
				}
			}
		}
		if deviceTypeLabel == "" {
			deviceTypeLabel = "unknown"
		}
		log.Printf("Тип устройства пользователя: %s", deviceTypeLabel)
		// Фильтруем список DSP на основе страны и типа устройства
		var eligibleDSPs []DSPConfig
		for _, dsp := range config.DSPs {
			// Проверка страны
			countryAllowed := false
			if len(dsp.Filters.Countries) == 0 {
				countryAllowed = true // если список стран пустой, ограничений по стране нет
			} else if countryCode != "" {
				for _, c := range dsp.Filters.Countries {
					if strings.EqualFold(c, countryCode) {
						countryAllowed = true
						break
					}
				}
			}
			// Проверка типа устройства
			deviceAllowed := false
			if len(dsp.Filters.DeviceTypes) == 0 {
				deviceAllowed = true // пустой список – нет ограничений по устройству
			} else {
				for _, dt := range dsp.Filters.DeviceTypes {
					if strings.EqualFold(dt, deviceTypeLabel) {
						deviceAllowed = true
						break
					}
				}
			}
			// Если DSP соответствует обоим фильтрам, добавляем его
			if countryAllowed && deviceAllowed {
				eligibleDSPs = append(eligibleDSPs, dsp)
				log.Printf("DSP %s прошёл фильтры (страна=%s, устройство=%s) – отправляем запрос", dsp.Name, countryCode, deviceTypeLabel)
			} else {
				log.Printf("DSP %s не подходит под фильтры (страна ок: %t, устройство ок: %t)", dsp.Name, countryAllowed, deviceAllowed)
			}
		}
		if len(eligibleDSPs) == 0 {
			// Ни один DSP не подходит для данного запроса
			log.Printf("Нет доступных DSP для запроса ID=%s – возвращаем no-bid", bidReq.ID)
			w.WriteHeader(http.StatusNoContent) // 204 No Content
			return
		}
		// Отправляем запросы всем подходящим DSP конкурентно (goroutines)
		results := make([]DSPResult, len(eligibleDSPs))
		var wg sync.WaitGroup
		for i, dsp := range eligibleDSPs {
			wg.Add(1)
			go func(i int, dsp DSPConfig) {
				defer wg.Done()
				// Подготовка HTTP-запроса к DSP (POST с тем же JSON-телом)
				req, err := http.NewRequestWithContext(r.Context(), "POST", dsp.Endpoint, bytes.NewReader(body))
				if err != nil {
					results[i].Err = err
					results[i].DSP = dsp
					log.Printf("Ошибка формирования запроса для DSP %s: %v", dsp.Name, err)
					return
				}
				req.Header.Set("Content-Type", "application/json")
				// Выполнение запроса к DSP
				resp, err := client.Do(req)
				if err != nil {
					results[i].Err = err
					results[i].DSP = dsp
					log.Printf("Ошибка при обращении к DSP %s: %v", dsp.Name, err)
					return
				}
				defer resp.Body.Close()
				// Проверяем успешность HTTP ответа
				if resp.StatusCode != http.StatusOK {
					results[i].Err = fmt.Errorf("неожиданный код ответа: %d", resp.StatusCode)
					results[i].DSP = dsp
					log.Printf("DSP %s вернул код %d (ошибка или пустой ответ)", dsp.Name, resp.StatusCode)
					return
				}
				// Читаем тело ответа DSP
				respBody, err := ioutil.ReadAll(resp.Body)
				if err != nil {
					results[i].Err = err
					results[i].DSP = dsp
					log.Printf("Ошибка чтения ответа от DSP %s: %v", dsp.Name, err)
					return
				}
				// Парсим ответ DSP (OpenRTB Bid Response)
				var bidResp BidResponse
				if err := json.Unmarshal(respBody, &bidResp); err != nil {
					results[i].Err = err
					results[i].DSP = dsp
					log.Printf("Ошибка разбора JSON ответа от DSP %s: %v", dsp.Name, err)
					return
				}
				// Сохраняем успешный ответ
				results[i].DSP = dsp
				results[i].BidResp = bidResp
				if len(bidResp.SeatBid) == 0 || len(bidResp.SeatBid[0].Bid) == 0 {
					log.Printf("DSP %s не сделал ставку (no-bid)", dsp.Name)
				} else {
					price := bidResp.SeatBid[0].Bid[0].Price
					log.Printf("DSP %s ответил ставкой %.3f", dsp.Name, price)
				}
			}(i, dsp)
		}
		// Ждём окончания всех запросов
		wg.Wait()
		// Определяем победителя аукциона (highest bid first-price)
		var winningBid Bid
		var winnerDSP string
		for _, res := range results {
			if res.Err != nil {
				// Ошибка или пустой ответ от DSP - пропускаем
				continue
			}
			if len(res.BidResp.SeatBid) > 0 &&
				len(res.BidResp.SeatBid[0].Bid) > 0 {
				bid := res.BidResp.SeatBid[0].Bid[0]
				if bid.Price > winningBid.Price {
					winningBid = bid
					winnerDSP = res.DSP.Name
				}
			}
		}
		if winningBid.Price == 0 {
			// Если никто не предложил цену (все DSP вернули no-bid)
			log.Printf("DSP не предложили ставок для запроса ID=%s", bidReq.ID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		log.Printf("Выиграла ставка от DSP %s: цена=%.3f", winnerDSP, winningBid.Price)
		// Формируем OpenRTB-ответ для SSP с данными победившей ставки
		winningResp := BidResponse{
			ID: bidReq.ID,
			SeatBid: []SeatBid{
				{
					Bid: []Bid{winningBid},
				},
			},
			Cur: "USD", // валюта для ответа (предполагаем USD для упрощения)
		}
		respData, err := json.Marshal(winningResp)
		if err != nil {
			log.Printf("Ошибка кодирования ответа: %v", err)
			http.Error(w, "Internal Server Error",
				http.StatusInternalServerError)
			return
		}
		// Отправляем ответ SSP
		w.Header().Set("Content-Type", "application/json")
		w.Write(respData)
	})
	// Запуск HTTP-сервера на указанном порту
	addr := fmt.Sprintf(":%d", config.Server.Port)
	log.Printf("Сервер запущен на порту %d, ожидаем запросы...",
		config.Server.Port)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("Ошибка запуска HTTP-сервера: %v", err)
	}
}

module rtb-exchange

go 1.24.0

require (
	github.com/go-redis/redis/v8 v8.11.5
	github.com/google/uuid v1.6.0
	github.com/jmoiron/sqlx v1.4.0
	github.com/mailru/go-clickhouse v1.8.0
	github.com/oschwald/maxminddb-golang v1.13.1
	gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange v0.0.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/ClickHouse/ch-go v0.68.0 // indirect
	github.com/andybalholm/brotli v1.2.0 // indirect
	github.com/go-faster/city v1.0.1 // indirect
	github.com/go-faster/errors v0.7.1 // indirect
	github.com/klauspost/compress v1.18.0 // indirect
	github.com/paulmach/orb v0.11.1 // indirect
	github.com/pierrec/lz4/v4 v4.1.22 // indirect
	github.com/segmentio/asm v1.2.0 // indirect
	github.com/shopspring/decimal v1.4.0 // indirect
	go.opentelemetry.io/otel v1.38.0 // indirect
	go.opentelemetry.io/otel/trace v1.38.0 // indirect
	go.yaml.in/yaml/v3 v3.0.4 // indirect
	golang.org/x/sys v0.36.0 // indirect
)

require (
	github.com/ClickHouse/clickhouse-go/v2 v2.40.3
	github.com/alicebob/miniredis/v2 v2.35.0
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f // indirect
	github.com/redis/go-redis/v9 v9.14.1
	github.com/yuin/gopher-lua v1.1.1 // indirect
)

// Исправление импортов для локальной разработки
replace gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange => ./

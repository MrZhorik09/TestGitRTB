В плане:
rtbbridge/
├── cmd/
│   └── bidder/
│       └── main.go
├── internal/
│   ├── model/
│   │   └── bid.go
│   ├── api/
│   │   └── handler.go
│   ├── fanout/
│   │   └── fanout.go
│   ├── core/
│   │   └── auction.go
│   └── conf/
│       └── config.go
├── tools/
│   └── replay/
│       └── replay.go
├── go.mod
└── go.sum

В данный момент:

rtbbridge/
├── cmd/
│   └── main.go
├── internal/
│   ├── model/
│   │   └── bid.go
│   ├── api/
│   │   └── handler.go
│     |
│   └── conf/
│       └── config.go
├── tools/
│   └── test/
│       └── replay.go
├── go.mod
└── go.sum

TODO: Подумать над правильной архитектурой


geo2ip
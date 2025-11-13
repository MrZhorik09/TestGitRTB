# Multi-stage build для RTB Exchange
FROM golang:1.21-alpine AS builder

# Установка зависимостей для сборки
RUN apk add --no-cache git gcc musl-dev

# Рабочая директория
WORKDIR /build

# Копируем go.mod
COPY go.mod ./

# Копируем исходный код сразу (чтобы go mod download мог найти локальные пакеты)
COPY . .

# Загружаем зависимости
RUN go mod download

# Собираем приложение
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o rtb-exchange ./cmd/rtb_exchange

# Финальный образ
FROM alpine:latest

# Установка ca-certificates для HTTPS запросов
RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app

# Копируем бинарник из builder
COPY --from=builder /build/rtb-exchange .

# Копируем конфигурационные файлы
COPY config.yaml .
COPY dsp-configs ./dsp-configs
COPY ssp-configs ./ssp-configs

# Expose порт
EXPOSE 8080

# Healthcheck
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider http://localhost:8080/health || exit 1

# Запуск приложения
CMD ["./rtb-exchange", "-config", "config.yaml"]

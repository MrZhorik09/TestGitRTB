# Stage 1: собираем бинарник
FROM golang:1.23-alpine AS builder

# Устанавливаем рабочую директорию
WORKDIR /app

# Копируем манифесты модулей и подтягиваем зависимости
COPY go.mod go.sum ./
RUN go mod download

# Копируем весь исходный код в образ
COPY . .

# Собираем статически скомпилированный бинарник
# CGO_ENABLED=0 → отключаем CGO, GOOS=linux, чтобы получилось чистое Linux-исполнение
RUN CGO_ENABLED=0 GOOS=linux go build -o rtb-exchange ./cmd/rtb-exchange

# Stage 2: минимальный runtime-образ
FROM alpine:latest

# Устанавливаем сертификаты (на случай HTTPS-запросов из Go-кода)
RUN apk --no-cache add ca-certificates

# Создаём рабочую директорию внутри контейнера
WORKDIR /root/

# Копируем собранный бинарник
COPY --from=builder /app/rtb-exchange .

# Копируем конфиг и базы GeoIP
COPY --from=builder /app/config.yaml .
COPY --from=builder /app/GeoLite2-Country.mmdb .
COPY --from=builder /app/GeoIP2-Anonymous-IP.mmdb .

# Открываем порт, на котором слушает Go-сервис
EXPOSE 8080

# По умолчанию запускаем бинарник с флагом -config
CMD ["./rtb-exchange", "-config", "config.yaml"]

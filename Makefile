all:
	go build -o rtb-exchange main.go

run:
	./rtb-exchange -config config.yaml
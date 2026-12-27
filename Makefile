test:
	go test ./...

run:
	JWT_SECRET=dev-only ENABLE_EVAL_HOOKS=true go run ./cmd/api

up:
	docker compose up -d --build

sim:
	go run ./cmd/simulator

load:
	go run ./cmd/simulator -orders 300 -window 2m

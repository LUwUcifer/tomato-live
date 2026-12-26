test:
	go test ./...

run:
	JWT_SECRET=dev-only ENABLE_EVAL_HOOKS=true go run ./cmd/api

up:
	docker compose up -d --build

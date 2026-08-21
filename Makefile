up:
	docker compose up --build

down:
	docker compose down -v

migrate:
	docker compose exec postgres psql -U hisab -d hisab -f /migrations/0001_init.sql

test:
	go test ./...

investigate:
	curl -s -X POST http://localhost:8080/exceptions/PAY-1002/investigate | jq .

inject-fault:
	@echo "TODO: run 5 fault scenarios (duplicate, missing, out-of-order, timeout, conflict)"


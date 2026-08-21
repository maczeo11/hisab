up:
	docker compose up --build

down:
	docker compose down -v

migrate:
	docker compose exec postgres sh -c 'for f in /migrations/*.sql; do echo "==> $$f"; psql -U hisab -d hisab -f $$f; done'

migrate-local:
	for f in migrations/*.sql; do echo "==> $$f"; psql "$(DATABASE_URL)" -f $$f; done

test:
	go vet ./...
	go test ./...

investigate:
	curl -s -X POST http://localhost:8080/exceptions/PAY-MISS/investigate | jq .

exceptions:
	curl -s http://localhost:8080/exceptions | jq .

timeline:
	curl -s http://localhost:8080/payments/PAY-1001/timeline | jq .

inject-fault:
	powershell -ExecutionPolicy Bypass -File scripts/inject.ps1

health:
	curl -s http://localhost:8080/health | jq .


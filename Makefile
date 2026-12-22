.DEFAULT_GOAL := help
export DEV_PORT := 8085

.PHONY: help run

help: ## ターゲット一覧を表示する
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

run: ## DockerでビルドしてOllamaと一緒に起動する(Ctrl+Cで停止)
	docker compose build app
	-docker compose run --rm ollama-pull
	@echo "Open URL: http://localhost:$(DEV_PORT)/"
	docker compose up --attach app app ollama

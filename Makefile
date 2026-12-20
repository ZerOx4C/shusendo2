.DEFAULT_GOAL := help
DEV_PORT := 8085

.PHONY: help run

help: ## ターゲット一覧を表示する
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

run: ## Dockerでビルドして起動する(Ctrl+Cで停止)
	docker build -t shusendo2 .
	@echo "Open URL: http://localhost:$(DEV_PORT)/"
	docker run --rm -it -p $(DEV_PORT):8080 -v "$(CURDIR)/data:/data" shusendo2

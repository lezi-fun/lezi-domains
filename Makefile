COMPOSE ?= docker compose
.PHONY: help build run dev test test-coverage clean deps check web-install web-dev web-build \
        migrate-up migrate-down migrate-create docker-build docker-up docker-down docker-logs

help: ## 显示帮助信息
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

build: ## 编译 Go API
	@echo "Building..."
	@go build -o bin/api ./cmd/api

run: ## 运行 API 服务
	@echo "Starting API server..."
	@go run ./cmd/api

test: ## 运行测试
	@echo "Running tests..."
	@go test -v -race -coverprofile=coverage.out ./...

test-coverage: test ## 查看测试覆盖率
	@go tool cover -html=coverage.out

clean: ## 清理构建文件
	@echo "Cleaning..."
	@rm -rf bin/
	@rm -f coverage.out

deps: ## 下载依赖
	@echo "Downloading dependencies..."
	@go mod download

web-install: ## 安装前端锁定版本的依赖
	@npm --prefix web-next ci

web-dev: ## 启动 Next.js 开发服务
	@npm --prefix web-next run dev

web-build: ## 构建前端
	@npm --prefix web-next run build

check: ## 运行 Go 测试和前端类型检查
	@go test ./...
	@npm --prefix web-next run typecheck

migrate-up: ## 执行数据库迁移
	@echo "Running migrations..."
	@migrate -path migrations -database "postgresql://$(DB_USER):$(DB_PASSWORD)@$(DB_HOST):$(DB_PORT)/$(DB_NAME)?sslmode=$(DB_SSL_MODE)" up

migrate-down: ## 回滚最近一次数据库迁移
	@echo "Rolling back migrations..."
	@migrate -path migrations -database "postgresql://$(DB_USER):$(DB_PASSWORD)@$(DB_HOST):$(DB_PORT)/$(DB_NAME)?sslmode=$(DB_SSL_MODE)" down 1

migrate-create: ## 创建新的迁移文件 (usage: make migrate-create name=create_users_table)
	@migrate create -ext sql -dir migrations -seq $(name)

docker-build: ## 构建 Docker 镜像
	@echo "Building Docker images..."
	@$(COMPOSE) build

docker-up: ## 启动 Docker 容器
	@echo "Starting Docker containers..."
	@$(COMPOSE) up -d

docker-down: ## 停止 Docker 容器
	@echo "Stopping Docker containers..."
	@$(COMPOSE) down

docker-logs: ## 查看 Docker 日志
	@$(COMPOSE) logs -f

dev: ## 开发模式（使用 air 热重载）
	@echo "Starting development mode..."
	@air

.DEFAULT_GOAL := help

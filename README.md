# Orbital Seismic Ops

Orbital Seismic Ops 是一个面向商业发射场的生产级 Go 后端，用于协调发射窗口、地震监测站校准、高频振动观测、异常响应和后台归档任务。系统以 PostgreSQL 保存全部业务状态，通过事务、乐观版本、租约和审计记录维护跨层一致性。

## 核心能力

- 发射任务与窗口状态流转，按发射台串行检查时间冲突。
- 监测站校准生命周期与版本所有权控制。
- monitoring worker 的排他 claim、租约续期、批量观测写入和失败恢复。
- 异常创建、认领、处置、复核后关闭，以及按站点隔离的稳定游标分页。
- 可撤销服务端会话、角色权限、幂等请求、审计事件和后台 job outbox。
- HTTP 请求 ID、统一 JSON 错误、结构化日志、panic 恢复和优雅关闭。

## 目录

~~~text
cmd/server                  HTTP 服务与 worker 进程入口
internal/domain             领域对象和状态机
internal/service            业务流程与事务边界
internal/repository         持久化端口
internal/storage/postgres   PostgreSQL 仓储、migration 和集成测试
internal/httpapi            HTTP 路由与契约
internal/middleware         鉴权、日志、请求 ID 和恢复
internal/worker             job claim、重试和永久失败
migrations                  数据库 migration 源文件
~~~

## 本地运行

需要 Go 1.25 和 PostgreSQL 16。复制 .env.example 中的变量到本地环境并使用自己的数据库凭据；仓库不会读取或提交 .env。

~~~bash
export DATABASE_URL='postgres://<user>:<password>@127.0.0.1:5432/<database>?sslmode=disable'
export BOOTSTRAP_EMAIL='engineer@example.test'
export BOOTSTRAP_PASSWORD='<choose-a-password>'
GOTOOLCHAIN=local go run ./cmd/server
~~~

首次启动会执行幂等 migration。只有同时设置 BOOTSTRAP_EMAIL 和 BOOTSTRAP_PASSWORD 时才会创建初始站点和用户。存活与就绪端点分别为：

~~~text
GET /health/live
GET /health/ready
~~~

## 验证

~~~bash
GOTOOLCHAIN=local go test ./... -count=1
GOTOOLCHAIN=local go test -race ./... -count=1
GOTOOLCHAIN=local go vet ./...
GOTOOLCHAIN=local go build ./...
~~~

真实 PostgreSQL 集成测试需要显式提供隔离数据库：

~~~bash
TEST_DATABASE_URL='postgres://<user>:<password>@127.0.0.1:5432/<database>?sslmode=disable' \
  GOTOOLCHAIN=local go test ./internal/storage/postgres -count=1
~~~

## Docker

~~~bash
docker build --platform linux/amd64 -t orbital-seismic-ops:amd64 .
docker run --rm -p 8080:8080 \
  -e DATABASE_URL='postgres://<user>:<password>@host.docker.internal:5432/<database>?sslmode=disable' \
  orbital-seismic-ops:amd64
~~~

benzhi.Dockerfile 和 build_benzhi_docker.sh 提供保留完整 Go 工具链的评测构建环境。

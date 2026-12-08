# ============================================================
# Quant Trading - Service Build & Deploy Makefile
# Usage: make [target] VERSION=v1.0.0
# ============================================================

.PHONY: all build push clean test lint e2e agent-compat contracts-pin-check contracts-conformance help

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
# CORE-V2-P1A-ENGINE-VERSION-STAMP：COMMIT 用**完整** SHA。
# 短 SHA 与 `git rev-parse HEAD` 不逐字相等，门禁「标签 == 实际 commit」就永远
# 立不住；而且它被注入成 engine_version 进 run 身份，完整值才可反查。
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo "local")
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
REGISTRY ?= ghcr.io/ruoxizhnya

# Default target
all: build

# ============================================================
# Build targets - Individual services
# ============================================================
build-analysis:
	@echo "🔨 Building analysis-service:${VERSION}..."
	docker build \
		--build-arg BUILD_VERSION=${VERSION} \
		--build-arg BUILD_COMMIT=${COMMIT} \
		--build-arg BUILD_TIME=${BUILD_TIME} \
		-t ${REGISTRY}/tellurion-analysis:${VERSION} \
		-t ${REGISTRY}/tellurion-analysis:latest \
		-f cmd/analysis/Dockerfile .

# build-data 于 2026-11-11 删除：数据面退役（SVC-CORE-DATA-RETIRE，2026-11-08）
# 时删掉了 cmd/data，却漏了这个目标 —— 它指向不存在的 cmd/data/Dockerfile，
# 让 `make build` 必然失败。data-service 镜像由 tellurion-data 仓发布，本仓不再
# 构建它（部署侧见 docker-compose.yml 的 data-service.build.context）。

# Build all services
#
# 曾经这里还有 build-execution / build-risk —— 那两个服务在 ODR-021
# （P1-15）里已并进 analysis（in-process 的 risk.RiskManager + live.MockTrader），
# 目录也删了，于是 `make build` 一定失败在找不到的 Dockerfile 上。
# 留着死目标比删掉更糟：它看起来还能用，只在动手时才炸。
# build-ai 同样于 2026-09-18 移除（cmd/ai 已删，见 TASKS P2-5）。
# build-strategy 于 REV-16（2026-10-17）移除：cmd/strategy 服务按 ADR-012 关闭裁决删除。
build: build-analysis
	@echo ""
	@echo "✅ All services built successfully!"
	@echo "   Version: ${VERSION}"
	@echo "   Commit:  ${COMMIT}"

# ============================================================
# Push targets
# ============================================================
push-analysis: build-analysis
	docker push ${REGISTRY}/tellurion-analysis:${VERSION}
	docker push ${REGISTRY}/tellurion-analysis:latest

push: push-analysis

# ============================================================
# Docker Compose targets
#
# 用根目录的 docker-compose.yml，不是 docker-compose.services.yml：
# 后者是两份 compose 互相漂移留下的那一份（P1-8 / P2-7），它引用了 ODR-021
# 删掉的 cmd/execution 与 cmd/risk 的 Dockerfile，docker compose 一读就炸。
# 现已删除；维护中的那份是根 compose（postgres/redis/data/strategy/analysis）。
# ============================================================
up:
	docker compose up -d

down:
	docker compose down

restart:
	docker compose restart

logs:
	docker compose logs -f

ps:
	docker compose ps

# ============================================================
# Utility targets
# ============================================================
clean:
	@echo "🧹 Cleaning up Docker resources..."
	docker system prune -f
	@echo "✅ Cleanup complete"

test:
	@echo "🧪 Running tests..."
	# REV-21：与 CI 口径对齐（-count=1 -race + 覆盖率门禁）。修掉原先
	# 「Makefile 无 -race/-count=1、CI 无 -coverprofile」的双向分叉。
	# 阈值与 .github/workflows/ci.yml 同一份（改就两边一起改）。
	# CORE-COVERAGE-FLOOR（2026-11-13）：按隔离 PG 全量实测（total 72.6%、
	# pkg/backtest 82.4%）低 5 点取整，旧 52/65 抬到 67/77。改动须同批更新
	# ci.yml、AGENTS.md §8 与 internal/repoguard/coverage_floor_test.go。
	#
	# QT-05 B1（2026-10-23）：删掉 -pkg-min=tellurion/pkg/domain=75 那条腿。
	# coveragegate 对「点名却不在 profile 里」的包按 0% fail-closed 判红，而
	# domain 已整包迁到 tellurion-contracts —— 本仓的 go test 测不到外部 module
	# 的包，留着这条腿只会当场红。如实登记的代价：那条 75% 门槛随代码迁出后
	# **今天没有承接者**（contracts 仓 CI 只跑 `go test ./... -count=1`，无覆盖率
	# 下限）；缺口记在 docs/TASKS.md 的 QT-05 core 腿结案段，不在本单替别的仓加门禁。
	# CORE-V2-P1A-REPLAY-BITWISE：测试二进制不带 vcs.revision ⇒ engineVersion()
	# 退回 devel，重放用例的 engine_version 维度平凡成立。用 -X 注入真实 commit
	# 让这一维是活值（与 ci.yml 的 Test 步骤同一份口径）。
	#
	# TP-G0-02（以 CI 口径为准）：上面这些细节现在收进 tools/ci/testrun —— 它
	# 建一次性库 tellurion_test_<ts>、注入 TEST_DATABASE_DSN、跑全量 go test（含
	# DB 腿）与覆盖率门，结束 DROP 临时库。与 CI 的 applymigrations + go test 同
	# 一份口径；Windows 无 make 时直跑 `go run ./tools/ci/testrun`。
	go run ./tools/ci/testrun
	@echo "✅ Tests completed"

lint:
	@echo "🔍 Running linter..."
	golangci-lint run ./...
	@echo "✅ Linting complete"

# D1（2026-11-12）：本地提交前闸 —— gofmt -l（非空即红）+ go vet + go test。
# 只报不修，不改文件、不提交。没有 make 时直跑：
#     sh tools/check.sh            # 当前工作区
#     sh tools/check.sh --clean    # HEAD 的干净 checkout（推前用，见 AGENTS §8.4）
check:
	@sh tools/check.sh

# TP-G0-02：活栈 e2e（显式 opt-in）。两步：
#   1) 对**隔离栈**的库（E2E_DATABASE_DSN 指向它）清掉 e2e 窗口用到的 qfq 复权
#      基准锚点，让被修订的行情在下一次 run 重新冻结基准（详情见脚本头注释）；
#      绝不指向部署库 / 开发库 —— E2E_DATABASE_DSN 为空时本目标拒绝运行；
#   2) 以 E2E_REQUIRE_STACK=1 跑 e2e（栈必须由当前提交构建）。
# 需要 psql 与一台隔离栈。无 make 时等价手跑：
#     psql "$E2E_DATABASE_DSN" -v ON_ERROR_STOP=1 -f tools/ci/reset_e2e_anchors.sql
#     E2E_REQUIRE_STACK=1 go test ./e2e/... -count=1
e2e:
	@if [ -z "$$E2E_DATABASE_DSN" ]; then \
		echo "e2e: E2E_DATABASE_DSN 未设置（应指向隔离栈的库）；拒绝重置锚点。"; \
		exit 1; \
	fi
	psql "$$E2E_DATABASE_DSN" -v ON_ERROR_STOP=1 -f tools/ci/reset_e2e_anchors.sql
	E2E_REQUIRE_STACK=1 go test ./e2e/... -count=1
	@echo "✅ e2e completed"

# QT-18：过渡期（S0~S3）agent 编译期依赖 core 源码，而 W0/W1 的改动全是 breaking
# （abi v2 换 host 函数、错误分级改 getSignals 返回…）。要让「core 绿、agent 静默烂」
# 在 core 侧当场暴露，就得拿当前 core 工作区去编一遍 agent。
#
# 逻辑只在 tools/ci/agent_compat.sh 里有一份（CI 的 agent-compat job 调同一条脚本）。
# 本机 Windows + Git Bash **没有 make**，所以降级门禁的正子是那条脚本：
#     sh tools/ci/agent_compat.sh
# 本目标只是给有 make 的环境留一个顺手入口。
agent-compat:
	@sh tools/ci/agent_compat.sh

# QT-09 ① / QT-07 ⑤：契约 pin（contracts/kit）必须是目标仓 main 的祖先。
# 伪版本可以指向任意 commit，go build 不关心它合没合进 main —— 由这条腿守。
# 与 CI 的 "Contract pin ancestry (R5)" 步同一份命令；没有 make 时直跑：
#     python tools/check_contract_pin.py --self-test
#     python tools/check_contract_pin.py
contracts-pin-check:
	python tools/check_contract_pin.py --self-test
	python tools/check_contract_pin.py

# QT-09 ③：契约一致性 —— 同一组语料喂给 core 与 agent 两侧实现，任一侧语义
# 漂移即红。语料唯一真相在 tellurion-contracts:conformance/cases.json，两侧
# 测试各自读取同一份（不复制、不共享加载器）。某侧仓未 checkout 时脚本显式
# 打印 [skip] + ::warning，**不算通过**；没有 make 时直跑：
#     python tools/check_contract_conformance.py
contracts-conformance:
	python tools/check_contract_conformance.py

help:
	@echo ""
	@echo "📦 Quant Trading - Build & Deploy System"
	@echo "=========================================="
	@echo ""
	@echo "Usage: make [target] [VARIABLE=value]"
	@echo ""
	@echo "Variables:"
	@echo "  VERSION      Image version tag (default: git describe or 'dev')"
	@echo "  COMMIT       Git commit hash (default: full SHA; 注入为 engine_version，须与实际 commit 逐字相等)"
	@echo "  BUILD_TIME   Build timestamp (default: current UTC time)"
	@echo "  REGISTRY     Container registry (default: ghcr.io/ruoxizhnya)"
	@echo ""
	@echo "Build Targets:"
	@echo "  build              Build all services"
	@echo "  build-analysis     Build analysis service only"
	@echo ""
	@echo "Push Targets:"
	@echo "  push               Push analysis service to registry"
	@echo "  push-analysis      Push analysis service only"
	@echo "  (data image is built and published by tellurion-data, not this repo)"
	@echo ""
	@echo "Docker Compose:"
	@echo "  up                 Start all services with docker-compose"
	@echo "  down               Stop and remove containers"
	@echo "  restart            Restart all services"
	@echo "  logs               View service logs"
	@echo "  ps                 Show service status"
	@echo ""
	@echo "Utilities:"
	@echo "  test               Run Go tests"
	@echo "  lint               Run golangci-lint"
	@echo "  agent-compat       Shorthand for tools/ci/agent_compat.sh (QT-18 cross-repo compile guard; run the script directly when make is unavailable, e.g. Git Bash on Windows)"
	@echo "  contracts-pin-check Verify contracts/kit pins are ancestors of their main (QT-09; run the python commands directly when make is unavailable)"
	@echo "  contracts-conformance Verify core/agent against the shared conformance corpus (QT-09 ③; run the python command directly when make is unavailable)"
	@echo "  clean              Clean up Docker resources"
	@echo "  help               Show this help message"
	@echo ""

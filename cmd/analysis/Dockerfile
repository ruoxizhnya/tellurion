# ============================================================
# Analysis Service (API Gateway) - :8085
# Role: Main API gateway, backtest engine, strategy orchestration
# ============================================================

FROM golang:1.26.11-alpine AS builder

WORKDIR /app

RUN apk add --no-cache git

COPY go.mod go.sum* ./
RUN go mod download

COPY . .

ARG BUILD_VERSION=dev
ARG BUILD_COMMIT=none
ARG BUILD_TIME=unknown
ENV CGO_ENABLED=0 GOOS=linux
# CORE-V2-P1A-ENGINE-VERSION-STAMP：发行镜像必须带上构建期注入的执行核标签。
# 缺注入时 engineVersion() 退回 devel —— 留痕照写，但反查不到构建，
# 「同输入重放」的 engine_version 维度随之作废。这里 fail-loud，不让退化
# 标签进发行产物；`make build-analysis` 会传完整 commit。
RUN if [ -z "${BUILD_COMMIT}" ] || [ "${BUILD_COMMIT}" = "none" ]; then \
      echo "BUILD_COMMIT 未注入：执行核版本标签会退化成 devel，发行镜像拒绝构建" >&2; \
      echo "  用 make build-analysis，或 docker build --build-arg BUILD_COMMIT=$(git rev-parse HEAD)" >&2; \
      exit 1; \
    fi
RUN go build \
    -ldflags "-w -s -X main.Version=${BUILD_VERSION} -X main.Commit=${BUILD_COMMIT} -X main.BuildTime=${BUILD_TIME} -X tellurion/pkg/backtest.versionOverride=${BUILD_COMMIT}" \
    -o analysis-service ./cmd/analysis

FROM alpine:3.19

WORKDIR /app

RUN apk add --no-cache ca-certificates curl tzdata && \
    cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime && \
    echo "Asia/Shanghai" > /etc/timezone && \
    rm -rf /var/cache/apk/*

COPY --from=builder /app/analysis-service .
# ⚠️ 此处曾有一行 `COPY --from=builder /app/cmd/analysis/static ./static/`。
# AUD-33（2026-09-22）退役 legacy HTML 时把那个目录整删了，这行没跟着删 →
# `docker build -f cmd/analysis/Dockerfile`（Makefile 的镜像目标）会在这一步炸
# `"/cmd/analysis/static": not found`。与根 Dockerfile.service 里那处完全同型。
# analysis 现在只提供 API，不需要静态目录。
COPY config/ ./config/

EXPOSE 8085

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:8085/healthz || exit 1

USER nobody

ENTRYPOINT ["./analysis-service"]

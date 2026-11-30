#!/bin/sh
# W1-02 · TimescaleDB 钉版本验证容器：一条命令起栈 + 断言 + 跑冒烟 + 打印 DSN（可复跑）。
#
# 用法:
#   tools/verify-timescale.sh           # 起栈 → 等 healthy → 逐条断言 → 跑 smoke.sql → 打印 DSN
#   tools/verify-timescale.sh --check   # 只对**已起**的栈复跑断言与冒烟（不起栈）
#   tools/verify-timescale.sh --down    # 停栈（**不删卷**，下次 up 仍是同一份数据）
#
# 断言口径与任务单 W1-02 验收一一对应：
#   1. 容器 healthy；
#   2. RepoDigest 与 deploy/timescale-verify/pin.txt 第 2 行**逐字节相同**；
#   3. 只发布 127.0.0.1:15433，不新增 15432 / 55432 / 5432 占用；
#   4. 卷名以 tellurion-timescale_ 开头且不含 tellurion-next；
#   5. 网络不含 tellurion-next_default；
#   6. pg_extension 里 timescaledb 版本与 pin.txt 一致；
#   7. smoke.sql 真跑：建 hypertable → 写入 → EXPLAIN 出现 chunk exclusion。
#
# 边界：只碰 tellurion-timescale 这一个 project。不碰 tellurion-next（本机正在跑百次预跑）、
#   tellurion-realauth 与宿主原生 PG16（:5432 Windows 服务 postgresql-x64-16）。
#   详见 deploy/timescale-verify/README.md。
set -eu

HERE=$(cd "$(dirname "$0")/.." && pwd)
COMPOSE_FILE="$HERE/deploy/timescale-verify/docker-compose.yml"
PIN_FILE="$HERE/deploy/timescale-verify/pin.txt"
SMOKE_SQL="$HERE/deploy/timescale-verify/smoke.sql"

PROJECT=tellurion-timescale
CTR=tellurion-timescale-verify
PORT=15433
DSN="postgres://postgres:postgres@127.0.0.1:$PORT/postgres?sslmode=disable"
HEALTH_TIMEOUT="${HEALTH_TIMEOUT:-120}"

COMPOSE="docker compose"
command -v docker >/dev/null 2>&1 || { echo "FAIL: 找不到 docker" >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "FAIL: Docker 引擎没在跑" >&2; exit 1; }
docker compose version >/dev/null 2>&1 || COMPOSE="docker-compose"

ok()   { echo "OK: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# ── pin.txt 解析（第 1 行镜像 tag，第 2 行 RepoDigest，逐字节比对用）────────
[ -f "$PIN_FILE" ] || fail "缺少 $PIN_FILE"
[ -f "$COMPOSE_FILE" ] || fail "缺少 $COMPOSE_FILE"
PIN_TAG=$(sed -n 's/^image:[[:space:]]*//p' "$PIN_FILE" | tr -d '\r')
[ -n "$PIN_TAG" ] || fail "pin.txt 第 1 行应以 'image: ' 开头并给出镜像 tag"
PIN_DIGEST=$(sed -n '2p' "$PIN_FILE" | tr -d '\r')
PIN_TS_VER=$(sed -n 's/^timescaledb-version:[[:space:]]*//p' "$PIN_FILE" | tr -d '\r')
[ -n "$PIN_TAG" ] || fail "pin.txt 第 1 行（镜像 tag）为空"
[ -n "$PIN_DIGEST" ] || fail "pin.txt 第 2 行（RepoDigest）为空"
[ -n "$PIN_TS_VER" ] || fail "pin.txt 缺少 timescaledb-version 行"

# ── 在容器里执行 SQL（不假设宿主装了 psql）────────────────────────────────
sql() {
    docker exec -i "$CTR" psql -U postgres -d postgres -Atq -v ON_ERROR_STOP=1 -c "$1"
}
sql_script() {
    docker exec -i "$CTR" psql -U postgres -d postgres -v ON_ERROR_STOP=1
}

wait_healthy() {
    waited=0
    while [ "$waited" -lt "$HEALTH_TIMEOUT" ]; do
        st=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$CTR" 2>/dev/null || echo missing)
        if [ "$st" = "healthy" ]; then
            ok "容器 $CTR 状态 healthy（等待 ${waited}s）"
            return 0
        fi
        [ "$st" = "missing" ] && fail "容器 $CTR 不存在（up 未创建成功，看 docker compose 输出）"
        sleep 2
        waited=$((waited + 2))
    done
    fail "容器 $CTR 在 ${HEALTH_TIMEOUT}s 内未 healthy（最后状态：$st）"
}

assert_digest() {
    # 本机 Docker 29.9.3 起 `docker inspect <容器>` **不再暴露 RepoDigests**
    # （该字段只剩在镜像上），所以走等价链路：容器 → 它实际用的镜像 ID → 该镜像的 RepoDigest。
    # 两条链路都断言，钉版本证据不打折：
    #   ① 容器 Config.Image 必须等于 pin.txt 第 1 行（跑的就是钉的那个 tag）；
    #   ② 该镜像的 RepoDigests[0] 必须与 pin.txt 第 2 行逐字节相同（tag 背后是钉的那个 digest）。
    used_image=$(docker inspect --format '{{.Config.Image}}' "$CTR")
    [ "$used_image" = "$PIN_TAG" ] || fail "容器用的是 '$used_image'，pin.txt 第 1 行是 '$PIN_TAG'"
    img_id=$(docker inspect --format '{{.Image}}' "$CTR")
    actual=$(docker inspect --format '{{index .RepoDigests 0}}' "$img_id")
    [ "$actual" = "$PIN_DIGEST" ] || fail "RepoDigest 与 pin.txt 不一致：image='$actual' pin='$PIN_DIGEST'"
    n_digest=$(docker inspect --format '{{len .RepoDigests}}' "$img_id")
    [ "$n_digest" -eq 1 ] || fail "该镜像有 $n_digest 个 RepoDigest，无法唯一自证"
    ok "钉版本可证：容器跑的是 $PIN_TAG，其 RepoDigest 与 pin.txt 第 2 行逐字节相同：$actual"
}

assert_ports() {
    ports=$(docker port "$CTR")
    n=$(printf '%s\n' "$ports" | grep -c . || true)
    [ "$n" -eq 1 ] || fail "端口映射不止一条（期望只有 127.0.0.1:$PORT）：$ports"
    printf '%s\n' "$ports" | grep -q "127.0.0.1:$PORT\$" || fail "未映射到 127.0.0.1:$PORT：$ports"
    # 只允许本容器占 15433；15432 / 55432 / 5432 必须仍归别人（本容器不发布它们）
    for p in 15432 55432 5432; do
        case "$(printf '%s\n' "$ports" | sed 's/.*->//')" in
            *":$p") fail "本容器抢了 $p：$ports" ;;
        esac
    done
    ok "端口只发布 127.0.0.1:$PORT（15432/55432/5432 未新增占用）"
}

assert_volume() {
    vols=$(docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' "$CTR")
    case "$vols" in
        tellurion-timescale_*) ;;
        *) fail "卷名不以 tellurion-timescale_ 开头：$vols" ;;
    esac
    case "$vols" in
        *tellurion-next*) fail "卷名里出现了 tellurion-next：$vols" ;;
    esac
    ok "卷隔离：$vols"
}

assert_network() {
    nets=$(docker inspect -f '{{range $k,$v := .NetworkSettings.Networks}}{{$k}} {{end}}' "$CTR")
    case "$nets" in
        *tellurion-next_default*) fail "接进了 tellurion-next_default：$nets" ;;
    esac
    case "$nets" in
        *tellurion-timescale_default*) ;;
        *) fail "未接入自建网络 tellurion-timescale_default：$nets" ;;
    esac
    ok "网络隔离：$nets"
}

assert_extension() {
    ver=$(sql "select extversion from pg_extension where extname='timescaledb'")
    [ -n "$ver" ] || fail "pg_extension 里没有 timescaledb（镜像或初始化有问题）"
    [ "$ver" = "$PIN_TS_VER" ] || fail "扩展版本 $ver 与 pin.txt 的 $PIN_TS_VER 不一致"
    ok "TimescaleDB 扩展版本 $ver（与 pin.txt 一致）"
}

assert_smoke() {
    out=$(sql_script < "$SMOKE_SQL" 2>&1) || { printf '%s\n' "$out"; fail "smoke.sql 执行失败"; }
    chunks=$(sql "select count(*) from timescaledb_information.chunks where hypertable_schema='verify'")
    [ "$chunks" -ge 2 ] || fail "chunk 数 $chunks < 2，先证明不了 chunk exclusion"
    # 证据形态二选一即可（D-02 验收原文："Chunks excluded" 或"只扫目标 chunk"）：
    #   a) 运行期排除文本 `Chunks excluded during startup: N`，N 必须 = chunk 数 - 1；
    #   b) 计划里只出现一个 _hyper_*_chunk。
    excluded=$(printf '%s\n' "$out" | sed -n 's/.*Chunks excluded[^:]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' | head -1)
    if [ -n "$excluded" ]; then
        [ "$excluded" -eq $((chunks - 1)) ] || fail "Chunks excluded = $excluded，期望 $((chunks - 1))（chunk 总数 $chunks）"
        ok "smoke.sql 真跑通过：hypertable 建成、写入 $(sql "select count(*) from verify.smoke_ticks") 行、$chunks 个 chunk、运行期排除 $excluded 个"
    else
        scanned=$(printf '%s\n' "$out" | grep -o '_hyper_[0-9]*_[0-9]*_chunk' | sort -u | wc -l | tr -d ' ')
        [ "$scanned" -eq 1 ] || fail "计划里没找到 chunk exclusion 证据（既无 'Chunks excluded'，扫描 chunk 数也不是 1，而是 $scanned）"
        ok "smoke.sql 真跑通过：hypertable 建成、写入 $(sql "select count(*) from verify.smoke_ticks") 行、$chunks 个 chunk、计划期只扫 1 个 chunk"
    fi
    printf '%s\n' "$out" | sed 's/^/    | /'
}

host_psql() {
    if command -v psql >/dev/null 2>&1; then
        echo psql
        return 0
    fi
    for c in "/c/Program Files/PostgreSQL/16/bin/psql.exe" "/c/Program Files/PostgreSQL/17/bin/psql.exe"; do
        [ -x "$c" ] && { echo "$c"; return 0; }
    done
    return 1
}

assert_via_published_port() {
    # 从**宿主**经 127.0.0.1:15433 连一次：证明 DSN 真的可用，而不只是容器内自说自话。
    if PSQL=$(host_psql); then
        got=$(PGPASSWORD=postgres "$PSQL" -h 127.0.0.1 -p "$PORT" -U postgres -d postgres -Atq -c "select 1" 2>&1) \
            || fail "宿主经 127.0.0.1:$PORT 连不上：$got"
        [ "$got" = "1" ] || fail "宿主经 DSN 查询返回 '$got'（期望 1）"
        ok "宿主经 $DSN 连得上（发布端口真实可用）"
    else
        echo "SKIP: 宿主无 psql，跳过 DSN 连通性验证（容器内断言已完成）"
    fi
}

case "${1:-}" in
    --down)
        $COMPOSE -f "$COMPOSE_FILE" down
        ok "已停栈（卷 tellurion-timescale_verify-pgdata 保留）"
        exit 0
        ;;
    --check)
        ;;
    "")
        $COMPOSE -f "$COMPOSE_FILE" up -d
        ;;
    *)
        echo "用法: $0 [--check|--down]" >&2
        exit 2
        ;;
esac

wait_healthy
assert_digest
assert_ports
assert_volume
assert_network
assert_extension
assert_smoke
assert_via_published_port

cat <<EOF

── TimescaleDB 验证实例就绪 ────────────────────────────────────────────
  export TIMESCALE_VERIFY_DSN="$DSN"
  # 注意：本地验证用、不是生产拓扑；证据采集完可 $0 --down
EOF

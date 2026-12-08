package repoguard

// X-PROBE-CANONICAL-HEALTHZ（2026-11-30，收尾腿）：compose 里所有 HTTP 健康
// 检查必须打规范探针 `/healthz`。应用内的 `/health` 只是 deprecated 别名，
// 给滚动升级期的旧编排用；compose 是“新”的一侧，没有任何理由继续打别名。
//
// 为什么只有测试能守住：ai-service 的 healthcheck 属于另一仓的进程
// （tellurion-agent），agent 早在 2026-11-13 就落了 `/healthz`，但 core 侧
// 探针一直留在 `/health` —— 两边都“能跑”，只有把探针名写死成判据才看得见
// 不等价。破坏验证：把 ai-service 探针改回 `/health` ⇒ 本用例红。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// composeProbePath 从 healthcheck 命令里抓 HTTP 探针路径（非 HTTP 探针如
// `pg_isready` 不匹配，按“不在本判据范围”跳过）。
var composeProbePath = regexp.MustCompile(`https?://[^\s"]+(/[A-Za-z0-9._/-]*)`)

func TestComposeHealthchecksUseCanonicalHealthz(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "docker-compose.yml"))
	require.NoError(t, err)

	var doc struct {
		Services map[string]struct {
			Healthcheck struct {
				Test []string `yaml:"test"`
			} `yaml:"healthcheck"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc), "docker-compose.yml 必须可解析")

	checked := 0
	for name, svc := range doc.Services {
		if len(svc.Healthcheck.Test) == 0 {
			continue
		}
		cmd := strings.Join(svc.Healthcheck.Test, " ")
		m := composeProbePath.FindStringSubmatch(cmd)
		if m == nil {
			continue // 非 HTTP 探针（如 pg_isready），不在本条判据内
		}
		checked++
		assert.Equal(t, "/healthz", m[1],
			"%s 的 healthcheck 必须打规范探针 /healthz（/health 只是 deprecated 别名）: %s", name, cmd)
	}

	// 8 个服务有 healthcheck，但 strategy 用的是 TCP 探针（`nc -z 127.0.0.1 8090`），
	// 不在 HTTP 判据内 ⇒ 期望恰好 8 条 HTTP 探针（paperday 于 2026-12-09 起带 /healthz）。
	// 数量守卫防抓漏后假绿。
	assert.Equal(t, 8, checked,
		"compose 里带 HTTP 探针的服务应为 8 个（实际 %d 个）——探针被抓漏时本用例不能假绿", checked)
}

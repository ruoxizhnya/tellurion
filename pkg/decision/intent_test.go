package decision

// I-V02.P2（E-V02-1，core 侧）判据：控制面输入只能是 `domain.IntentEnvelope`。
//
// 三类「伪意图」必须被挡在决策层之外：
//  1. 携带可执行载荷（SQL / 代码 / 脚本）的自由文本；
//  2. 没有证据坐标的意图（无证据 = 不可回查）；
//  3. 直接带数量 / 价格 / 方向的订单指令 —— 意图里根本没有这些字段，
//     所以真正的拦截点是**解析层**：JSON 里出现这些键就不是意图。
//
// 意图通过校验后才有哈希身份（同一意图同一 hash），供决策记录引用。

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// validEnvelope 是一份可执行的意图信封。
func validEnvelope() cdom.IntentEnvelope {
	return cdom.IntentEnvelope{
		Hypothesis: "低估值因子在横盘期仍有超额",
		Rationale:  "历史 IC 稳定",
		ParamPackage: cdom.ParamPackageRef{
			ID:          "pkg-lowpe",
			VersionHash: "v3-abc",
		},
		TargetPortfolio: []cdom.TargetHolding{
			{Symbol: "600000.SH", Weight: 0.3},
			{Symbol: "000001.SZ", Weight: 0.2},
		},
		Constraints:  map[string]any{"max_turnover": 0.3},
		EvidenceRefs: []cdom.EvidenceRef{testEvidence()},
	}
}

// mustJSON 把信封序列化为 JSON 字节。
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

// withJSONField 往信封 JSON 里注入一个额外的顶层键（模拟伪意图）。
func withJSONField(t *testing.T, key string, value any) []byte {
	t.Helper()
	var obj map[string]any
	require.NoError(t, json.Unmarshal(mustJSON(t, validEnvelope()), &obj))
	obj[key] = value
	return mustJSON(t, obj)
}

func TestIntentBoundary(t *testing.T) {
	t.Parallel()

	t.Run("合法意图被接受且有稳定哈希", func(t *testing.T) {
		t.Parallel()
		raw := mustJSON(t, validEnvelope())

		intent, err := ParseIntent(raw)
		require.NoError(t, err)
		require.Len(t, intent.Hash(), 64, "意图身份必须是 64 位 hash")
		assert.Equal(t, strings.ToLower(intent.Hash()), intent.Hash())

		again, err := ParseIntent(raw)
		require.NoError(t, err)
		assert.Equal(t, intent.Hash(), again.Hash(), "同一意图必须得到同一 hash（可复现）")

		other := validEnvelope()
		other.Hypothesis = "换一条假设"
		otherIntent, err := NewIntent(other)
		require.NoError(t, err)
		assert.NotEqual(t, intent.Hash(), otherIntent.Hash(), "不同意图不能共用身份")
	})

	t.Run("直接带数量/价格/方向的伪意图被拒绝", func(t *testing.T) {
		t.Parallel()
		cases := map[string]any{
			"quantity":     100,
			"qty":          100,
			"price":        10.5,
			"limit_price":  10.5,
			"order":        map[string]any{"symbol": "600000.SH"},
			"orders":       []any{},
			"side":         "buy",
			"instructions": "买入 100 股",
		}
		for key, value := range cases {
			key, value := key, value
			t.Run(key, func(t *testing.T) {
				t.Parallel()
				_, err := ParseIntent(withJSONField(t, key, value))
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrPseudoIntent),
					"顶层键 %q 是订单指令通道，必须归到 ErrPseudoIntent（得到 %v）", key, err)
			})
		}
	})

	t.Run("含可执行载荷的自由文本被拒绝", func(t *testing.T) {
		t.Parallel()
		cases := map[string]string{
			"SQL": "先 select * from quant.orders 再决定",
			"代码块": "解释如下 ```go func f(){}```",
			"命令":  "用 rm -rf 清一下缓存",
		}
		for name, text := range cases {
			text := text
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				env := validEnvelope()
				env.Rationale = text
				_, err := NewIntent(env)
				assert.Error(t, err, "可执行载荷必须拒绝")
			})
		}
	})

	t.Run("无证据的意图被拒绝", func(t *testing.T) {
		t.Parallel()
		env := validEnvelope()
		env.EvidenceRefs = nil
		_, err := NewIntent(env)
		assert.Error(t, err, "无证据的意图不可执行")

		env = validEnvelope()
		env.EvidenceRefs[0].ContentHash = "short"
		_, err = NewIntent(env)
		assert.Error(t, err, "证据坐标缺 content_hash 等于没有证据")
	})

	t.Run("未知字段与嵌套约束被拒绝", func(t *testing.T) {
		t.Parallel()
		_, err := ParseIntent(withJSONField(t, "sneaky", "value"))
		assert.Error(t, err, "未知顶层字段必须拒绝（松散解析是载荷通道）")

		obj := map[string]any{}
		require.NoError(t, json.Unmarshal(mustJSON(t, validEnvelope()), &obj))
		obj["constraints"] = map[string]any{"nested": map[string]any{"x": 1}}
		_, err = ParseIntent(mustJSON(t, obj))
		assert.Error(t, err, "嵌套约束会成为载荷通道，必须拒绝")
	})

	t.Run("非法信封被拒绝且不产生意图", func(t *testing.T) {
		t.Parallel()
		_, err := NewIntent(cdom.IntentEnvelope{})
		assert.Error(t, err)

		_, err = ParseIntent([]byte("{not json"))
		assert.Error(t, err)
		assert.False(t, errors.Is(err, ErrPseudoIntent), "解析失败不是伪意图，不要混为一谈（得到 %v）", err)
	})
}

// E-V09-2 / I-V09.P5：注册表版本指纹与 ExpressionHash。
package expression

import (
	"strings"
	"testing"

	"tellurion/pkg/indicator"
)

// TestOperatorVersion 钉住版本/哈希的稳定性与敏感性。
func TestOperatorVersion(t *testing.T) {
	if RegistryVersion == "" {
		t.Fatal("RegistryVersion 不能为空")
	}

	t.Run("哈希稳定且格式固定", func(t *testing.T) {
		base := RegistryHash()
		if len(base) != 64 {
			t.Fatalf("RegistryHash 长度 %d，want 64（十六进制 SHA-256）", len(base))
		}
		for i := 0; i < 10; i++ {
			if got := RegistryHash(); got != base {
				t.Fatalf("RegistryHash 不稳定：第 %d 次 %s != %s", i, got, base)
			}
		}
	})

	t.Run("表达式哈希稳定且区分内容", func(t *testing.T) {
		first := mustParseExpression(t, "ts_mean(close, 5) + cs_rank(close)")
		h := first.ExpressionHash()
		if h == "" || len(h) != 64 {
			t.Fatalf("ExpressionHash=%q，want 64 位十六进制", h)
		}
		for i := 0; i < 5; i++ {
			again := mustParseExpression(t, "ts_mean(close, 5) + cs_rank(close)")
			if got := again.ExpressionHash(); got != h {
				t.Fatalf("同一公式重新解析得到不同哈希：%s != %s", got, h)
			}
		}
		other := mustParseExpression(t, "ts_mean(close, 6) + cs_rank(close)")
		if other.ExpressionHash() == h {
			t.Error("不同公式得到相同 ExpressionHash")
		}
		var nilExpr *Expression
		if got := nilExpr.ExpressionHash(); got != "" {
			t.Errorf("nil 表达式的哈希应为空串，got %q", got)
		}
	})

	t.Run("算子表变化会改变两个哈希", func(t *testing.T) {
		baseRegistry := RegistryHash()
		baseExpr := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash()

		operatorRegistry["zz_temp_op"] = OperatorDef{
			Name:     "zz_temp_op",
			Category: CatUnary,
			Arity:    1,
			Spec: indicator.OperatorSpec{
				Name: "zz_temp_op", Signature: "zz_temp_op : Series → Series",
				Causal: true, Warmup: 0, Init: "none", NaNPolicy: "propagate",
			},
		}
		defer delete(operatorRegistry, "zz_temp_op")

		if RegistryHash() == baseRegistry {
			t.Error("新增算子后 RegistryHash 未变化")
		}
		if mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash() == baseExpr {
			t.Error("新增算子后 ExpressionHash 未变化")
		}

		delete(operatorRegistry, "zz_temp_op")
		if got := RegistryHash(); got != baseRegistry {
			t.Errorf("删除临时算子后 RegistryHash 未回到基线：%s != %s", got, baseRegistry)
		}
		if got := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash(); got != baseExpr {
			t.Errorf("删除临时算子后 ExpressionHash 未回到基线：%s != %s", got, baseExpr)
		}
	})

	t.Run("既有算子声明变化会改变表达式哈希", func(t *testing.T) {
		baseExpr := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash()
		original := operatorRegistry["ts_mean"]
		mutated := original
		mutated.Spec.Init = "zero" // 语义断代（正常情况下 ts_mean 无状态）
		operatorRegistry["ts_mean"] = mutated
		defer func() { operatorRegistry["ts_mean"] = original }()

		if mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash() == baseExpr {
			t.Error("算子 Spec 变化后 ExpressionHash 未变化")
		}
		operatorRegistry["ts_mean"] = original
		if got := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash(); got != baseExpr {
			t.Errorf("恢复 Spec 后 ExpressionHash 未回到基线：%s != %s", got, baseExpr)
		}
	})

	t.Run("字段表只影响环境哈希", func(t *testing.T) {
		baseRegistry := RegistryHash()
		baseExpr := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash()

		fieldRegistry["zz_temp_field"] = FieldDef{Source: FieldSourceMarket, DependsOn: TableOHLCV}
		defer delete(fieldRegistry, "zz_temp_field")

		if RegistryHash() == baseRegistry {
			t.Error("新增字段后 RegistryHash 未变化")
		}
		// 新增字段不改变既有公式语义：表达式哈希必须稳定，否则存量 provenance 会整体失效。
		if got := mustParseExpression(t, "ts_mean(close, 5)").ExpressionHash(); got != baseExpr {
			t.Errorf("新增字段不应改变 ExpressionHash：%s != %s", got, baseExpr)
		}

		delete(fieldRegistry, "zz_temp_field")
		if got := RegistryHash(); got != baseRegistry {
			t.Errorf("删除临时字段后 RegistryHash 未回到基线：%s != %s", got, baseRegistry)
		}
	})

	t.Run("版本前缀可辨识", func(t *testing.T) {
		if !strings.HasPrefix(RegistryVersion, "expr-registry-") {
			t.Errorf("RegistryVersion=%q 缺少可辨识前缀", RegistryVersion)
		}
	})
}

package main

// 手工单「杠杆 1 是结构性事实」的守卫（2026-12-01）。
//
// 硬边界门把杠杆与 `Bounds.MaxLeverage`（= `risk.ManualOrderLeverage`，1）比较。
// 这个 1 之所以不是默认值，依据是**提单接口没有融资字段**：
// `SubmitOrder(ctx, symbol, direction, orderType, quantity, price)` 结构上只能下
// 现金单。一旦有人给请求加上 `leverage` / `margin` 字段却没同步接上这道门，
// 那个 1 就变成下一个「0 等于不限」——本用例必须红。

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualOrderRequestHasNoLeverageField(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(createOrderRequest{})
	require.GreaterOrEqual(t, typ.NumField(), 4,
		"自证：请求结构必须真的被读到字段（否则本判据空转）")

	banned := []string{"lever", "margin", "financ", "杠杆", "融资"}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		jsonTag := strings.ToLower(field.Tag.Get("json"))
		fieldName := strings.ToLower(field.Name)
		for _, word := range banned {
			if strings.Contains(jsonTag, word) || strings.Contains(fieldName, word) {
				t.Fatalf("createOrderRequest 新增了融资/杠杆字段 %s（json=%q）。\n"+
					"加字段必须同批接上硬边界门的杠杆裁决（risk.ManualOrderLeverage 不再是结构事实，\n"+
					"要改成真实输入），并更新 docs/TASKS.md 的 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 与 ADR。",
					field.Name, jsonTag)
			}
		}
	}

	// 判据本体：handler 必须显式使用结构性常量，而不是自己写一个 1 字面量。
	source := readHandlerSource(t)
	assert.Contains(t, source, "risk.ManualOrderLeverage",
		"handler 必须用 risk.ManualOrderLeverage（结构性事实的唯一来源），不得自带字面量")
}

func readHandlerSource(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile("handlers_execution.go")
	require.NoError(t, err)
	require.NotEmpty(t, content, "读不到 handlers_execution.go —— 判据会空转")
	return string(content)
}

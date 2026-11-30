// E-V09-1 / I-V09.P1：非图灵 DSL 的**词法白名单**。
//
// 判据（设计 §3 E-V09-1）：非法语法必须拒绝。DSL 只允许数据字段、字面量、
// 已登记算子与算术/比较/逻辑；循环、分支语句、函数定义（递归载体）、模块
// 导入、动态求值、IO/网络、并发等构造在**解析期**就失败，不进入「未知算子」
// 的泛化报错。
package expression

import (
	"strings"
	"testing"
)

// TestRejectNonTuring 逐条钉住被拒绝的非图灵构造。
func TestRejectNonTuring(t *testing.T) {
	rejected := []struct {
		name    string
		formula string
	}{
		// 循环 / 分支语句
		{"for 循环", "for(close, 5)"},
		{"while 循环", "while(close > 0)"},
		{"loop 循环", "loop(close)"},
		{"if 分支", "if(close > 0, 1, 0)"},
		{"switch 分支", "switch(close)"},
		{"return 控制流", "return(close)"},
		// 函数定义（递归的载体）
		{"function 定义", "function(close)"},
		{"def 定义", "def(close)"},
		{"lambda 定义", "lambda(close)"},
		// 导入 / 动态求值
		{"import 导入", "import(close)"},
		{"require 导入", "require(close)"},
		{"eval 动态求值", "eval(close)"},
		{"exec 动态执行", "exec(close)"},
		// IO / 网络 / 系统
		{"read IO", "read(close)"},
		{"write IO", "write(close)"},
		{"system 调用", "system(close)"},
		{"sleep 调用", "sleep(1)"},
		{"http 网络", "http(close)"},
		// 并发
		{"go 并发", "go(close)"},
		{"await 并发", "await(close)"},
		// 赋值 / 语句分隔 / 字符串 / 数组 / 代码块
		{"赋值语句", "close = 1"},
		{"语句分隔符", "close; close"},
		{"字符串字面量", `"close"`},
		{"数组下标", "close[0]"},
		{"代码块", "{close}"},
		{"注释", "close # comment"},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewParser().Parse(tc.formula)
			if err == nil {
				t.Fatalf("非法语法 %q 解析通过了 —— 非图灵白名单失效", tc.formula)
			}
			// 保留字类必须给出「非图灵」定向报错，而不是泛化的 unexpected token。
			if strings.Contains(tc.formula, "(") && !strings.Contains(tc.formula, "=") &&
				!strings.ContainsAny(tc.formula, ";\"[]{}#") {
				if !strings.Contains(err.Error(), "非图灵") {
					t.Errorf("保留字 %q 的报错没有点名非图灵构造：%v", tc.formula, err)
				}
			}
		})
	}
}

// TestNonTuringWhitelistKeepsLegalDSL 防误杀：合法表达式与同名数据字段
// （`open` 是行情字段，不能被当成保留字）必须照常解析。
func TestNonTuringWhitelistKeepsLegalDSL(t *testing.T) {
	legal := []string{
		"close > 0 AND open > 0",
		"NOT close > 0",
		"ts_mean(close, 5)",
		"close + open",
		"cs_rank(close / open)",
	}
	for _, formula := range legal {
		parsed, err := NewParser().Parse(formula)
		if err != nil {
			t.Fatalf("合法表达式 %q 被拒：%v", formula, err)
		}
		if err := parsed.Validate(); err != nil {
			t.Errorf("合法表达式 %q 未过闸门：%v", formula, err)
		}
	}
}

// TestNonTuringUserFunctionsRejectedByGate 钉住另一半：`f(close)` 这类
// 「自定义函数」在语法上只是一个函数调用节点，解析期无法判定；闸门必须
// 以「未登记算子」拒绝 —— DSL 没有用户函数/递归的求值能力。
func TestNonTuringUserFunctionsRejectedByGate(t *testing.T) {
	for _, formula := range []string{"f(close)", "recursive(close, close)", "open(close)"} {
		parsed, err := NewParser().Parse(formula)
		if err != nil {
			continue // 解析期已拒，同样满足「不可求值」
		}
		if err := parsed.Validate(); err == nil {
			t.Errorf("自定义函数 %q 过了闸门 —— DSL 不允许未登记算子/用户函数", formula)
		}
	}
}

package backtest

// V3A-03 / R2-2 的判据：run 身份的形状校验必须「空=未绑定、非空=64 位小写 hex」。

import (
	"strings"
	"testing"
)

func TestValidateRunIdentity(t *testing.T) {
	valid := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		hash    string
		wantErr bool
	}{
		{"空表示未绑定", "", false},
		{"只有空白也算未绑定", "   ", false},
		{"合法 sha256", valid, false},
		{"长度不足", "abc", true},
		{"含大写", strings.Repeat("A", 64), true},
		{"非 hex 字符", "g" + strings.Repeat("a", 63), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRunIdentity(RunIdentity{DefinitionHash: tc.hash})
			if tc.wantErr {
				if err == nil {
					t.Fatal("应拒绝，实际通过")
				}
				return
			}
			if err != nil {
				t.Fatalf("意外失败：%v", err)
			}
		})
	}
}

// TestValidateRunIdentityProtocolHash：protocol_hash 与 definition_hash 同一条形状约束（V3A-05 / R2-3）。
func TestValidateRunIdentityProtocolHash(t *testing.T) {
	valid := strings.Repeat("b", 64)
	cases := []struct {
		name    string
		hash    string
		wantErr bool
	}{
		{"空表示未绑定", "", false},
		{"合法 sha256", valid, false},
		{"长度不足", "abc", true},
		{"含大写", strings.Repeat("B", 64), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRunIdentity(RunIdentity{ProtocolHash: tc.hash})
			if tc.wantErr {
				if err == nil {
					t.Fatal("应拒绝，实际通过")
				}
				return
			}
			if err != nil {
				t.Fatalf("意外失败：%v", err)
			}
		})
	}
}

// TestRunIdentityHasIdentity：只有定义 / 协议 / 宇宙 / 标签任一非空才算带身份，
// 决定是否要求内核实现 RunIdentityAware。
func TestRunIdentityHasIdentity(t *testing.T) {
	cases := map[string]struct {
		id   RunIdentity
		want bool
	}{
		"全空":   {RunIdentity{}, false},
		"只有空白": {RunIdentity{DefinitionHash: "  ", UniverseRef: "\t"}, false},
		"定义":   {RunIdentity{DefinitionHash: strings.Repeat("a", 64)}, true},
		"协议":   {RunIdentity{ProtocolHash: strings.Repeat("b", 64)}, true},
		"宇宙引用": {RunIdentity{UniverseRef: "orchestration://universe/u-1"}, true},
		"标签引用": {RunIdentity{LabelRef: "orchestration://label/l-1"}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.id.HasIdentity(); got != tc.want {
				t.Fatalf("HasIdentity() = %v, want %v", got, tc.want)
			}
		})
	}
}

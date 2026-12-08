package storage

// V3A-03 / R2-1 的判据：definition_hash 与 definition_binding 必须是**一致的两值事实**。
//
// 这些用例不碰数据库 —— 它们钉的是写库前的规范化：自相矛盾的输入必须被拒绝，
// 未显式给状态时按 hash 推导，且空 hash 永远不能变成 bound。

import (
	"strings"
	"testing"

	"tellurion/pkg/persistence"
)

func TestNormalizeDefinitionBinding(t *testing.T) {
	hash := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		rec     persistence.RunProvenanceRecord
		want    string
		wantErr bool
	}{
		{"未给任何字段按未绑定", persistence.RunProvenanceRecord{}, DefinitionUnbound, false},
		{"只给合法 hash 推成 bound", persistence.RunProvenanceRecord{DefinitionHash: hash}, DefinitionBound, false},
		{"hash 与 bound 一致", persistence.RunProvenanceRecord{DefinitionHash: hash, DefinitionBinding: DefinitionBound}, DefinitionBound, false},
		{"空 hash + unbound 一致", persistence.RunProvenanceRecord{DefinitionBinding: DefinitionUnbound}, DefinitionUnbound, false},
		{"空 hash 却声称 bound", persistence.RunProvenanceRecord{DefinitionBinding: DefinitionBound}, "", true},
		{"非空 hash 却声称 unbound", persistence.RunProvenanceRecord{DefinitionHash: hash, DefinitionBinding: DefinitionUnbound}, "", true},
		{"hash 长度不对", persistence.RunProvenanceRecord{DefinitionHash: "abc"}, "", true},
		{"hash 含大写", persistence.RunProvenanceRecord{DefinitionHash: strings.Repeat("A", 64)}, "", true},
		{"未知状态", persistence.RunProvenanceRecord{DefinitionBinding: "verified"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeDefinitionBinding(&tc.rec)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应拒绝，实际返回 %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外失败：%v", err)
			}
			if got != tc.want {
				t.Fatalf("binding = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNormalizeProtocolBinding 钉住 protocol_hash 与 definition_hash 同一套两值事实口径（V3A-05 / R2-3）。
func TestNormalizeProtocolBinding(t *testing.T) {
	hash := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		rec     persistence.RunProvenanceRecord
		want    string
		wantErr bool
	}{
		{"未给任何字段按未绑定", persistence.RunProvenanceRecord{}, DefinitionUnbound, false},
		{"只给合法 hash 推成 bound", persistence.RunProvenanceRecord{ProtocolHash: hash}, DefinitionBound, false},
		{"空 hash 却声称 bound", persistence.RunProvenanceRecord{ProtocolBinding: DefinitionBound}, "", true},
		{"非空 hash 却声称 unbound", persistence.RunProvenanceRecord{ProtocolHash: hash, ProtocolBinding: DefinitionUnbound}, "", true},
		{"hash 长度不对", persistence.RunProvenanceRecord{ProtocolHash: "abc"}, "", true},
		{"hash 含大写", persistence.RunProvenanceRecord{ProtocolHash: strings.Repeat("A", 64)}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeProtocolBinding(&tc.rec)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应拒绝，实际返回 %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外失败：%v", err)
			}
			if got != tc.want {
				t.Fatalf("binding = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRunProvenanceProtocolRefsDDLIsInSequence 防「变量说建了、序列没跑」的漂移。
func TestRunProvenanceProtocolRefsDDLIsInSequence(t *testing.T) {
	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range RunProvenanceProtocolRefsDDL {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺这段 DDL（Migration 084 没接进 allMigrationStatements？）：\n%s", want)
		}
	}
}

func TestIsLowerHex64(t *testing.T) {
	cases := map[string]bool{
		strings.Repeat("0", 64):       true,
		strings.Repeat("f", 64):       true,
		strings.Repeat("F", 64):       false,
		strings.Repeat("a", 63):       false,
		strings.Repeat("a", 64) + "a": false,
		"g" + strings.Repeat("a", 63): false,
		"":                            false,
		strings.Repeat("a", 63) + "-": false,
	}
	for in, want := range cases {
		if got := isLowerHex64(in); got != want {
			t.Fatalf("isLowerHex64(%q) = %v, want %v", in, got, want)
		}
	}
}

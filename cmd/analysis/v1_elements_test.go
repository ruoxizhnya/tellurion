package main

// B5 判据（二）：V1 五要素**逐项如实**。
//
// 这条测试就是「不许为了变绿补一份看起来像验收的报告」的机器形态：
//   - 每一项的状态必须与仓里真实存在的证据一致（present 的坐标文件必须真的在）；
//   - absent 的必须写清缺什么，且它点名的缺件确实不存在（有人偷偷补了目录/
//     报告，这里会红，逼着把真实状态重新登记）；
//   - 谁把某一项从 absent 改成 present 却不给坐标，这里当场红。

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/evidence"
)

// repoRelative 把测试进程的 cwd（cmd/analysis）折成仓根相对路径。
func repoRelative(t *testing.T, rel string) string {
	t.Helper()
	return "../../" + rel
}

func TestV1ElementsReport(t *testing.T) {
	// 2026-12-01 实测：E-V44-1 只有事件引擎 + 风控两腿，湖/宽表归 data 仓；
	// 2026-12-07 起 E-V44-2（OOS 真栈）与 E-V44-3（身份，单元 + 库层）均已入库。
	// 状态写死在这里是**故意的** —— 它必须与证据同步改。
	// 2026-12-01 真栈实测（reports/v2/E-V44-1/real-stack.md）：事件内核未注册
	// （kernel event_kernel → 400），所以 event_engine 从 present 下调为 absent；
	// 风控防火墙保留 present（真栈有实际拒绝与读面），但带「四道门未评估」的保留。
	wantStatus := map[string]evidence.Status{
		"file_lake":        evidence.StatusAbsent,
		"wide_table":       evidence.StatusAbsent,
		"event_engine":     evidence.StatusAbsent,
		"risk_firewall":    evidence.StatusPresent,
		"oos_and_identity": evidence.StatusAbsent,
	}

	elements := v1Elements()
	require.Len(t, elements, 5, "五要素必须逐项在场（缺项要报 absent，不是消失）")

	seen := map[string]bool{}
	for _, element := range elements {
		require.False(t, seen[element.Element], "要素 %s 重复登记", element.Element)
		seen[element.Element] = true

		want, ok := wantStatus[element.Element]
		require.True(t, ok, "未登记的要素 %s：五要素词表变了必须同步改判据", element.Element)
		require.Equal(t, want, element.Status,
			"要素 %s 的状态与实测不符：有证据才可 present，没有就是 absent（不许为了变绿改状态）", element.Element)

		switch element.Status {
		case evidence.StatusPresent:
			require.NotEmpty(t, element.Refs, "present 的 %s 必须给证据坐标", element.Element)
			require.Empty(t, element.Missing, "present 的 %s 不该再写缺什么", element.Element)
			for _, ref := range element.Refs {
				path := strings.SplitN(ref, " ", 2)[0]
				_, err := os.Stat(repoRelative(t, path))
				require.NoError(t, err, "要素 %s 的坐标 %s 在仓里不存在——present 不能只写在代码里", element.Element, path)
			}
		case evidence.StatusAbsent:
			require.NotEmpty(t, element.Missing, "absent 的 %s 必须写清缺什么", element.Element)
			require.Empty(t, element.Refs, "absent 的 %s 不得带「看起来像证据」的坐标", element.Element)
			// 缺席结论必须指到真栈实测记录：只写「没有」而不说查了什么，就是没做。
			require.Contains(t, element.Missing, "reports/v2/E-V44-1/real-stack.md §",
				"absent 的 %s 必须指向真栈实测章节（查了什么、为什么算没有）", element.Element)
		}
	}

	// 真栈实测记录本身必须存在（absent 结论的坐标来源）。
	_, err := os.Stat(repoRelative(t, "reports/v2/E-V44-1/real-stack.md"))
	require.NoError(t, err, "五要素真栈实测报告不存在：登记面的状态就没有可复核的来源")

	// E-V44-2 已按真栈 WFA 产出 ⇒ 报告必须真在；E-V44-3（身份）2026-12-07 已入库。
	_, err = os.Stat(repoRelative(t, "reports/v2/E-V44-2/oos.md"))
	require.NoError(t, err, "E-V44-2 已登记为「产出」，报告必须存在（absent 的理由不能再是「报告不存在」）")

	// 2026-12-07 起 E-V44-3 已在库（单元 + 库层身份证据）。OOS+身份一档的证据变了 ⇒
	// 必须重新登记，但**重新登记的是理由，不是状态**：那份报告 §6 自己写明 HTTP 真栈探针
	// `environment_failed`，真栈 version_hash 非空这一条仍未取得 —— 改成 present 就是拿
	// 单元 + 库层证据冒充真栈证据。
	_, err = os.Stat(repoRelative(t, "reports/v2/E-V44-3/real-stack.md"))
	require.NoError(t, err, "E-V44-3 已入库：absent 的理由必须指向它，不能再说「报告不存在」")

	var oos *championEvidenceElement
	for i := range elements {
		if elements[i].Element == v1ElementOOSAndID {
			oos = &elements[i]
		}
	}
	require.NotNil(t, oos, "oos_and_identity 必须仍在五要素里")
	require.Contains(t, oos.Missing, "E-V44-3", "E-V44-3 已入库：absent 的理由必须点名它")
	require.Contains(t, oos.Missing, "environment_failed",
		"E-V44-3 §6 的真栈缺口必须在理由里写明，否则「报告存在」会被读成「真栈通过」")
}

// TestV1ElementsClassAggregates：聚合状态只在五项全有证据时才是 present。
func TestV1ElementsClassAggregates(t *testing.T) {
	class := v1ElementsClassOf()
	require.Equal(t, evidence.ClassV1Elements, class.Class)
	require.Equal(t, evidence.StatusAbsent, class.Status, "五要素缺四项，聚合不得报 present")
	require.Contains(t, class.Reason, "缺 4 项")
	require.Contains(t, class.Reason, "file_lake=absent")
	require.Contains(t, class.Reason, "event_engine=absent", "事件内核真栈未注册：不得在聚合里报成 present")
	require.Contains(t, class.Reason, "risk_firewall=present")
	require.Len(t, class.Elements, 5, "逐项结论必须随类一起带出，不能折叠成一句")
}

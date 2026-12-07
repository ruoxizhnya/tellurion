package policy

import (
	"fmt"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// fingerprint 把 Target 压成可逐字节比较的字符串（含原因与权重，不依赖结构体打印细节）。
func fingerprint(t *testing.T, target Target) string {
	t.Helper()
	out := fmt.Sprintf("cash=%.12f|", target.CashRatio)
	for _, h := range target.Holdings {
		out += fmt.Sprintf("%s=%.12f;", h.Symbol, h.Weight)
	}
	out += "|"
	for _, r := range target.Reasons {
		out += fmt.Sprintf("%s=%s;", r.Symbol, r.Reason)
	}
	return out + "|" + mustHash(t, target.CashRatio, target.Holdings)
}

// TestPolicyDeterministicRepeat 是中央确定性闸门：同一 Input 连跑 200 次，
// 逐字节一致；候选输入顺序反转也不得改变输出（Go map 迭代序不得泄漏到结果里）。
func TestPolicyDeterministicRepeat(t *testing.T) {
	in := goldenInput()
	want := fingerprint(t, mustBuild(t, in))

	reversed := make([]Candidate, 0, len(in.Candidates))
	for i := len(in.Candidates) - 1; i >= 0; i-- {
		reversed = append(reversed, in.Candidates[i])
	}
	reversedCurrent := make([]cdom.TargetHolding, 0, len(in.Current))
	for i := len(in.Current) - 1; i >= 0; i-- {
		reversedCurrent = append(reversedCurrent, in.Current[i])
	}

	for i := 0; i < 200; i++ {
		var run Input
		if i%2 == 0 {
			run = in
		} else {
			run = Input{
				PolicyHash: in.PolicyHash,
				Policy:     in.Policy,
				Candidates: reversed,
				Current:    reversedCurrent,
				CashRatio:  in.CashRatio,
				Cost:       in.Cost,
			}
		}
		got := fingerprint(t, mustBuild(t, run))
		if got != want {
			t.Fatalf("第 %d 次运行的 Target 与基线不逐字节一致：\nwant=%s\ngot =%s", i, want, got)
		}
	}

	// 并列分数 + max_positions 截取：任何把「输入出现序」当 tie-break（也就是
	// 让 map 迭代序参与排序）的实现都会在这里翻车——同一 Input 连跑 200 次
	// 必然出现不同的被选标的集合。
	tiePolicy := basePolicy()
	tiePolicy.MaxPositions = 2
	tie := buildInput(tiePolicy, []Candidate{
		{Symbol: "AAA", Score: 0.5, Sector: "s1", Sigma: 0.2},
		{Symbol: "BBB", Score: 0.5, Sector: "s1", Sigma: 0.2},
		{Symbol: "CCC", Score: 0.5, Sector: "s2", Sigma: 0.2},
		{Symbol: "DDD", Score: 0.5, Sector: "s2", Sigma: 0.2},
		{Symbol: "EEE", Score: 0.1, Sector: "s3", Sigma: 0.2},
	})
	tieWant := fingerprint(t, mustBuild(t, tie))
	for i := 0; i < 200; i++ {
		if got := fingerprint(t, mustBuild(t, tie)); got != tieWant {
			t.Fatalf("并列分数第 %d 次运行的 Target 与基线不逐字节一致：\nwant=%s\ngot =%s", i, tieWant, got)
		}
	}
}

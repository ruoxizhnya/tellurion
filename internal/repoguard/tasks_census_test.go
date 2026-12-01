package repoguard

// 台账挂起计数守卫：`docs/TASKS.md` 顶部那行「挂起计数」必须与文件内各分区
// `### ` 条目标题里的 ⏸ 实际条数逐区一致；手改数字一位即红，并点名差在哪几条。
//
// 为什么（2026-12-01 台账专项）：同一个坑一夜摔过三次 —— `declarations_*`
// 三处计数不一致、门禁白名单里的陈旧条目、UI 台账里过期十几天还在指导派单的
// 陈述。手写计数只要靠人维护就一定会漂，而漂了没有任何东西会红。这里把
// 「写下的数字」与「条目的实际状态」钉成判据：条目状态是唯一真相，数字只是
// 它的投影 —— 修法永远是改数字，绝不是改条目状态去迁就数字。
//
// 边界：
//   - 只认 `### ` 条目标题行里的 ⏸；正文（图例、重开条件、施工记录）里出现 ⏸ 不算。
//   - 代码围栏内的行不参与解析：文档里贴的示例不算条目。
//   - 分区以 `## 一、` 这类编号标题切分；⏸ 条目若落在无编号分区下（如维护说明），
//     视为错误 —— 无法归属的条目必须先把分区补出来，不能悄悄不计。

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"tellurion/pkg/testutil/scan"
)

// tasksCensusMarker 是计数行必须携带的标记：它同时是「这行由判据维护、勿手改」
// 的说明，也是解析器的锚点（历史快照行「挂起计数 18 条」不含此标记，不会被误读）。
const tasksCensusMarker = "挂起计数（判据维护，勿手改）"

var (
	tasksSectionRe = regexp.MustCompile(`^##\s+([一二三四五六七八九十]+)、`)
	tasksEntryRe   = regexp.MustCompile(`^###\s+(\S+)`)
	tasksPairRe    = regexp.MustCompile(`§([一二三四五六七八九十]+)\s+(\d+)`)
	tasksTotalRe   = regexp.MustCompile(`合计\s+(\d+)`)
)

type tasksCensus struct {
	sections      []string            // 文件里出现的编号分区（按出现顺序）
	counts        map[string]int      // 分区 → 实际 ⏸ 条数
	ids           map[string][]string // 分区 → 实际 ⏸ 条目 ID（按出现顺序）
	declared      map[string]int      // 计数行里写的 分区 → 数字
	declaredTotal int
	actualTotal   int
	hasLine       bool
	scanned       int      // 扫到的 `### ` 条目总数（活性探针，不只是 ⏸）
	unassigned    []string // 落在无编号分区下的 ⏸ 条目
}

// parseTasksCensus 从台账正文里解析「实际挂起」与「计数行声明」两侧。
func parseTasksCensus(text string) tasksCensus {
	c := tasksCensus{
		counts:   map[string]int{},
		ids:      map[string][]string{},
		declared: map[string]int{},
	}
	section := ""
	seenSection := map[string]bool{}
	inFence := false

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" {
			continue
		}

		if strings.Contains(line, tasksCensusMarker) {
			c.hasLine = true
			for _, m := range tasksPairRe.FindAllStringSubmatch(line, -1) {
				n, err := strconv.Atoi(m[2])
				if err != nil {
					continue
				}
				c.declared[m[1]] = n
			}
			if m := tasksTotalRe.FindStringSubmatch(line); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil {
					c.declaredTotal = n
				}
			}
			continue
		}

		if m := tasksSectionRe.FindStringSubmatch(line); m != nil {
			section = m[1]
			if !seenSection[section] {
				seenSection[section] = true
				c.sections = append(c.sections, section)
			}
			continue
		}
		if strings.HasPrefix(line, "## ") {
			section = "" // 无编号分区：其下的 ⏸ 无法归属，单独记账
			continue
		}

		if strings.HasPrefix(line, "### ") {
			c.scanned++
			if !strings.Contains(line, "⏸") {
				continue
			}
			id := "（无法提取 ID）"
			if m := tasksEntryRe.FindStringSubmatch(line); m != nil {
				id = strings.Trim(m[1], "`")
			}
			if section == "" {
				c.unassigned = append(c.unassigned, id)
				continue
			}
			c.counts[section]++
			c.ids[section] = append(c.ids[section], id)
		}
	}

	for _, n := range c.counts {
		c.actualTotal += n
	}
	return c
}

// diffLines 返回「写的」与「实际的」全部差异；空 = 一致。
func (c tasksCensus) diffLines() []string {
	var diffs []string

	declaredOnly := make(map[string]bool, len(c.declared))
	for s := range c.declared {
		declaredOnly[s] = true
	}
	for _, s := range c.sections {
		delete(declaredOnly, s)
		decl, ok := c.declared[s]
		act := c.counts[s]
		switch {
		case !ok:
			diffs = append(diffs, fmt.Sprintf("§%s：计数行没写这个分区（实际 %d 条）", s, act))
		case decl != act:
			diffs = append(diffs, fmt.Sprintf("§%s：写的 %d，实际 %d（差 %+d）", s, decl, act, act-decl))
		}
	}
	var extra []string
	for s := range declaredOnly {
		extra = append(extra, s)
	}
	sort.Strings(extra)
	for _, s := range extra {
		diffs = append(diffs, fmt.Sprintf("§%s：计数行写了，但文件里没有这个编号分区", s))
	}

	if c.declaredTotal != c.actualTotal {
		diffs = append(diffs, fmt.Sprintf("合计：写的 %d，实际 %d（差 %+d）",
			c.declaredTotal, c.actualTotal, c.actualTotal-c.declaredTotal))
	}
	return diffs
}

// mismatchReport 把差异说成人能直接照着改的话：差几个、差在哪个分区、那几条是谁。
func (c tasksCensus) mismatchReport(diffs []string) string {
	var b strings.Builder
	b.WriteString("docs/TASKS.md 的「挂起计数」行与实际条目状态不一致" +
		"（口径：编号分区内 `### ` 条目标题含 ⏸）：\n")
	for _, d := range diffs {
		b.WriteString("  " + d + "\n")
	}
	var detail []string
	for _, s := range c.sections {
		decl, ok := c.declared[s]
		if ok && decl == c.counts[s] {
			continue
		}
		if len(c.ids[s]) == 0 {
			continue
		}
		detail = append(detail, fmt.Sprintf("  §%s 的实际挂起条目：%s", s, strings.Join(c.ids[s], " / ")))
	}
	if len(detail) > 0 {
		b.WriteString("命名（便于核对是哪几条）：\n")
		b.WriteString(strings.Join(detail, "\n") + "\n")
	}
	b.WriteString("修法：只把计数行改成实际值。条目状态是唯一真相 —— 不要为了让数字对上" +
		"而去改 `⏸`/`✅`，那等于用假账平账。")
	return b.String()
}

// TestTasksSuspendedCensusMatchesLedgerLine 是真正跑在仓内台账上的判据。
func TestTasksSuspendedCensusMatchesLedgerLine(t *testing.T) {
	t.Parallel()

	path := scan.Path(t, "docs", "TASKS.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读台账失败: %v", err)
	}
	c := parseTasksCensus(string(raw))

	// 活性探针：台账条目数远多于 40；扫空或解析根走偏时立刻红，而不是「零差异」假绿。
	scan.RequireScanned(t, c.scanned, 40, "台账条目（`### ` 标题）")

	if len(c.sections) == 0 {
		t.Fatalf("一个编号分区都没解析到 —— 分区标题格式变了（`## 一、…`），判据需要跟着改")
	}
	if !c.hasLine {
		t.Fatalf("台账顶部缺少计数行（需含标记 %q）。加一行带该标记的\n"+
			"  `> **%s**：§一 N · … · 合计 N`\n"+
			"本判据才能维护它；没有这一行就无法把「写下的数」与条目状态对上", tasksCensusMarker, tasksCensusMarker)
	}
	if len(c.unassigned) > 0 {
		t.Fatalf("这些 ⏸ 条目落在没有编号 `## 一、` 这类分区的区域，无法归属计数：%s\n"+
			"把条目挪进编号分区，或把该分区补成编号标题 —— 不能悄悄不计",
			strings.Join(c.unassigned, " / "))
	}

	if diffs := c.diffLines(); len(diffs) > 0 {
		t.Fatal(c.mismatchReport(diffs))
	}
}

// TestTasksCensusParser 钉住解析器本身：统计口径（只认标题行、认分区、围栏内不算）
// 与「改错一位必红」这两条性质不随文档改版而悄悄退化。
func TestTasksCensusParser(t *testing.T) {
	t.Parallel()

	const correct = `# TASKS

> **挂起计数（判据维护，勿手改）**：§一 2 · §二 0 · 合计 2

## 一、未做 / 挂起 / 外部依赖

### A-1 · 甲 [P1] ⏸

正文提到 ⏸ 不算条目。

### A-2 · 乙 [P2] ⏸

### A-3 · 丙 [P2] ✅ 2026-01-01

## 二、指针

### B-1 · 丁 [P3] ✅ 2026-01-01

` + "```\n### X-9 · 围栏里的伪条目 ⏸\n```\n"

	t.Run("一致时无差异", func(t *testing.T) {
		c := parseTasksCensus(correct)
		if diffs := c.diffLines(); len(diffs) != 0 {
			t.Fatalf("期望无差异，实际 %v", diffs)
		}
		if c.scanned != 4 {
			t.Fatalf("围栏内的伪条目不该计入，期望扫到 4 条，实际 %d", c.scanned)
		}
		if c.counts["一"] != 2 || c.counts["二"] != 0 {
			t.Fatalf("分区计数错: %v", c.counts)
		}
	})

	t.Run("改错一位必须红且点名条目", func(t *testing.T) {
		drifted := strings.Replace(correct, "§一 2 · §二 0 · 合计 2", "§一 1 · §二 0 · 合计 1", 1)
		c := parseTasksCensus(drifted)
		diffs := c.diffLines()
		if len(diffs) == 0 {
			t.Fatal("把 §一 的 2 改成 1 后判据仍无差异 —— 这条判据不会红，等于没建")
		}
		report := c.mismatchReport(diffs)
		for _, want := range []string{"§一", "写的 1，实际 2", "A-1", "A-2", "合计"} {
			if !strings.Contains(report, want) {
				t.Fatalf("失败信息缺少 %q，实际报告：\n%s", want, report)
			}
		}
	})

	t.Run("新增挂起条目而数字没改也要红", func(t *testing.T) {
		added := strings.Replace(correct, "### A-3 · 丙 [P2] ✅ 2026-01-01", "### A-3 · 丙 [P2] ⏸", 1)
		c := parseTasksCensus(added)
		if len(c.diffLines()) == 0 {
			t.Fatal("条目状态从 ✅ 改成 ⏸ 而计数行没动，判据必须红")
		}
	})

	t.Run("缺计数行要报缺行", func(t *testing.T) {
		c := parseTasksCensus(strings.Replace(correct, tasksCensusMarker, "旧口径", 1))
		if c.hasLine {
			t.Fatal("去掉标记后仍认为有计数行 —— 历史快照行会被误当活计数")
		}
	})

	t.Run("无编号分区下的挂起条目要报无法归属", func(t *testing.T) {
		orphan := correct + "\n## 维护本文件\n\n### Z-1 · 孤儿 ⏸\n"
		c := parseTasksCensus(orphan)
		if len(c.unassigned) != 1 || c.unassigned[0] != "Z-1" {
			t.Fatalf("期望登记 1 条无法归属的挂起条目 Z-1，实际 %v", c.unassigned)
		}
	})
}

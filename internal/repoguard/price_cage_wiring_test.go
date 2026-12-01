package repoguard

// 结构护栏：价格笼子**保持未接线**（REV-25 冻结）。
//
// 为什么需要它：`pkg/trading/price_cage.go` 实现了 A 股申报价格笼子（沪深主板
// ±2%），但 `SetPriceCageValidator` 在生产路径上**零调用方**——`paper_session`
// 接了 `SetCurrentBarProvider`，却没接笼子。于是「core 侧限价单做过笼子
// 校验」是一个很容易被读出来的错误结论：代码在、测试绿、实现正确，只是没接。
//
// 本仓对这类状态的一贯处理是「显式冻结 + 机械执法」（先例：package_wiring_test
// 的 unwiredPackages、retiredPackages）。价格笼子挂在 pkg/trading 内部、不在包级
// 白名单里，所以用本文件单独钉住：
//
//  1. 「谁定义了这个 setter」与「谁允许调用它」是**两张表**；
//  2. 每张表按**次数**钉死（见 wiring_sites_test.go）：新增一处调用即红，
//     少一处（条目失效）也红；
//  3. 一旦真的接线，本测试**变红**，强制接线者回来把 REV-25 的冻结记录
//     （pkg/trading/price_cage.go 文件头 + docs/SPEC.md「价格笼子状态」节）改成
//     「已接线」。两处同步是 ODR-067 的纪律：授权/状态与文档相反时必须两处一起改。
//
// 为什么不再用「允许出现 `SetPriceCageValidator(` 的文件白名单」：那张表把
// 定义文件（`engine.go` / `order_manager.go`）和「允许的调用点」混在一起，
// 判据只问「文件在不在表里」。后果是**局部失明** —— 往被豁免的 `engine.go`
// 里新加一处真实接线调用看不见，而 `engine.go` 正是最可能的接线点。
// 现在 `engine.go` 的允许量是「定义 1 + 内部转发 1」，多一处就红。
//
// 这不是「不许接线」的禁令——是「接线必须是一次显式动作，且文档跟着改」。

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"

	"tellurion/pkg/testutil/scan"
)

// priceCageDefinitions 是 `SetPriceCageValidator` 的**定义表**：谁实现了这个方法。
//
// 定义本身不是接线（接线是**调用** setter 的那个点），所以定义与调用点分表。
var priceCageDefinitions = []wiringRule{
	{
		Path:        "pkg/trading/engine.go",
		Definitions: 1,
		Calls:       1,
		Reason: "LiveEngine 的 setter 定义 + 向 OrderManager 的同名转发" +
			"（同一个 setter 的内部传递，不是接线）",
	},
	{
		Path:        "pkg/trading/order_manager.go",
		Definitions: 1,
		Reason:      "OrderManager 侧的 setter 实现（笼子校验器与参考价来源由它持有）",
	},
}

// priceCageCallSites 是**允许的接线点**表。现在是空的 —— 这正是「未接线」
// （REV-25 冻结）：生产代码里没有任何地方调用这个 setter。
//
// 空表不等于不检查：判据按次数钉住，任何生产文件里多出一处调用都会红。
// 真要接线，在这里登记接线点并写明理由，同时改两处文档。
var priceCageCallSites []wiringRule

// TestPriceCageStaysUnwired 断言生产代码里没有接线点。
func TestPriceCageStaysUnwired(t *testing.T) {
	t.Parallel()

	assertWiringSites(t, "SetPriceCageValidator", priceCageDefinitions, priceCageCallSites,
		"这不是禁止接线：REV-25 把「未接线」冻结成显式状态，接线时必须同步做三件事：\n"+
			"  1. 把接线点登记进 priceCageCallSites（并写明为什么是这里）；\n"+
			"  2. 改 pkg/trading/price_cage.go 文件头的「未接线」块为「已接线」；\n"+
			"  3. 改 docs/SPEC.md「价格笼子（Price Cage）状态」一节。\n"+
			"两处文档同步是 ODR-067 的纪律。")
}

// TestPriceCageFreezeRecordStaysHonest 断言冻结记录本身还在。
//
// 为什么连文档一起钉：本护栏的语义是「未接线 + 写明未接线」。只钉代码不钉文档，
// 会出现「注释被人顺手删掉、测试照样绿」的状态——那时读者又回到最初的误解里。
func TestPriceCageFreezeRecordStaysHonest(t *testing.T) {
	t.Parallel()

	code, err := os.ReadFile(scan.Path(t, "pkg", "trading", "price_cage.go"))
	if err != nil {
		t.Fatalf("读 pkg/trading/price_cage.go 失败: %v", err)
	}
	assert.Contains(t, string(code), "未接线（REV-25 冻结",
		"price_cage.go 文件头的冻结说明被删了——读者会误以为笼子已生效")
	assert.Contains(t, string(code), "实盘接入前必须接",
		"冻结说明必须写明「实盘接入前必须接」这个前置条件")

	spec, err := os.ReadFile(scan.Path(t, "docs", "SPEC.md"))
	if err != nil {
		t.Fatalf("读 docs/SPEC.md 失败: %v", err)
	}
	assert.Contains(t, string(spec), "价格笼子（Price Cage）状态：**未接线**",
		"docs/SPEC.md 的价格笼子状态节被删了——与代码注释必须两处同步（ODR-067）")
}

// Package scan 是结构性护栏（守门测试）共用的扫描底座：**绝对扫描根** +
// **扫描规模自证**。
//
// 为什么需要它（2026-12-01 门禁专项：59 处目录遍历逐个读过回调与断言）：
//
//  1. 扫描根写成相对路径（`filepath.Join("..", "..")`）时，`filepath.WalkDir`
//     的第一个 entry 就是 `..` 本身（`d.Name() == ".."`）。任何「跳过隐藏目录」
//     的剪枝（`strings.HasPrefix(name, ".")`）会在第一步把整棵树剪掉 —— 守卫
//     于是零命中、恒绿。`clip_provenance` 的护栏就这么空转了很久。
//     这里的根一律 `filepath.Abs`，并断言它确实是仓根（`go.mod` 在）：根一旦
//     走偏立刻红，而不是安静地扫到零个文件。让成因消失，比要求每个作者记得写
//     `path != root` 可靠。
//  2. 「零命中」只有在「真扫到了东西」的前提下才有意义。每个遍历都必须报出
//     自己扫了多少个文件，并与一个保守下限比较 —— 走空即红。
//     下限取「明显低于实际规模」的保守值：它是守卫的活性探针，不是覆盖率指标，
//     所以宁可低到几乎不会因正常增删而误伤，也不能高到要人反复调。
package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// RepoRoot 返回仓库根的**绝对路径**。
//
// 测试进程的工作目录是所在包的目录（`go test` 的语义），因此 `../..` 对
// 「仓根下两级」的包成立。这里做两件事，让走偏变红而不是变绿：
//   - `filepath.Abs`：交给 `WalkDir` 的是绝对路径，其首个 entry 的 Name() 是
//     仓目录名而不是 `..`，隐藏目录剪枝不会误伤整棵树；
//   - `go.mod` 存在性自检：测试文件被搬到更深/更浅的目录时立刻失败，而不是
//     把仓外某个目录当成扫描根。
func RepoRoot(t testing.TB) string {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("解析仓根失败: %v", err)
	}
	st, err := os.Stat(filepath.Join(root, "go.mod"))
	if err != nil || st.IsDir() {
		t.Fatalf("仓根自检失败：%s 下没有 go.mod（err=%v）。"+
			"本函数假设调用方是「仓根下两级」的包；测试文件被搬动时请改这里，"+
			"不要退回相对路径扫描根 —— 相对根会在「跳过隐藏目录」的剪枝下把整棵树剪掉", root, err)
	}
	return root
}

// Path 返回仓库根下 elems 依次 Join 后的绝对路径。
func Path(t testing.TB, elems ...string) string {
	t.Helper()
	return filepath.Join(append([]string{RepoRoot(t)}, elems...)...)
}

// RequireScanned 断言一次扫描真的扫到了东西。
//
// what 是「扫的是什么」（如「生产 Go 文件」），用来把失败信息说成人话。
//
// min 必须是正数：`min <= 0` 等于「允许走空」，那种自证是安慰剂，所以这里
// 直接把 min<=0 判为失败 —— 破坏验证里「把下限改成 0」必须红，正是靠这一条。
func RequireScanned(t testing.TB, scanned, min int, what string) {
	t.Helper()

	if min <= 0 {
		t.Fatalf("扫描自证的下限是 %d（%s）—— 下限必须为正数：0 或负数等于「允许走空」，"+
			"自证就没有意义了", min, what)
	}
	if scanned < min {
		t.Fatalf("只扫到 %d 个%s（下限 %d）—— 扫描根走偏了，还是被扫描的东西被搬走了？"+
			"零命中必须建立在「真的扫到了东西」之上，否则本守卫会因走空而假绿", scanned, what, min)
	}
}

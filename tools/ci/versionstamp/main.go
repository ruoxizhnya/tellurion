// Command versionstamp 是 CORE-V2-P1A-ENGINE-VERSION-STAMP 的门禁探针：
// 把「留痕里的 engine_version 能反查到确实跑起来的那个构建」从注释变成可机械
// 判定的断言。
//
// 用法（CI）：
//
//	rev="$(git rev-parse HEAD)"
//	go run -ldflags "-X tellurion/pkg/backtest.versionOverride=$rev" \
//	  ./tools/ci/versionstamp -gate -expect="$rev"
//
// 三条判据：
//  1. -gate：标签不得退化（空 / devel / unknown），否则退出 1；
//  2. -expect：标签必须逐字等于期望值（CI 传 git rev-parse HEAD），否则退出 1；
//  3. 输出 source，缺注入时能看到标签是从 vcs.revision 还是模块版本来的。
//
// 为什么需要探针而不是只靠 go test：`go test` 的用例证明的是「派生规则」，
// 证不了「交给链接器的注入真的生效、且等于当前 commit」。探针与运行时共用
// backtest.EngineVersionStamp()，同一份派生逻辑，不存在第二套口径。
package main

import (
	"flag"
	"fmt"
	"os"

	"tellurion/pkg/backtest"
)

func main() {
	gate := flag.Bool("gate", false, "标签退化（空 / devel / unknown）时退出 1（本地调试可省略）")
	expect := flag.String("expect", "", "标签必须逐字等于该值（CI 传 git rev-parse HEAD）")
	flag.Parse()

	version, source := backtest.EngineVersionStamp()
	fmt.Printf("engine_version=%s\n", version)
	fmt.Printf("source=%s\n", source)

	if !*gate {
		return
	}
	if err := backtest.ValidateEngineVersionStamp(version); err != nil {
		fmt.Fprintf(os.Stderr, "engine version stamp: %v；source=%s（缺注入时检查 -ldflags -X tellurion/pkg/backtest.versionOverride）\n", err, source)
		os.Exit(1)
	}
	if *expect != "" && version != *expect {
		fmt.Fprintf(os.Stderr, "engine version stamp: 标签 %q != 期望 %q（source=%s）——留痕无法反查到当前构建\n", version, *expect, source)
		os.Exit(1)
	}
}

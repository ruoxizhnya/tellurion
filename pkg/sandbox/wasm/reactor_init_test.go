package wasm

// WASI reactor 约定的加载时序（2026-12-10 C5 真栈发现）：
// TinyGo / Go 的 wasip1 产物导出 `_initialize`，宿主必须先调它一次，运行时
// （栈 / 包级变量 / 分配器）才就绪；不调就直接调业务导出 = wasm trap
// `unreachable`。这条用例把顺序钉在单元测试里，因为真栈上的症状只有一句
// 「initialize: wasm error: unreachable」，看不出是宿主漏了一步。

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// buildReactorModule 造一个「业务导出依赖 _initialize 先跑」的模块：
// `_initialize` 把可变全局置 1；`initialize` 返回 global-1，所以只有顺序对了
// 才返回 0（宿主把非 0 当失败）。
func buildReactorModule(t *testing.T) []byte {
	t.Helper()
	m := &wasmModule{}
	// type 0 必须是 get_bar2（借用契约签名，只为让族自证落到 v2）。
	p, r := contractParamTypes(t, contracts.HostFnGetBar2)
	m.types = append(m.types, wasmFuncType{params: p, results: r})
	m.imports = append(m.imports, wasmImport{module: HostModuleName, name: contracts.HostFnGetBar2, typeIdx: 0})

	initType := uint32(len(m.types))
	m.types = append(m.types, wasmFuncType{params: []byte{valI32, valI32}, results: []byte{valI32}})
	onBarType := uint32(len(m.types))
	m.types = append(m.types, wasmFuncType{params: []byte{valI32}, results: []byte{valI64}})
	finType := uint32(len(m.types))
	m.types = append(m.types, wasmFuncType{results: []byte{valI64}})
	reactorType := uint32(len(m.types))
	m.types = append(m.types, wasmFuncType{})

	m.funcs = []uint32{initType, onBarType, finType, reactorType}
	m.codes = [][]byte{
		// initialize: global.get 0; i32.const 1; i32.sub  → 0 仅当 _initialize 先跑过
		{opGlobalGet, 0x00, opI32Const, 0x01, opI32Sub, opEnd},
		{opI64Const, 0x00, opEnd},
		{opI64Const, 0x00, opEnd},
		// _initialize: 置状态位
		{opI32Const, 0x01, opGlobalSet, 0x00, opEnd},
	}
	m.globals = []wasmGlobal{{valType: valI32, mutable: true}}
	m.memory = &wasmMemory{min: 1}

	base := m.funcIndexBase()
	m.export = []wasmExport{
		{name: "initialize", kind: expKindFunc, idx: base},
		{name: "on_bar", kind: expKindFunc, idx: base + 1},
		{name: "finalize", kind: expKindFunc, idx: base + 2},
		{name: reactorInitExport, kind: expKindFunc, idx: base + 3},
	}
	return m.encode()
}

func TestNewOnBarSession_RunsReactorInitializeBeforeBusinessExports(t *testing.T) {
	r := newHostRuntime(t)
	sb := NewSandbox(r, Config{})
	sess, err := sb.NewOnBarSession(context.Background(), buildReactorModule(t))
	require.NoError(t, err, "reactor 形状（带 _initialize）必须能加载")
	defer sess.Close()

	// initialize 的返回值由 `_initialize` 是否先跑决定：宿主漏调就会是 -1 ⇒ 这里红。
	require.NoError(t, sess.Initialize(context.Background(), nil),
		"宿主必须在业务导出之前执行 _initialize，否则 TinyGo 运行时不就绪")
}

// 反证腿：没有 _initialize 导出的模块不受影响（手写 WAT / 老 fixture 不导出它）。
func TestNewOnBarSession_WithoutReactorExportStillLoads(t *testing.T) {
	sess, err := newSessionWith(t, []string{contracts.HostFnGetBar2}, nil, nil, 1)
	require.NoError(t, err)
	defer sess.Close()

	require.NoError(t, sess.Initialize(context.Background(), nil))
	_, ok := sess.HostRegion()
	assert.False(t, ok)
}

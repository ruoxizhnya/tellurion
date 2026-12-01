package champion

// I-V44.P6 读面补充：保留失败原因的冻结状态读取。
//
// `State()` 把所有失败统一包成 `ErrFreezeStoreMissing`（语义是「状态不可判定」），
// 这对调用方「不能当成未冻结」是对的，但 HTTP 读面需要把「链断」「日志不可读」
// 「日志不自洽」分成不同的 503 code —— 否则排障时三个完全不同的故障看起来
// 一模一样，值班的人只能去翻库。
//
// 本方法只做一件事：成功的返回值与 `State()` 逐字段一致，失败时返回**底层
// 原因**（`ErrFreezeChainBroken` / `ErrFreezeInvalid` / store 自身的错误）。
// `State()` 的行为不变，既有调用方不受影响。

import (
	"context"
	"fmt"
)

// StateDetailed 读取冻结状态并保留失败原因（供读面分类错误码）。
func (f *V1Freeze) StateDetailed(ctx context.Context) (FreezeState, error) {
	if f == nil {
		return FreezeState{}, fmt.Errorf("%w: 冻结入口为 nil", ErrFreezeStoreMissing)
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	events, err := f.store.Events(ctx)
	if err != nil {
		// 底层错误原样上抛（含 ErrFreezeChainBroken）；读面据此给不同 code。
		return FreezeState{}, err
	}
	return replayFreezeEvents(events)
}

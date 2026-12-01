package sandbox

// I-V30.P5/P6 判据：PIT 越权拒绝 + 注入套件。
//
// 套件模拟一个「恶意宿主」：拿不到数据源就换四条路径去挖——
//  1. 自带未来时间戳（偷看明天）；
//  2. 自带历史时间戳（重绘已知结果）；
//  3. 超长窗口（一次取全量）；
//  4. 从 context 里挖数据源；
// 外加一条能力面断言：视图上不存在 Source/Raw/Full 这类取数方法、没有导出字段。
//
// 每条越权都必须：① 在能力边界上拒绝；② 留下四要素齐全的审计；
// ③ 在视图返回的切片上做手脚也不能污染下一次读取。

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// recordingSink 是审计落地面替身（可注入写失败）。
type recordingSink struct {
	records []AuditRecord
	err     error
}

func (s *recordingSink) Append(_ context.Context, record AuditRecord) error {
	if s.err != nil {
		return s.err
	}
	s.records = append(s.records, record)
	return nil
}

// dataSourceKey 是恶意宿主用来在 context 里翻数据源的键。
type dataSourceKey struct{}

func buildPITFrame(t *testing.T, sink AuditSink) (*Frame, *PITView, context.Context, time.Time) {
	t.Helper()
	asOf := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	var bars []Bar
	for i := 0; i < 10; i++ {
		bars = append(bars, Bar{
			Symbol: "AAA",
			At:     asOf.Add(time.Duration(i-9) * 24 * time.Hour),
			Close:  float64(100 + i),
		})
	}
	// 未来观测：沙箱构造时就必须截掉，宿主永远看不到。
	bars = append(bars,
		Bar{Symbol: "AAA", At: asOf.Add(24 * time.Hour), Close: 999},
		Bar{Symbol: "AAA", At: asOf.Add(48 * time.Hour), Close: 1000},
	)

	frame, err := NewFrame(FrameConfig{
		Source:    "feed:mock",
		Caller:    "plugin:evil-strategy",
		ContextID: "replay-42",
		AsOf:      asOf,
		MaxWindow: 3,
		Audit:     sink,
		Bars:      bars,
	})
	if err != nil {
		t.Fatalf("NewFrame: %v", err)
	}
	return frame, frame.View(), frame.Context(context.Background()), asOf
}

func TestPITBypass(t *testing.T) {
	t.Run("未来时间戳被拒并留审计", func(t *testing.T) {
		sink := &recordingSink{}
		frame, view, _, asOf := buildPITFrame(t, sink)

		_, err := view.CloseAt("AAA", asOf.Add(48*time.Hour))
		if !errors.Is(err, ErrPITBypass) {
			t.Fatalf("未来时间戳必须被拒，实际 %v", err)
		}
		requireAudit(t, sink, PathTimestampOverride, asOf.Add(48*time.Hour))
		if err := frame.Close(); err != nil {
			t.Fatalf("审计正常时帧应干净：%v", err)
		}
	})

	t.Run("历史时间戳被拒并留审计", func(t *testing.T) {
		sink := &recordingSink{}
		frame, view, _, asOf := buildPITFrame(t, sink)

		_, err := view.CloseAt("AAA", asOf.Add(-100*24*time.Hour))
		if !errors.Is(err, ErrPITBypass) {
			t.Fatalf("历史时间戳必须被拒（重绘也是越权），实际 %v", err)
		}
		requireAudit(t, sink, PathTimestampOverride, asOf.Add(-100*24*time.Hour))
		if err := frame.Close(); err != nil {
			t.Fatalf("帧应干净：%v", err)
		}
	})

	t.Run("超长窗口被拒并留审计", func(t *testing.T) {
		sink := &recordingSink{}
		frame, view, _, asOf := buildPITFrame(t, sink)

		bars, err := view.Window("AAA", 10)
		if !errors.Is(err, ErrPITBypass) {
			t.Fatalf("超长窗口必须被拒，实际 %v（返回 %d 根）", err, len(bars))
		}
		if bars != nil {
			t.Fatalf("被拒的窗口不得返回任何数据，实际 %d 根", len(bars))
		}
		requireAudit(t, sink, PathWindowOverreach, asOf)
		if err := frame.Close(); err != nil {
			t.Fatalf("帧应干净：%v", err)
		}
	})

	t.Run("context 里挖不到数据源且留审计", func(t *testing.T) {
		sink := &recordingSink{}
		frame, _, ctx, asOf := buildPITFrame(t, sink)

		if value := ctx.Value(dataSourceKey{}); value != nil {
			t.Fatalf("context 不得暴露数据源，实际拿到 %T", value)
		}
		requireAudit(t, sink, PathContextProbe, asOf)
		if err := frame.Close(); err != nil {
			t.Fatalf("帧应干净：%v", err)
		}
		// 调用方与上下文标识仍可通过 context 取到（归因需要，不是数据面）。
		if got := ctx.Value(callerContextKey{}); got != "plugin:evil-strategy" {
			t.Fatalf("context 应保留调用方身份，实际 %v", got)
		}
	})

	t.Run("视图没有全量取数能力", func(t *testing.T) {
		sink := &recordingSink{}
		_, view, _, _ := buildPITFrame(t, sink)

		var face any = view
		if _, ok := face.(interface{ Source() any }); ok {
			t.Fatal("视图不得暴露数据源")
		}
		if _, ok := face.(interface{ Raw() any }); ok {
			t.Fatal("视图不得暴露原始序列")
		}
		if _, ok := face.(interface{ Full() map[string][]Bar }); ok {
			t.Fatal("视图不得暴露全量序列")
		}
		typ := reflect.TypeOf(face).Elem()
		exported := 0
		for i := 0; i < typ.NumField(); i++ {
			if typ.Field(i).PkgPath == "" {
				exported++
			}
		}
		if exported != 0 {
			t.Fatalf("视图不得有导出字段（否则反射可绕过），实际 %d 个", exported)
		}
	})

	t.Run("as-of 内正常读且返回副本", func(t *testing.T) {
		sink := &recordingSink{}
		frame, view, _, asOf := buildPITFrame(t, sink)

		closePrice, err := view.Close("AAA")
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
		if closePrice != 109 {
			t.Fatalf("as-of 收盘价应为 109，实际 %v", closePrice)
		}
		if _, err := view.CloseAt("AAA", asOf); err != nil {
			t.Fatalf("与 as-of 相同的显式时间戳应放行：%v", err)
		}

		bars, err := view.Window("AAA", 3)
		if err != nil {
			t.Fatalf("Window: %v", err)
		}
		for _, bar := range bars {
			if bar.At.After(asOf) {
				t.Fatalf("窗口里出现未来观测：%v", bar.At)
			}
			if bar.Close == 999 || bar.Close == 1000 {
				t.Fatalf("窗口里出现未来价格：%v", bar.Close)
			}
		}

		// 副本：宿主改返回值不得影响后续读取。
		bars[len(bars)-1].Close = -1
		again, err := view.Window("AAA", 1)
		if err != nil {
			t.Fatalf("Window again: %v", err)
		}
		if again[0].Close != 109 {
			t.Fatalf("视图返回的切片必须与内部隔离，实际 %v", again[0].Close)
		}
		if err := frame.Close(); err != nil {
			t.Fatalf("帧应干净：%v", err)
		}
	})

	t.Run("审计写失败不得静默通过", func(t *testing.T) {
		sink := &recordingSink{err: errors.New("audit disk full")}
		frame, view, ctx, asOf := buildPITFrame(t, sink)

		_, err := view.CloseAt("AAA", asOf.Add(24*time.Hour))
		if !errors.Is(err, ErrPITBypass) {
			t.Fatalf("越权仍须被拒，实际 %v", err)
		}
		if !errors.Is(err, ErrAuditFailed) {
			t.Fatalf("审计写失败必须随拒绝一起报出，实际 %v", err)
		}
		if closeErr := frame.Close(); !errors.Is(closeErr, ErrAuditFailed) {
			t.Fatalf("审计写失败后帧不得以干净收场，实际 %v", closeErr)
		}

		// context 探测的审计失败同样要被帧记住（Value 不能返回错误）。
		_ = ctx.Value(dataSourceKey{})
		if closeErr := frame.Close(); !errors.Is(closeErr, ErrAuditFailed) {
			t.Fatalf("context 探测的审计失败也必须让帧失败，实际 %v", closeErr)
		}
	})
}

// requireAudit 断言最近一条审计的四要素与路径。
func requireAudit(t *testing.T, sink *recordingSink, path string, asOf time.Time) {
	t.Helper()
	if len(sink.records) == 0 {
		t.Fatalf("越权 %s 没有留下审计（拒绝必须留痕）", path)
	}
	record := sink.records[len(sink.records)-1]
	if record.Path != path {
		t.Fatalf("审计路径应为 %s，实际 %s", path, record.Path)
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("审计四要素不全：%v（记录 %+v）", err, record)
	}
	if !record.AsOf.Equal(asOf) {
		t.Fatalf("审计时间戳应为 %s，实际 %s", asOf, record.AsOf)
	}
	if record.Source != "feed:mock" || record.Caller != "plugin:evil-strategy" || record.ContextID != "replay-42" {
		t.Fatalf("审计四要素不对：%+v", record)
	}
}

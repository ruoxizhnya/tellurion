package docs

// 把 `docs/openapi.yaml` 当**规范**校验，而不是当字节流。
//
// 为什么需要：这份 spec 是 `go:embed` 直出的（`serveOpenAPISpec` 只做
// `c.Data(..., OpenAPISpec)`），全仓**没有任何地方真的解析它** —— 三条
// `TestServeOpenAPISpec_*` 只检查有没有 `openapi` / `paths` / `components` 几个
// 顶层键。所以一条语法错误、或一条指向不存在的 component 的 `$ref`，
// 可以一路合进主干：CI 全绿，Swagger UI 要到有人真的在浏览器里打开才报错。
//
// 触发这次补齐的具体情形：给 `POST /api/backtest` 加 `409` 时**新增了一条
// `$ref: '#/components/responses/ConflictPrecondition'`** —— 组件名打错一个字母，
// 上面那些测试一个都不会红。
//
// 用 `gopkg.in/yaml.v3` 而不是文本扫描：`$ref` 的解析是**结构化**的事，
// 文本扫描既会漏（缩进/引号变体）又会误报（注释里写了 `$ref`）。

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// resolveLocalRef 在文档内解析 `#/a/b/c`；不是本地引用或解析不到时返回 nil。
func resolveLocalRef(doc any, ref string) any {
	if !strings.HasPrefix(ref, "#/") {
		return nil // 外部引用，本测试不管
	}
	node := doc
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node, ok = m[part]
		if !ok {
			return nil
		}
	}
	return node
}

// collectRefs 深度遍历，收出每一条 `$ref` 及其位置。
func collectRefs(node any, path string, out *[][2]string) {
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if k == "$ref" {
				if s, ok := child.(string); ok {
					*out = append(*out, [2]string{path, s})
				}
				continue
			}
			collectRefs(child, path+"/"+k, out)
		}
	case []any:
		for i, child := range v {
			collectRefs(child, path+"/"+strconv.Itoa(i), out)
		}
	}
}

// TestOpenAPISpec_DatasetSnapshotFallbackStates 钉住数据集快照读面的契约：
// `fallback` 必须显式必填、`fallback_state` 的枚举必须完整覆盖
// none / previous / source_uncovered —— 否则「没有回退」与「回退来源未覆盖」
// 又会退回到靠零值区分。
func TestOpenAPISpec_DatasetSnapshotFallbackStates(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	path, ok := resolveLocalRef(doc, "#/paths/~1api~1datasets~1{hash}").(map[string]any)
	if !ok {
		t.Fatal("缺少 /api/datasets/{hash} 的契约条目")
	}
	get, ok := path["get"].(map[string]any)
	if !ok {
		t.Fatal("/api/datasets/{hash} 缺少 get 操作")
	}
	responses, ok := get["responses"].(map[string]any)
	if !ok {
		t.Fatal("/api/datasets/{hash} get 缺少 responses")
	}
	ok200, ok := responses["200"].(map[string]any)
	if !ok {
		t.Fatal("/api/datasets/{hash} 缺少 200 响应")
	}
	content, _ := ok200["content"].(map[string]any)
	jsonBody, _ := content["application/json"].(map[string]any)
	schemaRef, _ := jsonBody["schema"].(map[string]any)
	if schemaRef["$ref"] != "#/components/schemas/DatasetSnapshot" {
		t.Fatalf("200 响应应引用 DatasetSnapshot，实际 %v", schemaRef["$ref"])
	}

	schema, ok := resolveLocalRef(doc, "#/components/schemas/DatasetSnapshot").(map[string]any)
	if !ok {
		t.Fatal("缺少 DatasetSnapshot schema")
	}
	required := map[string]bool{}
	requiredList, ok := schema["required"].([]any)
	if !ok {
		t.Fatal("DatasetSnapshot 缺少 required 列表")
	}
	for _, item := range requiredList {
		required[item.(string)] = true
	}
	if !required["fallback"] {
		t.Error("`fallback` 必须是必填字段（上游没给时不得用零值冒充）")
	}
	if !required["fallback_state"] {
		t.Error("`fallback_state` 必须是必填字段（三态显式表达）")
	}
	if required["fallback_from"] {
		t.Error("`fallback_from` 不能必填：来源未覆盖正是它缺席时的状态")
	}

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("DatasetSnapshot 缺少 properties")
	}
	fallback, _ := props["fallback"].(map[string]any)
	if fallback["type"] != "boolean" {
		t.Errorf("`fallback` 应为 boolean，实际 %v", fallback["type"])
	}
	state, _ := props["fallback_state"].(map[string]any)
	enum, _ := state["enum"].([]any)
	if len(enum) != 3 {
		t.Fatalf("`fallback_state` 枚举应为 3 态，实际 %v", enum)
	}
	for i, want := range []string{"none", "previous", "source_uncovered"} {
		if enum[i] != want {
			t.Errorf("`fallback_state` 枚举第 %d 项应为 %q，实际 %v", i, want, enum[i])
		}
	}
}

// TestOpenAPISpec_OrderRiskChain 钉住 `POST /api/execution/orders` 的闸门链契约。
//
// 为什么必须在这里：实现里 `risk_chain`（总体结论 + 逐门三态 + 门序身份）已经存在，
// openapi 若不同步，UI 只能照实现抄类型并记「文档未同步」——「实现有、文档无」必须红。
func TestOpenAPISpec_OrderRiskChain(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	path, ok := resolveLocalRef(doc, "#/paths/~1api~1execution~1orders").(map[string]any)
	if !ok {
		t.Fatal("缺少 /api/execution/orders 的契约条目")
	}
	post, ok := path["post"].(map[string]any)
	if !ok {
		t.Fatal("/api/execution/orders 缺少 post 操作")
	}
	responses, _ := post["responses"].(map[string]any)
	created, ok := responses["201"].(map[string]any)
	if !ok {
		t.Fatal("缺少 201 响应")
	}
	content, _ := created["content"].(map[string]any)
	jsonBody, _ := content["application/json"].(map[string]any)
	schemaRef, _ := jsonBody["schema"].(map[string]any)
	if schemaRef["$ref"] != "#/components/schemas/CreateOrderResponse" {
		t.Fatalf("201 应引用 CreateOrderResponse（订单结果 + risk_chain），实际 %v", schemaRef["$ref"])
	}

	resp, ok := resolveLocalRef(doc, "#/components/schemas/CreateOrderResponse").(map[string]any)
	if !ok {
		t.Fatal("缺少 CreateOrderResponse schema")
	}
	allOf, _ := resp["allOf"].([]any)
	if len(allOf) != 2 {
		t.Fatalf("CreateOrderResponse 应为 allOf[OrderResult, {risk_chain}]，实际 %v", allOf)
	}
	extra, _ := allOf[1].(map[string]any)
	props, _ := extra["properties"].(map[string]any)
	chainProp, _ := props["risk_chain"].(map[string]any)
	if chainProp["$ref"] != "#/components/schemas/RiskChainReport" {
		t.Fatalf("risk_chain 应引用 RiskChainReport，实际 %v", chainProp["$ref"])
	}

	report, ok := resolveLocalRef(doc, "#/components/schemas/RiskChainReport").(map[string]any)
	if !ok {
		t.Fatal("缺少 RiskChainReport schema")
	}
	required := map[string]bool{}
	requiredList, _ := report["required"].([]any)
	for _, item := range requiredList {
		required[item.(string)] = true
	}
	for _, field := range []string{
		"preset", "verdict", "summary", "gate_order_version",
		"gate_order_hash", "evaluated", "not_evaluated", "gates",
	} {
		if !required[field] {
			t.Errorf("`%s` 必须是必填字段（否则缺失会被读成「没有问题」）", field)
		}
	}

	reportProps, _ := report["properties"].(map[string]any)
	verdict, _ := reportProps["verdict"].(map[string]any)
	verdictEnum, _ := verdict["enum"].([]any)
	for i, want := range []string{"adjudicated", "rejected", "not_adjudicated"} {
		if i >= len(verdictEnum) || verdictEnum[i] != want {
			t.Errorf("`verdict` 枚举第 %d 项应为 %q，实际 %v", i, want, verdictEnum)
		}
	}
	if len(verdictEnum) != 3 {
		t.Errorf("`verdict` 必须恰好三态，实际 %v", verdictEnum)
	}

	gates, _ := reportProps["gates"].(map[string]any)
	items, _ := gates["items"].(map[string]any)
	if items["$ref"] != "#/components/schemas/GateAssessment" {
		t.Fatalf("gates.items 应引用 GateAssessment，实际 %v", items["$ref"])
	}

	assessment, ok := resolveLocalRef(doc, "#/components/schemas/GateAssessment").(map[string]any)
	if !ok {
		t.Fatal("缺少 GateAssessment schema")
	}
	assessmentProps, _ := assessment["properties"].(map[string]any)
	status, _ := assessmentProps["status"].(map[string]any)
	statusEnum, _ := status["enum"].([]any)
	for i, want := range []string{"pass", "reject", "not_evaluated"} {
		if i >= len(statusEnum) || statusEnum[i] != want {
			t.Errorf("`status` 枚举第 %d 项应为 %q，实际 %v", i, want, statusEnum)
		}
	}
	if len(statusEnum) != 3 {
		t.Fatalf("`status` 必须恰好三态（含 not_evaluated），实际 %v", statusEnum)
	}
	if class, _ := assessmentProps["class"].(map[string]any); class == nil {
		t.Error("GateAssessment 缺少 class（否决/裁剪两类语义必须在契约里可见）")
	}
}

var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"options": true, "head": true, "patch": true, "trace": true,
}

// TestOpenAPISpec_BacktestCapitalIsRequired 钉住 AD-3：initial_capital 必填、无默认。
//
// 为什么文档比代码更危险：按 openapi 生成的客户端会照 `default: 1000000` 认为可以
// 不传，而服务端 AD-3 之后「未填与 0 都拒」。文档必须跟实现同向 fail-closed。
//
// 判据：required 里少了 initial_capital、或任何一处又冒出 `default`，本用例红。
func TestOpenAPISpec_BacktestCapitalIsRequired(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	// 三个请求体都走 RunBacktest，AD-3 一视同仁。
	for _, name := range []string{"BacktestRequest", "CreateJobRequest", "WalkForwardRequest"} {
		schema, ok := schemas[name].(map[string]any)
		if !ok {
			t.Fatalf("缺少请求体 schema %s", name)
		}
		required := map[string]bool{}
		requiredList, _ := schema["required"].([]any)
		for _, item := range requiredList {
			required[item.(string)] = true
		}
		if !required["initial_capital"] {
			t.Errorf("%s.required 必须含 initial_capital（AD-3：未填与 0 都拒，不是可选）", name)
		}

		props, _ := schema["properties"].(map[string]any)
		capital, ok := props["initial_capital"].(map[string]any)
		if !ok {
			t.Fatalf("%s 缺少 initial_capital 属性", name)
		}
		if _, hasDefault := capital["default"]; hasDefault {
			t.Errorf("%s.initial_capital 不得声明 default —— 服务端不会补 1e6，"+
				"按文档生成的客户端会以为可以不传", name)
		}
		if min, _ := capital["exclusiveMinimum"].(float64); min != 0 {
			t.Errorf("%s.initial_capital 必须有 exclusiveMinimum: 0（0 也是拒绝值）", name)
		}
		if rfr, ok := props["risk_free_rate"].(map[string]any); ok {
			if _, hasDefault := rfr["default"]; hasDefault {
				t.Errorf("%s.risk_free_rate 不得声明 default —— AD-4 是三态"+
					"（省略→配置层→0.03），省略不等于 0.03", name)
			}
		}
	}

	// 全文档兜底：任何位置都不许再出现「带 default 的 initial_capital」。
	var offenders []string
	walkMaps(doc, "doc", func(path string, node map[string]any) {
		capital, ok := node["initial_capital"].(map[string]any)
		if !ok {
			return
		}
		if _, hasDefault := capital["default"]; hasDefault {
			offenders = append(offenders, path+".initial_capital")
		}
	})
	if len(offenders) > 0 {
		t.Errorf("这些位置仍在给 initial_capital 声明默认值（AD-3 之后服务端不会补本金）：%v", offenders)
	}
}

// walkMaps 深度遍历 YAML 映射树，对每个映射回调一次。
func walkMaps(node any, path string, visit func(path string, node map[string]any)) {
	switch typed := node.(type) {
	case map[string]any:
		visit(path, typed)
		for key, child := range typed {
			walkMaps(child, path+"."+key, visit)
		}
	case []any:
		for i, child := range typed {
			walkMaps(child, fmt.Sprintf("%s[%d]", path, i), visit)
		}
	}
}

func TestOpenAPISpec_ParsesAsYAML(t *testing.T) {
	var doc any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("docs/openapi.yaml 解析失败（它是 embed 直出的，所以这个错只会在"+
			"有人打开 Swagger UI 时暴露）：%v", err)
	}

	root, ok := doc.(map[string]any)
	if !ok {
		t.Fatalf("顶层应当是映射，实际 %T", doc)
	}
	for _, key := range []string{"openapi", "info", "paths"} {
		if _, ok := root[key]; !ok {
			t.Fatalf("缺少顶层键 %q", key)
		}
	}
}

// 每一条本地 $ref 都必须解析得到 —— 打错一个 component 名字不该能过 CI。
func TestOpenAPISpec_EveryLocalRefResolves(t *testing.T) {
	var doc any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	var refs [][2]string
	collectRefs(doc, "", &refs)
	if len(refs) == 0 {
		t.Fatal("一条 $ref 都没收集到 —— 要么 spec 变了形，要么这个遍历是瞎的")
	}

	for _, r := range refs {
		where, ref := r[0], r[1]
		if resolveLocalRef(doc, ref) == nil {
			t.Errorf("$ref %q 解析不到（出现在 %s）", ref, where)
		}
	}
	t.Logf("本地 $ref 共 %d 条，全部可解析", len(refs))
}

// 每个 path 下的每个 HTTP 方法都必须有 responses。
func TestOpenAPISpec_EveryOperationHasResponses(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(OpenAPISpec, &doc); err != nil {
		t.Fatalf("解析失败：%v", err)
	}

	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatal("paths 应当是映射")
	}

	ops := 0
	for path, item := range paths {
		itemMap, ok := item.(map[string]any)
		if !ok {
			t.Errorf("%s 不是映射", path)
			continue
		}
		for method, op := range itemMap {
			if !httpMethods[strings.ToLower(method)] {
				continue
			}
			ops++
			opMap, ok := op.(map[string]any)
			if !ok {
				t.Errorf("%s %s 不是映射", strings.ToUpper(method), path)
				continue
			}
			if _, ok := opMap["responses"]; !ok {
				t.Errorf("%s %s 没有 responses", strings.ToUpper(method), path)
			}
		}
	}
	if ops == 0 {
		t.Fatal("一个操作都没遍历到 —— 这个测试是瞎的")
	}
	t.Logf("端点操作 %d 个", ops)
}

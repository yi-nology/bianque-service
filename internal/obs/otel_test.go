package obs

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// spanRecording 当前全局 tracer 起 span 是否 recording（noop=false，SDK=true）。
func spanRecording(t *testing.T) bool {
	t.Helper()
	_, sp := Tracer().Start(context.Background(), "tool_call.use_skill")
	defer sp.End()
	return sp.IsRecording()
}

// TestInitOTelDisabled 关闭配置：全局 provider 保持 noop——span 可正常走但不记录（零开销语义）。
func TestInitOTelDisabled(t *testing.T) {
	shutdown, err := InitOTel(context.Background(), conf.OTelConfig{Enable: false, Endpoint: "collector:4317"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shutdown(context.Background()) }()
	if spanRecording(t) {
		t.Fatal("关闭配置应装 noop TracerProvider（span 不 recording）")
	}
}

// TestInitOTelEndpointEmpty enable 开但 endpoint 空：仍 noop——无导出目标不空转。
func TestInitOTelEndpointEmpty(t *testing.T) {
	shutdown, err := InitOTel(context.Background(), conf.OTelConfig{Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shutdown(context.Background()) }()
	if spanRecording(t) {
		t.Fatal("endpoint 空（enable 开）仍应保持 noop")
	}
}

// TestInitOTelEnabled 开启配置（假 endpoint，Insecure）：SDK 已装配、span recording；
// 导出为惰性后台重试，endpoint 不可达不影响业务。shutdown 的 flush 超时由 exporter
// 的 10s 上限兜底（本用例因此有 ~10s 代价——守卫观测面的可接受测试成本）。
func TestInitOTelEnabled(t *testing.T) {
	shutdown, err := InitOTel(context.Background(), conf.OTelConfig{Enable: true, Endpoint: "127.0.0.1:4317"})
	if err != nil {
		t.Fatal(err)
	}
	if !spanRecording(t) {
		t.Fatal("开启配置应装 SDK TracerProvider（span recording）")
	}
	if otel.GetTracerProvider() == nil {
		t.Fatal("provider 不应为 nil")
	}
	_ = shutdown(context.Background())
}

// TestInitOTelMetricsDisabledByDefault 缺省**不导出 metrics**（批次四百六十二）。
//
// ⭐ 判据面 = **全局 MeterProvider 有没有被替换**：缺省关时本仓不建 OTLP metrics
// 导出器 ⇒ 全局保持调用方原样。守护的是「collector 无 metrics 管线时每 15s 一条
// Unimplemented 报错」这个生产症状的根因面（推送行为面）。
func TestInitOTelMetricsDisabledByDefault(t *testing.T) {
	before := otel.GetMeterProvider()
	shutdown, err := InitOTel(context.Background(), conf.OTelConfig{Enable: true, Endpoint: "127.0.0.1:4317"})
	if err != nil {
		t.Fatal(err)
	}
	if got := otel.GetMeterProvider(); got != before {
		t.Fatal("otel.metrics 缺省关 ⇒ 全局 MeterProvider 不应被替换（仍会推 metrics ⇒ collector 无 metrics 管线时每 15s 一条 Unimplemented）")
	}
	// ⭐ **traces 必须不受影响**：停发 metrics 是为了止噪，不是停掉可观测性本体。
	// （trace 导出器在 metrics 之前就装好了 ⇒ 关 metrics 不该影响 span 记录。）
	if !spanRecording(t) {
		t.Fatal("otel.metrics 缺省关 ⇒ span 仍应 recording（停发 metrics 不得影响 traces）")
	}
	_ = shutdown(context.Background())
}

// TestInitOTelMetricsEnabled 显式开启 ⇒ 全局 MeterProvider 被替换（导出 metrics）。
//
// ⭐ 反向判据（防「开关写反」）：conf.otel.metrics=true ⇒ 必须真的导出。
func TestInitOTelMetricsEnabled(t *testing.T) {
	before := otel.GetMeterProvider()
	shutdown, err := InitOTel(context.Background(), conf.OTelConfig{
		Enable: true, Endpoint: "127.0.0.1:4317", Metrics: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := otel.GetMeterProvider(); got == before {
		t.Fatal("otel.metrics=true ⇒ 全局 MeterProvider 应被替换（导出 metrics）")
	}
	_ = shutdown(context.Background())
}

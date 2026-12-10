// Package obs OTel 被动观测面装配（spec 2026-09-15-tool-identity-otel-guard-design P3）：
// OTLP exporter + 全局 TracerProvider。enable=false 或 endpoint 空 = 不装 SDK，
// 全局 tracer 保持 noop——span 代码路径（scheduler/observe.go）恒走、零开销。
package obs

import (
	"context"
	"net/url"

	ekiterrors "github.com/oekit/pkg/errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
	noopTrace "go.opentelemetry.io/otel/trace/noop"

	"github.com/oekit/tracing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// InitOTel 按 conf 装配全局 TracerProvider，返回 shutdown（noop 配置下为空操作）。
// 导出失败不 panic：OTLP 建连是惰性的（后台重试），endpoint 不可达只影响导出不影响业务。
//
// # gRPC 形态委派 oekit/tracing
//
// exporter/采样/resource 的装配此前在本仓自造一份，与上游 oekit/tracing 的 init.go
// 同形。上游另带两样本仓此前**没有**的东西：
//
//   - **传播器**（B3 + OpenTracing + W3C TraceContext + Baggage）：本仓此前一个都没装；
//   - **MeterProvider + Go runtime 指标**（endpoint 非空时）：OTel 出口更完整。
//
// 如实记录两处**行为差异**（用框架即接受其语义）：
//
//  1. endpoint 非空时上游会**同时**初始化 OTLP gRPC Metrics（15s 周期 + runtime 指标）
//     ——本仓此前只导 traces。collector 侧多一条 metrics 流（非致命）。
//     ⭐ 批次四百六十二起：collector **只配 traces 管线**时它对 MetricsService 回
//     `Unimplemented`，而上游每 15s 推一次 ⇒ 日志每 15s 一条导出失败；且这些指标
//     本就无处可去 ⇒ 本仓用 `conf.otel.metrics`（**缺省关**）停掉推送止噪，
//     运维在 collector 配好 metrics 管线后置 true 即恢复。
//  2. 上游会自动关闭被替换的旧 provider（重复 Init 场景）。
//
// # http 形态保留本仓实现
//
// 上游 tracing.Init 只有 gRPC OTLP 导出器；本仓的 http 形态（OTLP/HTTP protobuf，
// endpoint=完整 URL、headers 生效——Langfuse/SaaS 后端通用入口，批次一百八十八 R6b）
// 上游尚不支持，故该分支仍在本仓。
func InitOTel(ctx context.Context, c conf.OTelConfig) (func(context.Context) error, error) {
	noop := func(context.Context) error { return nil }
	if !c.Enable || c.Endpoint == "" {
		otel.SetTracerProvider(noopTrace.NewTracerProvider())
		return noop, nil
	}

	// 导出协议分支（批次一百八十八 R6b 观测出口）：grpc=存量 collector 形态（走上游）；
	// http=OTLP/HTTP protobuf（Langfuse/SaaS 后端通用入口，endpoint=完整 URL，
	// headers 生效——Langfuse Basic Auth 走 conf 展开后的 otel.headers）。
	if c.Protocol != "http" {
		p, err := tracing.Init(tracing.Config{
			ServiceName: "bianque",
			Endpoint:    c.Endpoint,
			Insecure:    c.OTelInsecureOn(),
			SampleRate:  c.SampleRatio,
			// ⭐ 缺省**不导出 metrics**（批次四百六十二）：collector 只配了 traces 管线
			// 时它对 MetricsService 回 Unimplemented，而上游的周期读取器每 15s 推一次
			// ⇒ 表现为「服务正常但日志每 15s 一条导出失败」；且这些指标本就无处可去
			// （collector 会丢弃）⇒ 推送是纯空转。
			// ⇒ 开关在 conf（otel.metrics）：运维在 collector 配好 metrics 管线后置 true。
			DisableMetrics: !c.Metrics,
		})
		if err != nil {
			return noop, err
		}
		return p.Shutdown, nil
	}

	hopts, err := httpExporterOpts(c)
	if err != nil {
		return noop, err
	}
	exp, err := otlptracehttp.New(ctx, hopts...)
	if err != nil {
		return noop, err
	}
	ratio := c.SampleRatio
	if ratio <= 0 || ratio > 1 {
		ratio = 1.0
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceName("bianque"),
		)),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}

// httpExporterOpts http 形态导出参数：endpoint=完整 URL（拆 host/path——v1.25 无
// WithEndpointURL）；scheme=http 明文。headers 直传（conf expandOTelHeaders 已展开）。
func httpExporterOpts(c conf.OTelConfig) ([]otlptracehttp.Option, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" {
		return nil, ekiterrors.Newf("otel.endpoint 非法（http 形态须完整 URL）: %q", c.Endpoint)
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(u.Host),
		otlptracehttp.WithURLPath(path),
	}
	if u.Scheme == "http" {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	if len(c.Headers) > 0 {
		opts = append(opts, otlptracehttp.WithHeaders(c.Headers))
	}
	return opts, nil
}

// Tracer 当前全局 tracer（noop 或 SDK；与 scheduler/observe.go 同一实例语义）。
func Tracer() trace.Tracer { return otel.Tracer("bianque") }

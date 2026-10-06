// Package obs OTel 被动观测面装配（spec 2026-09-15-tool-identity-otel-guard-design P3）：
// OTLP exporter + 全局 TracerProvider。enable=false 或 endpoint 空 = 不装 SDK，
// 全局 tracer 保持 noop——span 代码路径（scheduler/observe.go）恒走、零开销。
package obs

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
	noopTrace "go.opentelemetry.io/otel/trace/noop"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// InitOTel 按 conf 装配全局 TracerProvider，返回 shutdown（noop 配置下为空操作）。
// 导出失败不 panic：OTLP 建连是惰性的（后台重试），endpoint 不可达只影响导出不影响业务。
func InitOTel(ctx context.Context, c conf.OTelConfig) (func(context.Context) error, error) {
	noop := func(context.Context) error { return nil }
	if !c.Enable || c.Endpoint == "" {
		otel.SetTracerProvider(noopTrace.NewTracerProvider())
		return noop, nil
	}

	opts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(c.Endpoint),
		otlptracegrpc.WithTimeout(10 * time.Second),
	}
	if c.OTelInsecureOn() {
		opts = append(opts, otlptracegrpc.WithInsecure())
	}
	// 导出协议分支（批次一百八十八 R6b 观测出口）：grpc=存量 collector 形态；http=
	// OTLP/HTTP protobuf（Langfuse/SaaS 后端通用入口，endpoint=完整 URL，headers 生效
	//——Langfuse Basic Auth 走 conf 展开后的 otel.headers）。
	var exp sdktrace.SpanExporter
	if c.Protocol == "http" {
		hopts, err := httpExporterOpts(c)
		if err != nil {
			return noop, err
		}
		exp, err = otlptracehttp.New(ctx, hopts...)
		if err != nil {
			return noop, err
		}
	} else {
		var err error
		exp, err = otlptracegrpc.New(ctx, opts...)
		if err != nil {
			return noop, err
		}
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
		return nil, fmt.Errorf("otel.endpoint 非法（http 形态须完整 URL）: %q", c.Endpoint)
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

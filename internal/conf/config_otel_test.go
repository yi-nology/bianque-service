// config_otel_test.go — 观测面正文采集开关的缺省语义（批次五百九十三）。
//
// 判据面是「缺省到底采不采」：trace store 是新增永久留存面，缺省必须是关；
// 一旦被改宽（nil 当成 true），正文会在没人显式开启的情况下进第三方存储。
package conf

import "testing"

func TestOTelCaptureContentDefaults(t *testing.T) {
	var c OTelConfig
	if c.CaptureContentOn() {
		t.Fatal("capture_content 缺省必须是关（trace store 是永久留存面）")
	}
	if got := c.ContentCapChars(); got != defaultOTelContentMaxChars {
		t.Fatalf("content_max_chars 缺省 = %d，想要 %d", got, defaultOTelContentMaxChars)
	}

	on := true
	c.CaptureContent = &on
	if !c.CaptureContentOn() {
		t.Fatal("显式 true 应开启")
	}
	off := false
	c.CaptureContent = &off
	if c.CaptureContentOn() {
		t.Fatal("显式 false 应关闭")
	}

	c.ContentMaxChars = 123
	if got := c.ContentCapChars(); got != 123 {
		t.Fatalf("content_max_chars = %d，想要 123", got)
	}
	c.ContentMaxChars = -1
	if got := c.ContentCapChars(); got != defaultOTelContentMaxChars {
		t.Fatalf("负值应回落缺省，实际 %d", got)
	}
}

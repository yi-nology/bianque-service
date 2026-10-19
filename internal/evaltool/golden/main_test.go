package golden

import (
	"strings"
	"testing"
)

func TestGenEvalConfigInsertsQuota(t *testing.T) {
	src := "llm:\n  model: x\nauth:\n  enabled: false\n  anon_quota:\n    daily_questions: 5\n    ip_daily: 5\nserver:\n  port: 8900\n"
	out, err := genEvalConfig(src)
	if err != nil {
		t.Fatal(err)
	}
	want := "llm:\n  model: x\nauth:\n" +
		"  anon_quota:\n    daily_questions: 9999\n    ip_daily: 9999\n" +
		"  enabled: false\nserver:\n  port: 8900\n"
	if out != want {
		t.Fatalf("genEvalConfig:\n got  %q\n want %q", out, want)
	}
	if n := strings.Count(out, "anon_quota"); n != 1 {
		t.Fatalf("anon_quota 应恰一处, got %d", n)
	}
}

func TestGenEvalConfigNoExistingQuota(t *testing.T) {
	src := "a:\nauth:\n  enabled: false\n"
	out, err := genEvalConfig(src)
	if err != nil {
		t.Fatal(err)
	}
	if out != "a:\nauth:\n  anon_quota:\n    daily_questions: 9999\n    ip_daily: 9999\n  enabled: false\n" {
		t.Fatalf("got %q", out)
	}
}

func TestGenEvalConfigMissingAuth(t *testing.T) {
	if _, err := genEvalConfig("llm:\n  model: x\n"); err == nil {
		t.Fatal("缺 auth 段应报错")
	}
}

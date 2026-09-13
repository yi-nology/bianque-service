package mcpclient

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// fakeToolBin 造一个假工具二进制（shell 脚本）：按写入的退出码返回，
// 并把每次调用追加到计数文件供 TTL 断言用。
func fakeToolBin(t *testing.T, exitCode int) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tool")
	script := "#!/bin/sh\nprintf 'x' >> " + bin + ".count\n[ $EXIT -eq 0 ] && exit 0\necho 'selfcheck failure detail' >&2\nexit $EXIT\n"
	script = strings.ReplaceAll(script, "$EXIT", strconv.Itoa(exitCode))
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestSelfcheckHealth(t *testing.T) {
	okBin := fakeToolBin(t, 0)
	badBin := fakeToolBin(t, 1)

	now := time.Now()
	tick := func() func() time.Time {
		return func() time.Time { now = now.Add(0); return now }
	}

	t.Run("all pass returns nil", func(t *testing.T) {
		check := SelfcheckHealth(map[string]conf.MCPServer{
			"ask-ops": {Command: []string{okBin, "ask-ops"}},
		}, time.Minute, tick())
		if err := check(context.Background()); err != nil {
			t.Fatalf("expected healthy, got %v", err)
		}
	})

	t.Run("failing server aggregates error with output", func(t *testing.T) {
		check := SelfcheckHealth(map[string]conf.MCPServer{
			"ask-ops":   {Command: []string{okBin, "ask-ops"}},
			"kb-server": {Command: []string{badBin, "knowledge-base"}},
		}, time.Minute, tick())
		err := check(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
		for _, want := range []string{"kb-server", "selfcheck failure detail"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error missing %q: %v", want, err)
			}
		}
		if strings.Contains(err.Error(), "ask-ops") {
			t.Fatalf("healthy server leaked into error: %v", err)
		}
	})

	t.Run("url mode and disabled servers skipped", func(t *testing.T) {
		disabled := false
		check := SelfcheckHealth(map[string]conf.MCPServer{
			"remote": {URL: "http://example.com/mcp", Command: []string{badBin, "remote"}},
			"off":    {Enabled: &disabled, Command: []string{badBin, "off"}},
		}, time.Minute, tick())
		if err := check(context.Background()); err != nil {
			t.Fatalf("expected skip-all healthy, got %v", err)
		}
	})

	t.Run("ttl cache avoids re-run", func(t *testing.T) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "tool")
		script := "#!/bin/sh\necho x >> " + bin + ".count\nexit 0\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cur := time.Now()
		check := SelfcheckHealth(map[string]conf.MCPServer{
			"ask-ops": {Command: []string{bin, "ask-ops"}},
		}, time.Minute, func() time.Time { return cur })

		if err := check(context.Background()); err != nil {
			t.Fatal(err)
		}
		cur = cur.Add(30 * time.Second) // TTL 内
		if err := check(context.Background()); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(bin + ".count")
		if got := strings.Count(string(raw), "x"); got != 1 {
			t.Fatalf("TTL 内重跑了 %d 次，应为 1", got)
		}
		cur = cur.Add(2 * time.Minute) // TTL 外
		if err := check(context.Background()); err != nil {
			t.Fatal(err)
		}
		raw, _ = os.ReadFile(bin + ".count")
		if got := strings.Count(string(raw), "x"); got != 2 {
			t.Fatalf("TTL 过期未重跑，次数=%d 应为 2", got)
		}
	})
}

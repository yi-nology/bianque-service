// 日志缝单测：For 的懒解析契约与并发安全。
//
// 为什么这两条最值得钉：本包存在的全部理由就是「消费方拿到的 logger 必须跟随
// 组合根的 SetDefault」，以及「同名域复用同一实例的缓存不引入竞态」。前者错了
// 会退回 init 绑死（日志永远进内置缺省后端）；后者错了是数据竞争。
package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/oekit/logx"
)

// For 返回的 logger 必须**每次调用时**解析当前 Default：SetDefault 之后，
// 已取得的 logger 也要改道新后端（Delegating 的核心契约）。
func TestForFollowsSetDefault(t *testing.T) {
	prev := logx.Default()
	t.Cleanup(func() { logx.SetDefault(prev) })

	var first bytes.Buffer
	logx.SetDefault(logx.NewSlogLogger("bianque-test",
		logx.WithHandler(slog.NewJSONHandler(&first, &slog.HandlerOptions{Level: slog.LevelDebug}))))

	l := For("approval")
	l.Infof("首轮 %s", "写入")
	out := first.String()
	if !strings.Contains(out, `"component":"approval"`) {
		t.Fatalf("域归属未作为 component 属性输出: %s", out)
	}
	if !strings.Contains(out, "首轮 写入") {
		t.Fatalf("日志正文未落到当前 Default: %s", out)
	}

	// 换后端（新 buffer）：同一 logger 实例必须改道——若在 For 里捕获了
	// Default 快照，这里会继续写 first，second 保持为空。
	var second bytes.Buffer
	logx.SetDefault(logx.NewSlogLogger("bianque-test",
		logx.WithHandler(slog.NewJSONHandler(&second, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	l.Infof("换后 %s", "写入")
	if second.Len() == 0 {
		t.Fatal("SetDefault 后 logger 未改道新后端（懒解析失效/绑定到了快照）")
	}
	if strings.Contains(second.String(), "首轮") {
		t.Fatalf("换后输出混入换前日志: %s", second.String())
	}
}

// 并发取用同一域名：缓存读写必须串行（-race 下是数据竞争判据面）。
func TestForConcurrentSameDomain(t *testing.T) {
	const n = 32
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			if l := For("im"); l == nil {
				t.Error("For 返回 nil logger")
			}
		}()
	}
	wg.Wait()
}

package main

// Milvus 拨号窗有界性（批三百一十四）：不可达地址必须**如期失败**——此前
// milvus.NewStore 对黑洞地址在 gRPC WaitForStateChange 无界等待，「连接失败启动
// 自动回退 local」的承诺被打破（golden/评测实例起服永超时实证，goroutine 栈定位
// GrpcClient.connect）。回归形态=测试自身永挂，故用外层守时（done 道+10s 判失败）
// 保证回归时测试**失败**而不是挂住套件。
import (
	"testing"
	"time"

	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"
)

func TestMilvusDialBounded(t *testing.T) {
	done := make(chan time.Duration, 1)
	go func() {
		ctx, cancel := milvusDialCtx(2 * time.Second)
		defer cancel()
		start := time.Now()
		// TEST-NET-1（RFC 5737）不可路由——TCP SYN 黑洞，无界拨号即永等。
		_, err := milvus.NewStore(ctx, milvus.Config{
			Address:    "192.0.2.1:19530",
			Collection: "dial-bound-test",
		}, rag.NewOpenAIEmbedder("http://127.0.0.1:1/v1", "", "m", 4))
		if err == nil {
			t.Error("不可达地址应连接失败")
		}
		done <- time.Since(start)
	}()
	select {
	case d := <-done:
		if d > 8*time.Second {
			t.Fatalf("拨号窗应有界（2s 窗实测 %v）", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("拨号无界挂死回归：2s 窗 10s 未返回")
	}
}

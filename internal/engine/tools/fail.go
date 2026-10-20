package tools

// 工具失败回包（全工具共用一份）。
//
// 纪律：失败也走 JSON 文本回包（LLM 可判读，不让工具链报错中断轮次）——但**形态必须
// 全工具统一**：一旦某个工具回 `{"ok":false,"error":…}` 而另一个回纯文本或别的键名，
// LLM 侧就要同时学会两种协议，判读随之分叉。故此助手是**单源**：
// 此前五个工具各抄了一份（askUser / dispatchAgent / dispatchExplore / readSpill /
// program），改形态要改五处、漏一处即分叉。

import (
	"encoding/json"
	"fmt"
)

// toolFailJSON 失败回包（JSON 文本 + nil error：失败不中断工具链）。
func toolFailJSON(format string, a ...any) (string, error) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf(format, a...)})
	return string(b), nil
}

package common

import "github.com/oagentkit/textx/textutil"

// StripYAMLFence 剥 markdown 代码围栏（```yaml ... ```）。
//
// 口径单源 = oagentkit/textx/textutil.StripCodeFence（批次五百一十三收编，
// 其实现再委托 oekit/pkg/jsonrepair 单源——三副本各自漂移的教训已由上游收口）：
// 取第一个围栏块、任意语言标记（#21 修复——旧版只认 json）、无围栏原样 TrimSpace
// 返回。收编修复了自搓版的两个缺陷：①前置说明文字+围栏形态（LLM 常见输出）
// 自搓版 HasPrefix 失败原文直通 ⇒ nlValidate 解析炸；②多围栏块自搓版
// LastIndex 切到末块（上游语义=取第一块与宽容解析链一致）。
func StripYAMLFence(s string) string {
	return textutil.StripCodeFence(s)
}

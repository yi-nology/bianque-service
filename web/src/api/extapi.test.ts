// @vitest-environment jsdom
// 外部接入面片段生成器（批次四百五十四）。
//
// # 为什么这个要单独钉
//
// 这个字符串是**接入方拿到、贴进自己页面**的东西 ⇒ 拼错一个斜杠就是
// 「复制过去挂不上」；而在开发机上它永远看起来是对的（同源相对路径），
// 单测/目视都拦不住。
//
// 三条判据：
//   ① **不能有双斜杠**（`/extapi//v1/...`）：服务端 Go mux 会触发路径清理 **301**
//      ⇒ 浏览器把 POST 降级成 GET ⇒ 建运行失败 ⇒ 症状是「气泡能开、消息发不出去」。
//   ② **data-api 不带尾斜杠**：挂件 readConfig 会去掉，但**给接入方复制的片段**
//      应当本身正确（少一层依赖上游兜底）。
//   ③ **script src 必须指向真实的挂件脚本路径**（`{base}/widget.js`）。
import { describe, expect, it } from 'vitest';
import { extapiBase, extapiDemoUrl, extapiEmbedSnippet } from './extapi';

describe('外部接入片段生成', () => {
  it('基址不带尾斜杠、演示页带尾斜杠', () => {
    expect(extapiBase().endsWith('/extapi')).toBe(true);
    expect(extapiBase().endsWith('/')).toBe(false);
    expect(extapiDemoUrl().endsWith('/extapi/')).toBe(true);
  });

  it('片段里没有任何双斜杠路径', () => {
    const s = extapiEmbedSnippet({ token: 'tok-1' });
    // 只看 URL 里的双斜杠（https:// 里的不算）
    expect(s.replace(/https?:\/\//g, '')).not.toContain('//');
  });

  it('script src 指向真实的挂件脚本路径', () => {
    const s = extapiEmbedSnippet({ token: 'tok-1' });
    expect(s).toContain(`src="${extapiBase()}/widget.js"`);
    expect(s).toContain(`data-api="${extapiBase()}"`);
    expect(s).toContain('data-token="tok-1"');
  });

  it('未给 token 时用占位符；给了工作流才带 data-workflow', () => {
    expect(extapiEmbedSnippet()).toContain('data-token="YOUR_TOKEN"');
    expect(extapiEmbedSnippet()).not.toContain('data-workflow');
    expect(extapiEmbedSnippet({ workflow: 'workflow/custom/x' })).toContain(
      'data-workflow="workflow/custom/x"',
    );
  });
});

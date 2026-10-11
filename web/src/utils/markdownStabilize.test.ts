// 流式 Markdown 稳定器单测（批三百）：未闭合围栏软闭合/已闭合不动/波浪围栏同型/
// 缩进围栏不计/空串直通/尾无换行补行。
import { describe, expect, it } from 'vitest';
import { stabilizeStreamingMarkdown } from './markdownStabilize';

describe('stabilizeStreamingMarkdown', () => {
  it('空串与纯文本直通', () => {
    expect(stabilizeStreamingMarkdown('')).toBe('');
    expect(stabilizeStreamingMarkdown('普通段落')).toBe('普通段落');
  });

  it('未闭合反引号围栏软闭合（无尾换行先补行）', () => {
    expect(stabilizeStreamingMarkdown('前文\n```go\nfmt.Println(')).toBe('前文\n```go\nfmt.Println(\n```');
  });

  it('已闭合围栏不动', () => {
    const done = '```js\nconst a = 1;\n```\n尾段';
    expect(stabilizeStreamingMarkdown(done)).toBe(done);
  });

  it('波浪围栏同型软闭合（闭合标记不混型）', () => {
    expect(stabilizeStreamingMarkdown('~~~python\nprint(1)')).toBe('~~~python\nprint(1)\n~~~');
    // 混型流同型收口（CommonMark 里 ~~~ 不关 ``` 的口；octop 纯计数会误判已闭合）
    expect(stabilizeStreamingMarkdown('```\ncode\n~~~\nmore')).toBe('```\ncode\n~~~\nmore\n```');
  });

  it('尾已换行直接追加围栏；长围栏按开启长度同型闭合', () => {
    expect(stabilizeStreamingMarkdown('```\n')).toBe('```\n```');
    expect(stabilizeStreamingMarkdown('````\ncode')).toBe('````\ncode\n````');
  });

  it('四空格以上缩进不计围栏（代码块内容里的 ``` 不误判）', () => {
    const s = '正文\n    ```\n    缩进内容';
    expect(stabilizeStreamingMarkdown(s)).toBe(s);
    // 行内（非行首）围栏标记同不计
    const inline = '行内 `code` 与 ``` 不闭合';
    expect(stabilizeStreamingMarkdown(inline)).toBe(inline);
  });
});

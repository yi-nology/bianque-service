// 流式 Markdown 稳定器（批三百，octop dashboard stabilizeStreamingMarkdown 同款功能面）：
// 流式中途未闭合的围栏代码块会让渲染器把后续内容整段吞进代码块，直到闭合围栏到达
// 才「跳」回正文——打字机每隔几 token 一次大幅跳动。流式中间态软闭合（尾部补一行
// 同型围栏）让布局稳定。纯函数只作用于流式中间态：终态报告走 react-markdown 权威
// 渲染不经本函数（终稿自洽，围栏必已闭合；漏闭合是上游 bug，软闭合会掩盖它）。
// 与 octop 的差异（判定精确化，功能面不变）：octop 按围栏行总数奇偶判闭合——
// ```…~~~ 混型流会被判成已闭合（CommonMark 里 ~~~ 不关 ``` 的口）；本实现按
// CommonMark 同型同长收口，并收反引号围栏 info 串含 ` 的非开启行。
export function stabilizeStreamingMarkdown(content: string): string {
  if (!content) return content;

  let open: { marker: string; len: number } | null = null;
  for (const line of content.split('\n')) {
    const m = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (!m) continue;
    const marker = m[1];
    const info = m[2];
    if (!open) {
      if (marker[0] === '`' && info.includes('`')) continue; // info 串含反引号=行内代码非围栏
      open = { marker: marker[0], len: marker.length };
    } else if (marker[0] === open.marker && marker.length >= open.len && info.trim() === '') {
      open = null; // 同型且不短于开启行、无 info 串=闭合
    }
  }
  if (!open) return content;

  const fence = open.marker.repeat(open.len);
  return content.endsWith('\n') ? content + fence : `${content}\n${fence}`;
}

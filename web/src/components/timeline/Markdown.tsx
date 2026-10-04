// Markdown 渲染器的懒加载边界：react-markdown 生态（unified/remark/micromark）较重，
// 动态 import 使其独立成异步 chunk——会话列表等首屏不下载，仅报告首次渲染时拉取。
// 展示层升级批次：rehype-highlight 代码高亮（运维报告高频 shell/yaml/json）+
// 代码块悬浮复制钮 + 表格横滚容器（宽表在窄卡里不再挤爆）；配套样式在 styles.css
// .report-md 段，高亮色走主题变量两套齐备。
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import rehypeHighlight from 'rehype-highlight';
import { useState, type ReactNode } from 'react';
import { copyText } from '../../utils/clipboard';

// textOf 从 react node 树抽纯文本（复制钮取代码原文用）。
function textOf(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === 'boolean') return '';
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(textOf).join('');
  const props = (node as { props?: { children?: ReactNode } }).props;
  return props ? textOf(props.children) : '';
}

// langOf 从子 code 元素的 language-* 类取语言名（rehype-highlight 高亮时才有；裸块空串）。
function langOf(node: ReactNode): string {
  const arr = Array.isArray(node) ? node : [node];
  for (const n of arr) {
    const cls = (n as { props?: { className?: string } } | null)?.props?.className ?? '';
    const m = /language-([\w-]+)/.exec(cls);
    if (m) return m[1];
  }
  return '';
}

// CodeBlock pre 覆盖：右上角悬浮复制钮 + 语言标签（hover 成组显形，不抢正文视觉）。
function CodeBlock({ children }: { children?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const lang = langOf(children);
  return (
    <div className="bq-code">
      {lang && <span className="bq-code-lang">{lang}</span>}
      <pre>{children}</pre>
      <button
        type="button"
        className="bq-code-copy"
        onClick={() => {
          void copyText(textOf(children).replace(/\n$/, '')).then(() => {
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
          });
        }}
      >
        {copied ? '已复制' : '复制'}
      </button>
    </div>
  );
}

export default function Markdown({ text }: { text: string }) {
  return (
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      rehypePlugins={[rehypeHighlight]}
      components={{
        pre: CodeBlock,
        table: ({ node: _node, ...props }) => (
          <div className="bq-md-table-wrap">
            <table {...props} />
          </div>
        ),
      }}
    >
      {text}
    </ReactMarkdown>
  );
}

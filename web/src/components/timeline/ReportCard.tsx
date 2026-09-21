// 终态处理报告：Markdown 渲染（remark-gfm 支持表格）+ 一键复制原文（IM 分享）。
// animate（缺省 true）：首次渲染该报告即打字机逐字揭示——实况与回放同一体验；
// 同文本二次渲染（视图切换/重开会话）经 revealed 缓存秒出，不再重播。
import { App as AntApp, Button, Card, Tag, Typography } from 'antd';
import { CopyOutlined } from '@ant-design/icons';
import { Suspense, lazy } from 'react';
import { useTypewriter } from '../../hooks/useTypewriter';
import { VERDICT_STANCE_META } from '../../utils/vocab';

// react-markdown 生态经懒加载边界隔离（见 Markdown.tsx）：首屏不下载，报告到达时按需拉取。
const Markdown = lazy(() => import('./Markdown'));

async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // 非 secure context（如局域网 http 访问）降级 execCommand
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
}

export function ReportCard({
  markdown,
  animate,
  verdicts,
}: {
  markdown: string;
  animate?: boolean;
  verdicts?: { agent: string; stance: string; reason?: string }[]; // 合议裁决（verdict_judged 留痕，无则不出区块）
}) {
  const { message } = AntApp.useApp();
  const { text, typing } = useTypewriter(markdown, animate !== false);
  return (
    <Card
      size="small"
      title="处理报告"
      extra={
        <Button
          size="small"
          icon={<CopyOutlined />}
          onClick={() => {
            void copyText(markdown).then(() => message.success('报告 Markdown 已复制'));
          }}
        >
          复制
        </Button>
      }
    >
      {/* 复制永远给全文；揭示未完成时容器挂 typing 类，行尾光标由 CSS ::after 接管（react-markdown 不渲染内联 HTML）。
          chunk 加载窗口内的 fallback 用等宽明文占位，容器与类名不变——排版与光标动画无缝衔接。 */}
      <div className={typing ? 'report-md report-md-typing' : 'report-md'}>
        <Suspense fallback={<div style={{ whiteSpace: 'pre-wrap' }}>{text}</div>}>
          <Markdown text={text} />
        </Suspense>
      </div>
      {Array.isArray(verdicts) && verdicts.length > 0 && (
        <div style={{ marginTop: 8 }}>
          <Typography.Text type="secondary">专家交叉复核：</Typography.Text>
          {verdicts.map((v, i) => {
            const meta = VERDICT_STANCE_META[v.stance] ?? { color: 'default', label: v.stance };
            return (
              <Tag key={i} color={meta.color} title={v.reason}>
                {meta.label}·{v.agent}
              </Tag>
            );
          })}
        </div>
      )}
    </Card>
  );
}

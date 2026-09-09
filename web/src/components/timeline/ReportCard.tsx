// 终态处理报告：Markdown 渲染（remark-gfm 支持表格）+ 一键复制原文（IM 分享）。
import { App as AntApp, Button, Card } from 'antd';
import { CopyOutlined } from '@ant-design/icons';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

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

export function ReportCard({ markdown }: { markdown: string }) {
  const { message } = AntApp.useApp();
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
      <div className="report-md">
        <ReactMarkdown remarkPlugins={[remarkGfm]}>{markdown}</ReactMarkdown>
      </div>
    </Card>
  );
}

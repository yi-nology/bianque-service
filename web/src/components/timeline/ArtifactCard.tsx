// 会话产物登记卡（批次八十六）：版本化交付物在时间线的呈现——kind 标签+标题+
// 版本号+体积，点即下载（后端 Content-Disposition 带版本号文件名）。
import { Button, Tag, Typography } from 'antd';
import { DownloadOutlined } from '@ant-design/icons';
import { App as AntApp } from 'antd';
import { downloadArtifact, humanSize } from '../../api/artifacts';
import { errMsg } from '../../api/client';
import type { TimelineItem } from '../../types/domain';

const KIND_LABEL: Record<string, { label: string; color: string }> = {
  script: { label: '脚本', color: 'geekblue' },
  report: { label: '报告', color: 'blue' },
  data: { label: '数据件', color: 'cyan' },
  file: { label: '文件', color: 'default' },
};

export function ArtifactCard({ item }: { item: Extract<TimelineItem, { kind: 'artifact' }> }) {
  const { message } = AntApp.useApp();
  const meta = KIND_LABEL[item.artifactKind] ?? KIND_LABEL.file;

  const download = () => {
    void downloadArtifact(item.artifactID, `${item.title}.v${item.seq}`)
      .then(() => message.success(`已下载：${item.title} v${item.seq}`))
      .catch((e) => message.error(errMsg(e, '下载失败')));
  };

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        padding: '7px 12px',
        border: '1px solid var(--border-color, #e5e7eb)',
        borderRadius: 8,
        background: 'var(--bg-container, #fff)',
      }}
    >
      <Tag color={meta.color} style={{ marginInlineEnd: 0, borderRadius: 4, fontSize: 11 }}>
        {meta.label}
      </Tag>
      <Typography.Text style={{ fontSize: 13 }} ellipsis={{ tooltip: item.title }}>
        {item.title}
      </Typography.Text>
      <Typography.Text type="secondary" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
        v{item.seq} · {humanSize(item.size)}
      </Typography.Text>
      <Button
        size="small"
        type="text"
        icon={<DownloadOutlined />}
        onClick={download}
        aria-label={`下载 ${item.title} v${item.seq}`}
      />
    </div>
  );
}

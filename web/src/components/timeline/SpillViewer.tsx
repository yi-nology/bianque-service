// spill 溢出存档取回卡（批三百零一，控制台取回面）：观测行「已存档」徽标点开分页取回
// 全文——与 read_spill 工具同会话隔离/净化/分页判据（internal/spill 单源，控制台面不
// 另写一份）；offset/limit 续页，eof 收口。会话上下文走 store selectedId（分享页
// ShareView 同样经 selectSession 落位，两形态同一取数）。
import { useEffect, useState } from 'react';
import { Alert, Button, Modal, Space, Spin, Typography } from 'antd';
import { getSessionSpillContent } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { SpillContentView } from '../../types/api';

const PAGE_BYTES = 8192; // 与 read_spill 缺省同（上限 16384，翻页不拉满防大响应）

export function SpillViewer({
  locator,
  open,
  onClose,
}: {
  locator: string;
  open: boolean;
  onClose: () => void;
}) {
  const sessionId = useSessionStore((s) => s.selectedId);
  const [page, setPage] = useState<SpillContentView | null>(null);
  const [err, setErr] = useState('');
  const [loading, setLoading] = useState(false);
  const [offset, setOffset] = useState(0);

  useEffect(() => {
    if (!open || !sessionId) return;
    setLoading(true);
    setErr('');
    getSessionSpillContent(sessionId, locator, offset, PAGE_BYTES)
      .then((p) => setPage(p))
      .catch((e) => setErr(errMsg(e, '存档取回失败')))
      .finally(() => setLoading(false));
  }, [open, sessionId, locator, offset]);

  const close = () => {
    onClose();
    setOffset(0); // 下次打开从头读（取回是排障动作，不记忆断点）
    setPage(null);
    setErr('');
  };

  return (
    <Modal title={`溢出存档 · ${locator}`} open={open} onCancel={close} footer={null} width={720}>
      {err && <Alert type="error" showIcon message={err} style={{ marginBottom: 8 }} />}
      {loading && (
        <div style={{ display: 'flex', justifyContent: 'center', padding: 24 }}>
          <Spin />
        </div>
      )}
      {!loading && page && (
        <>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            {page.offset}–{page.offset + page.bytes} / {page.total} 字节
          </Typography.Text>
          <pre
            className="mono"
            style={{
              maxHeight: 420,
              overflow: 'auto',
              fontSize: 11,
              lineHeight: '18px',
              background: 'var(--bg-terminal, var(--chart-bg))',
              border: '1px solid var(--border)',
              borderRadius: 6,
              padding: '8px 10px',
              whiteSpace: 'pre-wrap',
              wordBreak: 'break-all',
            }}
          >
            {page.content}
          </pre>
          <Space style={{ width: '100%', justifyContent: 'space-between' }}>
            <Button size="small" disabled={offset === 0 || loading} onClick={() => setOffset(Math.max(0, offset - PAGE_BYTES))}>
              上一页
            </Button>
            <Button
              size="small"
              disabled={page.eof || loading}
              onClick={() => setOffset(page.next_offset ?? page.offset + page.bytes)}
            >
              下一页
            </Button>
          </Space>
        </>
      )}
    </Modal>
  );
}

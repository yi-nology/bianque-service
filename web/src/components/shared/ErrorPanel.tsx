// 统一错误框（octop errorMessageBox 形态）：⚠ 图标 + 标题 + 错误正文 + 可选 debug
// 标签行 + 操作区。
//
// # 为什么要有这个组件（而不是各处用 antd Alert）
//
// octop 的失败面是**独立成框**的：它不走气泡、不混进正文，而是单独一块带边框的框，
// 里面给「出了什么事 + 可自助做什么（重试 / 去配置）」。扁鹊此前失败面散在三处
// （会话失败终态/会话加载失败/各类卡片内 Alert），形态各不相同 ⇒ 运维看失败时没有
// 统一心智模型。
//
// # debug 标签行（octop 的 errorDebugTag）
//
// octop 在错误框底部给一排小标签：`code: xxx` / `source: xxx` / `HTTP 429` / `retryable`。
// 它的意义是**把「这次失败属于哪一类」显式化**——分类信息不能只躺在错误文案里。
//
// # 复制完整诊断（批次六百三十九，ZCode ChatErrorBanner「复制完整错误」对标）
//
// ZCode 的错误横幅把「摘要 + traceId + 详情」一键复制成可粘贴排障的完整文本——
// 运维把失败贴给同事/群里的动作此前是手动拼标题+正文。这里同款：detail 存在时出
// 「复制完整诊断」，组合 标题+tags+detail 一键进剪贴板；长 detail（>DETAIL_CAP）
// 折叠进「展开全文」（详情 Dialog 形态留挂账——jsdom 无滚动容器测量，先做折叠面）。
import { Button } from 'antd';
import { DownOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { CopyButton } from './CopyButton';

export interface ErrorPanelProps {
  title?: string;
  /** 错误正文（默认次级文字色，等宽字体便于读 trace_id/路径）。 */
  detail?: string;
  /** debug 标签（键值对或纯文本），渲染成一行小圆角标签。 */
  tags?: { key: string; value: string }[];
  /** 操作区（重试 / 去配置 等）。 */
  actions?: ReactNode;
}

// detail 折叠阈值（ZCode ChatErrorBanner 详情进 Dialog 的轻量替身）：长 trace/堆栈
// 收进折叠，不再把时间线行撑成几十行。
const DETAIL_CAP = 400;

export function ErrorPanel({ title = '出现错误', detail, tags, actions }: ErrorPanelProps) {
  const hasTags = !!tags && tags.length > 0;
  // 复制完整诊断（ZCode ChatErrorBanner 四联之一）：标题 + debug 标签 + 正文组合成
  // 可直接粘贴排障的文本——各面缺失时跳过对应段（空段不进剪贴板）。
  const fullDiagnostics = useMemo(() => {
    const parts: string[] = [];
    if (title) parts.push(title);
    if (hasTags) parts.push(tags!.map((t) => `${t.key}: ${t.value}`).join('\n'));
    if (detail) parts.push(detail);
    return parts.join('\n\n');
  }, [title, hasTags, tags, detail]);
  const over = (detail?.length ?? 0) > DETAIL_CAP;
  const [open, setOpen] = useState(false);
  return (
    <div className="error-panel" role="alert">
      <div className="error-panel-head">
        <span className="error-panel-icon" aria-hidden>
          ⚠
        </span>
        <span className="error-panel-title">{title}</span>
        {detail && (
          <CopyButton text={fullDiagnostics} tip="复制完整诊断（标题+分类标签+正文）">
            <span style={{ fontSize: 11 }}>复制完整诊断</span>
          </CopyButton>
        )}
      </div>
      {detail && (
        <div
          className="error-panel-detail mono"
          style={over && !open ? { maxHeight: 180, overflow: 'hidden', position: 'relative' } : undefined}
        >
          {detail}
        </div>
      )}
      {over && (
        <Button type="link" size="small" style={{ padding: 0, height: 18, fontSize: 11 }} onClick={() => setOpen((o) => !o)}>
          {open ? '收起' : '展开全文'}
        </Button>
      )}
      {hasTags && (
        <div className="error-panel-tags">
          {tags!.map((t) => (
            <span key={t.key} className="error-panel-tag">
              {t.key}: {t.value}
            </span>
          ))}
        </div>
      )}
      {actions && <div className="error-panel-actions">{actions}</div>}
    </div>
  );
}

/** ErrorPanelActions：操作区的常用组合（重试 + 可选次要按钮）。 */
export function ErrorPanelActions(props: { onRetry?: () => void; retryLabel?: string; extra?: ReactNode }) {
  const { onRetry, retryLabel = '重试', extra } = props;
  if (!onRetry && !extra) return null;
  return (
    <>
      {onRetry && (
        <Button size="small" type="primary" onClick={onRetry}>
          {retryLabel}
        </Button>
      )}
      {extra}
    </>
  );
}

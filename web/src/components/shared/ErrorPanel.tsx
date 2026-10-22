// 统一错误框（octop errorMessageBox 形态）：⚠ 图标 + 标题 + 错误正文 + 可选 debug
// 标签行 + 操作区。
//
// # 为什么要有这个组件（而不是各处用 antd Alert）
//
// octop 的失败面是**独立成框**的：它不走气泡、不混进正文，而是单独一块带边框的框，
// 里面给「出了什么事 + 可自助做什么（重试 / 去配置）」。扁鹊此前失败面散在三处
// （会话加载失败=裸 Empty；会话失败终态=混在时间线里；各类卡片内 antd Alert），
// 形态各不相同 ⇒ 运维看失败时没有统一的心智模型。
//
// # debug 标签行（octop 的 errorDebugTag）
//
// octop 在错误框底部给一排小标签：`code: xxx` / `source: xxx` / `HTTP 429` / `retryable`。
// 它的意义是**把「这次失败属于哪一类」显式化**——分类信息不能只躺在错误文案里。
import { Button } from 'antd';
import type { ReactNode } from 'react';

export interface ErrorPanelProps {
  title?: string;
  /** 错误正文（默认次级文字色，等宽字体便于读 trace_id/路径）。 */
  detail?: string;
  /** debug 标签（键值对或纯文本），渲染成一行小圆角标签。 */
  tags?: { key: string; value: string }[];
  /** 操作区（重试 / 去配置 等）。 */
  actions?: ReactNode;
}

export function ErrorPanel({ title = '出现错误', detail, tags, actions }: ErrorPanelProps) {
  const hasTags = !!tags && tags.length > 0;
  return (
    <div className="error-panel" role="alert">
      <div className="error-panel-head">
        <span className="error-panel-icon" aria-hidden>
          ⚠
        </span>
        <span className="error-panel-title">{title}</span>
      </div>
      {detail && <div className="error-panel-detail mono">{detail}</div>}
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

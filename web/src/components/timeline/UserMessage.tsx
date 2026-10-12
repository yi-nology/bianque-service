// 用户消息气泡：多轮对话里「我说的话」的显性回显——右侧对齐 + 品牌蓝底气泡，
// 运行中排队注入带状态标签（排队中/接管中 → 已续跑，取消后 → 已取消），
// 让用户明确感知输入的接收与去向（含随取消作废的出口，治「排队中」永久卡死）。
// 附件芯片（批次八十三）：payload.attachments 渲染 PaperClip 芯片，点即鉴权下载。
// 消息操作（批次二百五十三，对标 ZCode 用户消息 hover 动作）：复制 / 编辑重发
// （重发=预填输入台 composerDraftStore 既有通道——新轮输入非改史，事件不可变纪律）；
// 重新生成（批三百，octop 对标一键重问）：以这条输入（含附件）立即重新发起一轮——
// 走 useInjectInput 统一通道（运行中自动排队、终态开新轮语义与 Composer 发送同源），
// 历史事件照旧不改；只读分享态与系统合成消息不出操作。
import { Button, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { fmtClock } from '../../utils/datetime';
import { AimOutlined, EditOutlined, PaperClipOutlined, ReloadOutlined, UserOutlined } from '@ant-design/icons';
import { downloadFile, humanSize } from '../../api/files';
import { CopyButton } from '../shared/CopyButton';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useInjectInput } from '../../hooks/useInjectInput';
import type { WireEvent } from '../../types/domain';

const tagStyle = { fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 } as const;

// InputAttachment user_input 事件 payload 的类型化子集（后端 scheduler.InputAttachment 镜像）。
interface InputAttachment {
  file_id: string;
  filename: string;
  size: number;
  mime_type?: string;
  kind?: 'text' | 'image' | 'binary';
}

function evAttachments(ev: WireEvent): InputAttachment[] {
  const raw = ev.payload?.attachments;
  return Array.isArray(raw) ? (raw as InputAttachment[]) : [];
}

// 长消息折叠阈值（对标 ZCode ConversationUserInputBody 的 >120px 折叠+渐隐展开）：
// 超限收起省纵向空间，底部渐隐暗示下方还有内容。
const COLLAPSE_LIMIT_PX = 160;

function CollapsibleMessageBody({ text }: { text: string }) {
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const [over, setOver] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    // 收起态 max-height 不影响 scrollHeight（量的是内容全高），挂载后量一次即可
    setOver((bodyRef.current?.scrollHeight ?? 0) > COLLAPSE_LIMIT_PX);
  }, [text]);
  return (
    <>
      <div
        ref={bodyRef}
        className={`user-msg-body${over && !open ? ' collapsed' : ''}`}
        style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13 }}
      >
        {text}
      </div>
      {over && (
        <Button
          type="link"
          size="small"
          style={{ padding: 0, height: 18, fontSize: 11 }}
          onClick={() => setOpen((o) => !o)}
        >
          {open ? '收起' : '展开全部'}
        </Button>
      )}
    </>
  );
}

export function UserMessage({
  text,
  queued,
  consumed,
  takeover,
  dropped,
  removed,
  goalContinuation,
  readonly = false,
  ev,
}: {
  text: string;
  queued: boolean;
  consumed: boolean;
  takeover: boolean;
  dropped: boolean;
  removed: boolean;
  goalContinuation?: number;
  readonly?: boolean;
  ev: WireEvent;
}) {
  const time = fmtClock(ev.occurred_at);
  const attachments = evAttachments(ev);
  const inject = useInjectInput();
  const stateTag = (() => {
    if (queued && consumed) return <Tag color="green" style={tagStyle}>已续跑</Tag>;
    if (queued && removed) return <Tag style={tagStyle}>已移除</Tag>;
    if (queued && dropped) return <Tag style={tagStyle}>已取消</Tag>;
    if (queued && takeover) return <Tag color="orange" style={tagStyle}>接管中 · 正在停止当前编排</Tag>;
    if (queued) return <Tag color="gold" style={tagStyle}>排队中 · 本轮结束后续跑</Tag>;
    return null;
  })();
  // 目标续跑合成消息：不是用户说的话——左对齐 + 紫色系系统卡，避免与真实用户输入混淆。
  if (goalContinuation !== undefined) {
    return (
      <div style={{ display: 'flex', justifyContent: 'flex-start' }}>
        <div
          style={{
            maxWidth: '76%',
            background: 'rgba(114, 46, 209, 0.08)',
            border: '1px dashed rgba(114, 46, 209, 0.45)',
            borderRadius: 10,
            borderTopLeftRadius: 2,
            padding: '7px 12px',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
            <AimOutlined style={{ fontSize: 12, color: '#722ed1' }} />
            <Typography.Text style={{ fontSize: 12, color: '#722ed1' }}>
              目标续跑 · 第 {goalContinuation} 轮（系统合成消息）
            </Typography.Text>
            {time && (
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {time}
              </Typography.Text>
            )}
          </div>
          <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13 }}>{text}</div>
        </div>
      </div>
    );
  }
  return (
    <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
      <div
        className="user-msg-bubble"
        style={{
          // octop 用户气泡配方（chatMessages:423-440）：品牌渐变+白字+右下小角
          maxWidth: 'min(75%, 600px)',
          background: 'linear-gradient(135deg, var(--fn-color-brand), var(--fn-color-brand-soft))',
          color: '#fff',
          border: 'none',
          borderRadius: '16px 16px 6px 16px',
          padding: '10px 14px',
          fontSize: 14,
          lineHeight: 1.55,
          animation: 'bq-msg-in 0.25s ease both',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
          <UserOutlined style={{ fontSize: 12, color: 'rgba(255,255,255,0.85)' }} />
          <Typography.Text style={{ fontSize: 12, color: 'var(--fn-color-brand)' }}>你</Typography.Text>
          {stateTag}
          {time && (
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              {time}
            </Typography.Text>
          )}
          {!readonly && (
            <span className="user-msg-actions" style={{ marginLeft: 2, display: 'inline-flex', gap: 2 }}>
              <CopyButton text={text} tip="复制这条输入" />
              <Tooltip title="编辑重发（预填输入台，发不发由你定；不改历史事件）">
                <Button
                  size="small"
                  type="text"
                  icon={<EditOutlined />}
                  aria-label="编辑重发"
                  onClick={() => useComposerDraftStore.getState().setDraft(text)}
                />
              </Tooltip>
              <Tooltip title="重新生成：以这条输入（含附件）重新发起一轮；不改历史事件">
                <Button
                  size="small"
                  type="text"
                  icon={<ReloadOutlined />}
                  aria-label="重新生成"
                  onClick={() => void inject(ev.session_id, text, { fileIds: attachments.map((a) => a.file_id) })}
                />
              </Tooltip>
            </span>
          )}
        </div>
        <CollapsibleMessageBody text={text} />
        {attachments.length > 0 && (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, marginTop: 4 }}>
            {attachments.map((a) => (
              <Tag
                key={a.file_id}
                style={{ fontSize: 11, cursor: 'pointer', marginInlineEnd: 0, borderRadius: 4, display: 'inline-flex', alignItems: 'center', gap: 3 }}
                onClick={() => void downloadFile(a.file_id, a.filename).catch(() => undefined)}
                title="点击下载"
              >
                <PaperClipOutlined style={{ fontSize: 10 }} />
                {a.filename}
                <span style={{ opacity: 0.7 }}>{humanSize(a.size)}</span>
              </Tag>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

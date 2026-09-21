// 侧栏会话历史（ChatGPT 式）：搜索框（⌘K/Ctrl+K 聚焦）+ 时间分组（待审批组永远置顶）。
// 分组锚点=updated_at（今天/昨天/7 天内/更早），组内新→旧；待审批是「需要行动」的会话，
// 不按时间沉底、单独成组置顶（原状态过滤 Segmented 的替代——状态本身落在每行的状态标签上）。
// 行内只留 标题+状态+主机；case_id / token / 成本收进整行悬浮 Tooltip。
import { App as AntApp, Badge, Button, Empty, Input, Modal, Popconfirm, Tag, Tooltip, Typography } from 'antd';
import type { InputRef } from 'antd';
import { DeleteOutlined, DeploymentUnitOutlined, EditOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import { deleteSession, renameSession } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { SessionSummary } from '../../types/api';
import { formatTokens } from '../../utils/usage';
import { SessionStatusTag } from '../shared/StatusTag';

type GroupKey = '待审批' | '今天' | '昨天' | '7 天内' | '更早';

const GROUP_ORDER: GroupKey[] = ['待审批', '今天', '昨天', '7 天内', '更早'];

const DAY_MS = 86_400_000;

// 本地时区「当天零点」基准：按日历日划分而非 24h 滚动窗口（昨天=上一个日历日）。
function bucketOf(iso?: string): GroupKey {
  const t = iso ? Date.parse(iso) : NaN;
  if (Number.isNaN(t)) return '更早';
  const now = new Date();
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (t >= startOfToday) return '今天';
  if (t >= startOfToday - DAY_MS) return '昨天';
  if (t >= startOfToday - 7 * DAY_MS) return '7 天内';
  return '更早';
}

export function SessionHistory({ refresh }: { refresh: () => void }) {
  const sessions = useSessionStore((s) => s.sessions);
  const selectedId = useSessionStore((s) => s.selectedId);
  const selectSession = useSessionStore((s) => s.selectSession);
  const [query, setQuery] = useState('');
  const inputRef = useRef<InputRef>(null);
  const { message } = AntApp.useApp();
  const [renameFor, setRenameFor] = useState<SessionSummary | null>(null);
  const [renameTitle, setRenameTitle] = useState('');
  const clearSelected = useSessionStore((s) => s.clearSelected);

  // ⌘K / Ctrl+K 聚焦搜索：本组件挂载即会话页且侧栏展开（SideNav 条件渲染），无需再判视图
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        inputRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const out = new Map<GroupKey, SessionSummary[]>();
    for (const s of sessions) {
      if (
        q &&
        !(s.title || '').toLowerCase().includes(q) &&
        !s.case_id.toLowerCase().includes(q) &&
        !(s.host || '').toLowerCase().includes(q)
      ) {
        continue;
      }
      const key: GroupKey = s.status === 'waiting_approval' ? '待审批' : bucketOf(s.updated_at);
      const arr = out.get(key);
      if (arr) arr.push(s);
      else out.set(key, [s]);
    }
    for (const arr of out.values()) {
      arr.sort((a, b) => (Date.parse(b.updated_at ?? '') || 0) - (Date.parse(a.updated_at ?? '') || 0));
    }
    return out;
  }, [sessions, query]);

  const matched = [...groups.values()].reduce((n, arr) => n + arr.length, 0);

  const doRename = () => {
    if (!renameFor) return;
    const title = renameTitle.trim();
    if (!title) return;
    void renameSession(renameFor.session_id, title)
      .then(() => {
        setRenameFor(null);
        refresh();
        message.success('已重命名');
      })
      .catch((e) => message.error(errMsg(e, '重命名失败')));
  };

  const doDelete = (row: SessionSummary) => {
    void deleteSession(row.session_id)
      .then(() => {
        if (row.session_id === selectedId) clearSelected();
        refresh();
        message.success('已删除');
      })
      .catch((e) => message.error(errMsg(e, '删除失败（仅终态会话可删）')));
  };

  return (
    <>
      <div className="side-history-head">
        <Input
          ref={inputRef}
          size="small"
          allowClear
          placeholder="搜索会话（⌘K）"
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Tooltip title="刷新会话列表">
          <Button type="text" size="small" icon={<ReloadOutlined />} onClick={refresh} aria-label="刷新会话列表" />
        </Tooltip>
      </div>
      <div className="side-history-list">
        {sessions.length === 0 ? (
          <Empty description="暂无会话：点上方「新建诊断」发起第一次诊断" imageStyle={{ height: 48 }} />
        ) : (
          <>
            {GROUP_ORDER.map((g) => {
              const arr = groups.get(g);
              if (!arr?.length) return null;
              return (
                <div key={g}>
                  <div className="history-group-label">{g}</div>
                  {arr.map((s) => (
                    <div
                      key={s.session_id}
                      className={`history-item fade-up${s.session_id === selectedId ? ' active' : ''}`}
                      onClick={() => selectSession(s.session_id)}
                    >
                      <Tooltip
                        title={
                          <span className="mono" style={{ fontSize: 11 }}>
                            case_id {s.case_id}
                            {s.llm_calls > 0 &&
                              ` · ⚡${formatTokens(s.prompt_tokens + s.completion_tokens)} tok${
                                s.cost_usd > 0
                                  ? ` · ≈$${s.cost_usd < 0.01 ? s.cost_usd.toFixed(4) : s.cost_usd.toFixed(2)}`
                                  : ''
                              }`}
                          </span>
                        }
                      >
                        <div style={{ width: '100%' }}>
                          <div
                            style={{
                              fontSize: 13, overflow: 'hidden', display: 'flex', alignItems: 'center',
                            }}
                          >
                            <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                              {s.status === 'waiting_approval' && <Badge color="gold" style={{ marginRight: 6 }} />}
                              {s.title || s.case_id}
                            </span>
                            <span className="history-item-actions">
                              <Button
                                type="text"
                                size="small"
                                icon={<EditOutlined />}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setRenameFor(s);
                                  setRenameTitle(s.title || '');
                                }}
                                aria-label="重命名会话"
                              />
                              <Popconfirm
                                title="删除该会话？"
                                description="级联清事件/环节/审批，不可恢复（仅终态可删）"
                                okText="删除"
                                cancelText="取消"
                                onConfirm={(e) => {
                                  e?.stopPropagation();
                                  doDelete(s);
                                }}
                                onCancel={(e) => e?.stopPropagation()}
                              >
                                <Button
                                  type="text"
                                  size="small"
                                  danger
                                  icon={<DeleteOutlined />}
                                  onClick={(e) => e.stopPropagation()}
                                  aria-label="删除会话"
                                />
                              </Popconfirm>
                            </span>
                          </div>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                            <SessionStatusTag status={s.status} />
                            {s.cluster ? (
                              <Tag
                                icon={<DeploymentUnitOutlined />}
                                color="geekblue"
                                style={{ marginRight: 0, fontSize: 11, lineHeight: '16px', padding: '0 6px' }}
                              >
                                K8s·{s.cluster}
                              </Tag>
                            ) : s.host ? (
                              <Typography.Text
                                className="mono"
                                style={{ fontSize: 11, color: '#d48806', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}
                              >
                                {s.host}
                              </Typography.Text>
                            ) : null}
                          </div>
                        </div>
                      </Tooltip>
                    </div>
                  ))}
                </div>
              );
            })}
            {matched === 0 && <Empty description={`没有匹配「${query.trim()}」的会话`} imageStyle={{ height: 40 }} />}
          </>
        )}
      </div>
      <Modal
        title="重命名会话"
        open={!!renameFor}
        onOk={doRename}
        onCancel={() => setRenameFor(null)}
        okText="保存"
        cancelText="取消"
        destroyOnClose
      >
        <Input
          value={renameTitle}
          onChange={(e) => setRenameTitle(e.target.value)}
          placeholder="会话标题（≤120 字）"
          maxLength={120}
          onPressEnter={doRename}
        />
      </Modal>
    </>
  );
}

// 侧栏会话历史（ChatGPT 式）：内联过滤框 + 时间分组（置顶组 > 待审批组 > 时间组）。
// 批次一百二十三起全视图单源常驻（撤「非会话页 RecentSessions 紧凑块」分叉）：
// 行点击统一走 assetNav.openSession——非会话页跳转到会话页并选中，会话页等价原 selectSession。
// ⌘K 归命令面板（CommandPalette，全局跳转），本框只过滤当前列表——职责分离不抢键。
// 分组锚点=updated_at（今天/昨天/7 天内/更早），组内新→旧；待审批是「需要行动」的会话，
// 不按时间沉底、单独成组置顶（原状态过滤 Segmented 的替代——状态本身落在每行的状态标签上）。
// 行内只留 标题+状态+主机；case_id / token / 成本收进整行悬浮 Tooltip。
// 分组头可折叠（localStorage 持久化）；过滤中强制全展开（搜不到被折叠组里的匹配会误判「无结果」）。
// 选中会话变化时 scrollIntoView 跟随（⌘K/深链/自动化回链打开的会话在列表里可见）；
// 切页返回恢复上次滚动位置；`/` 全局聚焦过滤框，Esc 清空/交焦。
// 置顶分组（批次六百三十九，ZCode TaskList pinnedTasks 对标）：行操作置顶/取消置顶，
// 置顶组永远在最顶（比待审批组更靠前——「我要盯的」优先级高于「平台要审的」）；
// localStorage 持久化=客户端偏好（与折叠分组同款，换设备不跟随——置顶是本机视图偏好）；
// 删除会话同步清表（死引用不脏渲染）；置顶组内保持「新→旧」排序。
import { App as AntApp, Alert, Badge, Button, Empty, Input, Modal, Popconfirm, Select, Tag, Tooltip, Typography } from 'antd';
import type { InputRef } from 'antd';
import {
  DeleteOutlined,
  DeploymentUnitOutlined,
  EditOutlined,
  PushpinFilled,
  PushpinOutlined,
  ReloadOutlined,
  RightOutlined,
  SearchOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useHotkeys } from '../../hooks/useHotkeys';
import { deleteSession, renameSession } from '../../api/sessions';
import { fmtRelative } from '../../utils/datetime';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { useAssetNav } from '../../store/assetNavStore';
import type { SessionSummaryView } from '../../types/api';
import { formatTokens } from '../../utils/usage';
import { lsGetJSON, lsSetJSON } from '../../utils/localStorage';
import { isTerminalStatus } from '../../utils/sessionStatus';
import { SessionStatusTag } from '../shared/StatusTag';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { useExpertNames } from '../../hooks/useExpertNames';

type GroupKey = '置顶' | '待审批' | '今天' | '昨天' | '7 天内' | '更早';

const GROUP_ORDER: GroupKey[] = ['置顶', '待审批', '今天', '昨天', '7 天内', '更早'];

const DAY_MS = 86_400_000;

// 折叠分组持久化：只存组键数组，读回时过滤非法键（词表改名后旧数据不脏渲染）。
const COLLAPSED_KEY = 'bq.console.historyGroupsCollapsed';

function loadCollapsedGroups(): Set<GroupKey> {
  const arr = lsGetJSON(COLLAPSED_KEY);
  if (!Array.isArray(arr)) return new Set();
  return new Set(arr.filter((x): x is GroupKey => GROUP_ORDER.includes(x as GroupKey)));
}

function saveCollapsedGroups(s: Set<GroupKey>): void {
  lsSetJSON(COLLAPSED_KEY, [...s]);
}

// 置顶会话持久化（批次六百三十九）：只存 session_id 数组（插入序=置顶组内展示序
// 的辅助键，组内仍以 updated_at 新→旧为准）；读回过滤非字符串（脏数据不炸列表）。
const PINNED_KEY = 'bq.console.pinnedSessions';

function loadPinnedIds(): string[] {
  const arr = lsGetJSON(PINNED_KEY);
  if (!Array.isArray(arr)) return [];
  return [...new Set(arr.filter((x): x is string => typeof x === 'string'))];
}

function savePinnedIds(ids: string[]): void {
  lsSetJSON(PINNED_KEY, ids);
}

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

// 会话列表滚动位置（切页返回恢复）。SPA 内组件随视图反复挂卸，模块级变量够用；
// 刷新后从 0 开始（恢复语义只覆盖「离开又回来」，不值得进 localStorage）。
let lastHistoryScrollTop = 0;

export function SessionHistory({ refresh }: { refresh: () => void }) {
  const nameOf = useExpertNames();
  const sessions = useSessionStore((s) => s.sessions);
  const listFailCount = useSessionStore((s) => s.listFailCount);
  const selectedId = useSessionStore((s) => s.selectedId);
  const openSession = useAssetNav((s) => s.openSession);
  const [query, setQuery] = useState('');
  const inputRef = useRef<InputRef>(null);
  const { message } = AntApp.useApp();
  const [renameFor, setRenameFor] = useState<SessionSummaryView | null>(null);
  const [renameTitle, setRenameTitle] = useState('');
  const clearSelected = useSessionStore((s) => s.clearSelected);
  const [collapsedGroups, setCollapsedGroups] = useState<Set<GroupKey>>(loadCollapsedGroups);
  // 置顶会话（批次六百三十九）：本地持久化数组 + 行操作切换；删除会话同步清表。
  const [pinnedIds, setPinnedIds] = useState<string[]>(loadPinnedIds);
  const togglePin = (sid: string) =>
    setPinnedIds((prev) => {
      const next = prev.includes(sid) ? prev.filter((x) => x !== sid) : [...prev, sid];
      savePinnedIds(next);
      return next;
    });
  const pinnedSet = useMemo(() => new Set(pinnedIds), [pinnedIds]);
  const toggleGroup = (g: GroupKey) =>
    setCollapsedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(g)) next.delete(g);
      else next.add(g);
      saveCollapsedGroups(next);
      return next;
    });
  const listRef = useRef<HTMLDivElement>(null);
  // 团队切片过滤（批次二百四十前端面）：客户端过滤当前可见列表——可见性服务端已收口
  // （creator OR 本队），这里只做团队维度聚焦；'__none__'=只看未挂团（私有）会话。
  const [teamFilter, setTeamFilter] = useState<string | null>(null);
  const teamOptions = useMemo(() => {
    const set = new Set<string>();
    for (const s of sessions) if (s.team_slug) set.add(s.team_slug);
    return [{ value: '__none__', label: '未挂团（私有）' }, ...[...set].map((t) => ({ value: t, label: `团队 ${t}` }))];
  }, [sessions]);
  // 每个选中会话只滚一次：数据未到（⌘K/深链比 10s 轮询先到）时保持 pending，
  // sessions 到货后补滚；此后轮询刷新不再反复把用户拽回选中行。
  const scrolledForRef = useRef<string | null>(null);

  useEffect(() => {
    if (!selectedId || scrolledForRef.current === selectedId) return;
    const el = listRef.current?.querySelector<HTMLElement>('[data-selected="true"]');
    if (!el) return;
    scrolledForRef.current = selectedId;
    el.scrollIntoView({ block: 'nearest' });
  }, [selectedId, sessions]);

  // 滚动位置恢复：挂载时置 pending，列表数据到货后一次性还原上次离开时的位置
  // （只在有历史位置时应用，避免把深链补滚后的位置重置回 0）。
  const restoreScrollRef = useRef(true);
  useEffect(() => {
    if (!restoreScrollRef.current || sessions.length === 0) return;
    restoreScrollRef.current = false;
    if (lastHistoryScrollTop > 0) listRef.current!.scrollTop = lastHistoryScrollTop;
  }, [sessions]);
  // 位置记录用 scroll 事件实时存——卸载 cleanup 跑在 DOM 摘除之后，彼时元素已脱离
  // 文档、scrollTop 恒读 0（ref 同样早已置 null），卸载时机读不到任何东西。
  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const onSave = () => {
      lastHistoryScrollTop = el.scrollTop;
    };
    el.addEventListener('scroll', onSave, { passive: true });
    return () => el.removeEventListener('scroll', onSave);
  }, []);

  // `/` 全局聚焦过滤框（⌘K 归命令面板；输入类元素聚焦时不劫持字面 `/`）——经统一
  // 注册中心（批次二百九十九），skipInputs 缺省让位。
  useHotkeys({
    id: 'SessionList',
    keys: ['/'],
    desc: '聚焦会话过滤框',
    handler: (e: KeyboardEvent) => {
      e.preventDefault();
      inputRef.current?.focus();
    },
  });

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const out = new Map<GroupKey, SessionSummaryView[]>();
    const pinnedSet = new Set(pinnedIds);
    for (const s of sessions) {
      if (teamFilter === '__none__' && s.team_slug) continue;
      if (teamFilter && teamFilter !== '__none__' && s.team_slug !== teamFilter) continue;
      if (
        q &&
        !(s.title || '').toLowerCase().includes(q) &&
        !s.case_id.toLowerCase().includes(q) &&
        !(s.host || '').toLowerCase().includes(q) &&
        !(s.cluster || '').toLowerCase().includes(q)
      ) {
        continue;
      }
      const key: GroupKey = pinnedSet.has(s.session_id)
        ? '置顶'
        : s.status === 'waiting_approval'
          ? '待审批'
          : bucketOf(s.updated_at);
      const arr = out.get(key);
      if (arr) arr.push(s);
      else out.set(key, [s]);
    }
    for (const arr of out.values()) {
      arr.sort((a, b) => (Date.parse(b.updated_at ?? '') || 0) - (Date.parse(a.updated_at ?? '') || 0));
    }
    return out;
  }, [sessions, query, teamFilter, pinnedIds]);

  const matched = [...groups.values()].reduce((n, arr) => n + arr.length, 0);
  // 过滤中强制全展开：折叠组里藏着匹配项会误判「没有匹配」
  const searching = query.trim().length > 0;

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

  const doDelete = (row: SessionSummaryView) => {
    void deleteSession(row.session_id)
      .then(() => {
        if (row.session_id === selectedId) clearSelected();
        togglePin(row.session_id); // 幂等：已在置顶表才移除，顺带同步持久化（死引用不脏列表）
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
          placeholder="过滤当前列表（/ 聚焦 · Esc 清空）"
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            // Esc：有值先清（回到全列表），无值则交出焦点
            if (e.key === 'Escape') {
              if (query) setQuery('');
              else inputRef.current?.blur();
            }
          }}
        />
        <Tooltip title="按团队过滤（含「未挂团」=只看私有会话）">
          <Select
            size="small"
            allowClear
            style={{ width: 92 }}
            placeholder="团队"
            value={teamFilter}
            onChange={(v) => setTeamFilter(v ?? null)}
            options={teamOptions}
            optionFilterProp="label"
          />
        </Tooltip>
        <Tooltip title="刷新会话列表">
          <Button type="text" size="small" icon={<ReloadOutlined />} onClick={refresh} aria-label="刷新会话列表" />
        </Tooltip>
      </div>
      <div className="side-history-list" ref={listRef}>
        {sessions.length === 0 ? (
          listFailCount > 0 ? (
            // 降级空态（批次三百二十六）：轮询连续失败时「暂无会话」是谎言——
            // 生产主机高载实弹：请求超时被静默吞，用户误判平台无数据。显形失败+手动重试。
            <div style={{ padding: '20px 12px', textAlign: 'center' }}>
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 8, textAlign: 'left' }}
                message={`会话列表加载失败（连续 ${listFailCount} 次）`}
                description="服务可能高载或网络不稳，后台仍在自动重试。"
              />
              <Button size="small" icon={<ReloadOutlined />} onClick={refresh}>
                立即重试
              </Button>
            </div>
          ) : (
            // 品牌空态（批次一百六十九）：与欢迎台/审批中心同源葫芦标，撤 antd 默认插图。
            // 形态修（批次三百二十七，生产实机截图定案两缺陷）：①SVG 与文案 inline
            // 同行——窄侧栏里文案被挤到葫芦右侧折行错位；②空态浮在高容器顶部、下方
            // 大片死白。flex 纵列居中一并治：flex item 块化消同行，minHeight 100% 吃满
            // 滚动容器剩余高垂直居中（内容超高时照常撑开滚动，不裁）。
            <div
              style={{
                minHeight: '100%',
                display: 'flex',
                flexDirection: 'column',
                alignItems: 'center',
                justifyContent: 'center',
                gap: 10,
                padding: '20px 16px',
                textAlign: 'center',
              }}
            >
              <BianqueEmpty />
              <Typography.Text type="secondary" style={{ fontSize: 12, lineHeight: 1.7, maxWidth: 220 }}>
                暂无会话：点上方「新会话」发起第一次对话
              </Typography.Text>
            </div>
          )
        ) : (
          <>
            {GROUP_ORDER.map((g) => {
              const arr = groups.get(g);
              if (!arr?.length) return null;
              const isCollapsed = !searching && collapsedGroups.has(g);
              // 折叠组里藏着当前选中会话：组头亮提示点，选中不因折叠「失踪」
              const hasSelectedInside = isCollapsed && arr.some((s) => s.session_id === selectedId);
              return (
                <div key={g}>
                  <button
                    type="button"
                    className={`history-group-head${isCollapsed ? ' collapsed' : ''}`}
                    onClick={() => toggleGroup(g)}
                    aria-expanded={!isCollapsed}
                    aria-label={`${isCollapsed ? '展开' : '折叠'}${g}分组（${arr.length} 个会话${
                      hasSelectedInside ? '，含选中会话' : ''
                    }）`}
                  >
                    <RightOutlined className="history-group-caret" />
                    <span className="history-group-label">{g}</span>
                    {hasSelectedInside && <span className="history-group-dot" aria-hidden="true" />}
                    <span className="history-group-count">{arr.length}</span>
                  </button>
                  {!isCollapsed &&
                    arr.map((s) => (
                      <div
                        key={s.session_id}
                        className={`history-item fade-up${s.session_id === selectedId ? ' active' : ''}`}
                        data-selected={s.session_id === selectedId || undefined}
                        onClick={() => openSession(s.session_id)}
                        tabIndex={0}
                        onKeyDown={(e) => {
                          // 键盘可达：行是 div 无原生激活语义，Enter/Space 等价点击
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            openSession(s.session_id);
                          }
                        }}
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
                                {s.status === 'running' && <span className="history-run-dot" aria-label="运行中" />}
                                {s.status === 'waiting_approval' && <Badge color="gold" style={{ marginRight: 6 }} />}
                                {s.title || s.case_id}
                              </span>
                              <span className="history-item-actions">
                                <Button
                                  type="text"
                                  size="small"
                                  icon={pinnedSet.has(s.session_id) ? <PushpinFilled /> : <PushpinOutlined />}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    togglePin(s.session_id);
                                  }}
                                  aria-label={pinnedSet.has(s.session_id) ? '取消置顶' : '置顶会话'}
                                />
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
                              {s.team_slug && (
                                <Tag
                                  icon={<TeamOutlined />}
                                  color="purple"
                                  style={{ marginRight: 0, fontSize: 11, lineHeight: '16px', padding: '0 6px' }}
                                >
                                  {s.team_slug}
                                </Tag>
                              )}
                              {s.cluster ? (
                                <Tag
                                  icon={<DeploymentUnitOutlined />}
                                  color="geekblue"
                                  style={{ marginRight: 0, fontSize: 11, lineHeight: '16px', padding: '0 6px' }}
                                >
                                  K8s·{s.cluster}
                                </Tag>
                              ) : s.target_pending && !isTerminalStatus(s.status) ? (
                                // 终端态隐徽标（批次二百六十一显示契约，同 SessionHeader 口径）。
                                <Typography.Text style={{ fontSize: 11, color: '#d48806', whiteSpace: 'nowrap' }}>
                                  目标待确认
                                </Typography.Text>
                              ) : s.expert_slug ? (
                                // 专家名优先（批六四四，用户指认：localhost 是连接地址不合
                                // 「谁在处理」的身份语义）——翻译成专家中文名（与头部专家徽标
                                // 同源 fallback）；远程目标主机收进 tooltip 不丢事实。
                                <Tooltip title={`处理本会话的专家 · 目标主机 ${s.host || '本机'}`}>
                                  <Typography.Text
                                    style={{ fontSize: 11, color: '#d48806', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}
                                  >
                                    {nameOf(s.expert_slug)}
                                  </Typography.Text>
                                </Tooltip>
                              ) : s.host && s.host !== 'localhost' ? (
                                <Typography.Text
                                  className="mono"
                                  style={{ fontSize: 11, color: '#d48806', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}
                                >
                                  {s.host}
                                </Typography.Text>
                              ) : null}
                              {/* 相对时间（批次623）：状态/主机之外补「多久前活动」——
                                  分组只到天粒度，同组内多会话时看不清新旧。 */}
                              <span style={{ marginLeft: 'auto', flexShrink: 0, fontSize: 11, color: 'var(--text-quaternary)' }}>
                                {fmtRelative(s.updated_at)}
                              </span>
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

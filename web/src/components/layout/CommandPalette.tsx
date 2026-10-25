// ⌘K 命令面板（批次三十七，对标 ZCode CommandCenterDialog）：一个输入框统一「页面命令 +
// 会话跳转」两类搜索——scope 前缀（> 命令 / # 会话）与下方胶囊 tab 双通道，多词 AND 匹配
// 命中高亮，空查询显示搜索历史 chips（localStorage 持久化，点击回填）。↑↓ 选择、Enter
// 执行、Esc 关闭。侧栏内联搜索保留为「当前列表过滤」，本面板承担「全局跳转」。
import { Modal, Segmented, Tag, Typography } from 'antd';
import {
  ApartmentOutlined,
  AppstoreOutlined,
  BellOutlined,
  BookOutlined,
  CloudServerOutlined,
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  SettingOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useAssetNav } from '../../store/assetNavStore';
import type { AssetView } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import type { SessionSummaryView } from '../../types/api';
import { lsGetJSON, lsRemove, lsSetJSON } from '../../utils/localStorage';
import { isTerminalStatus } from '../../utils/sessionStatus';
import { sessionStatusPlain } from '../shared/StatusTag';

const HISTORY_KEY = 'bianque:cmdk-history';
const HISTORY_MAX = 12;

type Scope = 'all' | 'commands' | 'sessions';

interface Cmd {
  id: string;
  title: string;
  keywords: string;
  icon: React.ReactNode;
  run: () => void;
}

// 多词 AND 命中高亮：小写化、逐词定位、区间合并后 <mark> 渲染（对标 ZCode
// HighlightedMatchText——约 40 行零依赖，供面板任何行复用）。
function HighlightText({ text, query }: { text: string; query: string }) {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return <>{text}</>;
  const lower = text.toLowerCase();
  const ranges: Array<[number, number]> = [];
  for (const w of words) {
    let i = lower.indexOf(w);
    while (i >= 0) {
      ranges.push([i, i + w.length]);
      i = lower.indexOf(w, i + w.length);
    }
  }
  if (!ranges.length) return <>{text}</>;
  ranges.sort((a, b) => a[0] - b[0]);
  const merged: Array<[number, number]> = [];
  for (const r of ranges) {
    const last = merged[merged.length - 1];
    if (last && r[0] <= last[1]) last[1] = Math.max(last[1], r[1]);
    else merged.push([...r] as [number, number]);
  }
  const out: React.ReactNode[] = [];
  let pos = 0;
  merged.forEach(([a, b], i) => {
    if (a > pos) out.push(text.slice(pos, a));
    out.push(
      <mark key={i} style={{ background: 'rgba(250, 173, 20, 0.35)', color: 'inherit', borderRadius: 2, padding: '0 1px' }}>
        {text.slice(a, b)}
      </mark>,
    );
    pos = b;
  });
  if (pos < text.length) out.push(text.slice(pos));
  return <>{out}</>;
}

function readHistory(): string[] {
  const arr = lsGetJSON(HISTORY_KEY);
  if (!Array.isArray(arr)) return [];
  return arr.filter((x): x is string => typeof x === 'string').slice(0, HISTORY_MAX);
}

function pushHistory(text: string): string[] {
  const next = [text, ...readHistory().filter((t) => t !== text)].slice(0, HISTORY_MAX);
  lsSetJSON(HISTORY_KEY, next);
  return next;
}

export function CommandPalette() {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const [history, setHistory] = useState<string[]>([]);
  const navigate = useAssetNav((s) => s.navigate);
  const sessions = useSessionStore((s) => s.sessions);
  const openSession = useAssetNav((s) => s.openSession);
  const openWelcome = useAssetNav((s) => s.openWelcome);
  const listRef = useRef<HTMLDivElement>(null);

  // ⌘K / Ctrl+K 全局唤起（唯一绑定：侧栏内联搜索不再抢该键）——经统一注册中心
  //（批次二百九十九）：skipInputs=false（输入框聚焦时也唤起——面板本身要能搜）。
  useHotkeys({
    id: 'CommandPalette',
    keys: ['mod+k'],
    desc: '打开命令面板',
    skipInputs: false,
    handler: (e: KeyboardEvent) => {
      e.preventDefault();
      setQuery('');
      setActive(0);
      setHistory(readHistory());
      setOpen((v) => !v);
    },
  });

  const close = () => setOpen(false);

  const commands: Cmd[] = useMemo(() => {
    const nav = (v: AssetView, title: string, icon: React.ReactNode, keywords = ''): Cmd => ({
      id: `nav:${v}`,
      title,
      keywords,
      icon,
      run: () => {
        navigate(v);
        close();
      },
    });
    return [
      nav('overview', '打开总览', <AppstoreOutlined />, 'overview 仪表盘 行动台'),
      nav('sessions', '打开会话列表', <TeamOutlined />, 'sessions 会话'),
      nav('approvals', '打开审批中心', <BellOutlined />, 'approvals 审批 批准'),
      nav('experts', '打开专家名册', <TeamOutlined />, 'experts 专家'),
      nav('skills', '打开技能库', <BookOutlined />, 'skills 技能'),
      nav('workflows', '打开工作流', <ApartmentOutlined />, 'workflow 工作流 链 chain 编排 定时任务 automation cron 排期'),
      nav('plugins', '打开插件', <CloudServerOutlined />, 'plugins 插件 领域包'),
      nav('mcp', '打开 MCP 服务', <KeyOutlined />, 'mcp 工具'),
      nav('credentials', '打开凭证', <KeyOutlined />, 'credentials 凭证 密钥'),
      nav('knowledge', '打开知识库', <BookOutlined />, 'knowledge 知识 案例'),
      nav('settings', '打开设置', <SettingOutlined />, 'settings 设置 配置'),
      {
        id: 'action:create',
        title: '新会话',
        keywords: 'create new 新建 创建 会话 诊断 对话',
        icon: <PlusOutlined />,
        run: () => {
          openWelcome(); // 回欢迎台空态直发（二百一十三，与侧栏「新会话」同语义）
          close();
        },
      },
      {
        id: 'action:refresh',
        title: '刷新会话列表',
        keywords: 'refresh 刷新 重载',
        icon: <ReloadOutlined />,
        run: () => {
          useSessionStore.getState().refreshSessions();
          close();
        },
      },
    ];
  }, [navigate, openWelcome]);

  // scope 解析：> 强制命令、# 强制会话（前缀优先于 tab，tab 跟随显示）
  const raw = query.trimStart();
  const prefixScope: Scope | null = raw.startsWith('>') ? 'commands' : raw.startsWith('#') ? 'sessions' : null;
  const effectiveText = prefixScope ? raw.slice(1).trimStart() : raw;
  const scope: Scope = prefixScope ?? 'all';

  const words = effectiveText.toLowerCase().split(/\s+/).filter(Boolean);
  // 空查询（all/commands scope）直列全部命令——⌘K 惯例：打开即可浏览无需先输入；
  // 会话仍需搜索词（侧栏已有常驻列表，空查询灌 40 条会话是噪声）。
  const hitCmds = scope === 'sessions'
    ? []
    : commands.filter((c) => {
        if (!words.length) return true;
        const hay = `${c.title} ${c.keywords}`.toLowerCase();
        return words.every((w) => hay.includes(w));
      });
  const hitSessions: SessionSummaryView[] =
    scope === 'commands' || (!words.length && scope === 'all')
      ? []
      : sessions.filter((s) => {
          if (!words.length) return true;
          // 检索 hay 与徽标显示同契约（批次二百六十一）：终端态不挂徽标也不可被该词检索。
          const pending = s.target_pending && !isTerminalStatus(s.status);
          const hay = `${s.title || ''} ${s.case_id} ${s.host ?? ''} ${pending ? '目标待确认' : ''}`.toLowerCase();
          return words.every((w) => hay.includes(w));
        });

  const rows: Array<{ key: string; node: React.ReactNode; run: () => void }> = [
    ...hitCmds.map((c) => ({
      key: c.id,
      node: (
        <>
          <span style={{ marginRight: 8, color: 'var(--text-secondary)' }}>{c.icon}</span>
          <span style={{ flex: 1 }}>
            <HighlightText text={c.title} query={effectiveText} />
          </span>
          <Tag style={{ marginRight: 0 }}>命令</Tag>
        </>
      ),
      run: c.run,
    })),
    ...hitSessions.slice(0, 40).map((s) => ({
      key: `s:${s.session_id}`,
      node: (
        <>
          <SearchOutlined style={{ marginRight: 8, color: 'var(--text-secondary)' }} />
          <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            <HighlightText text={s.title || s.case_id} query={effectiveText} />
            <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
              {/* 批次四百四十七：状态走人话词表（此前直出英文枚举，运维要自己翻译） */}
              {sessionStatusPlain(s.status, s.status)}
            </Typography.Text>
          </span>
          <Tag style={{ marginRight: 0 }}>会话</Tag>
        </>
      ),
      run: () => {
        openSession(s.session_id); // 会话选择进 URL（批次二百追加二）
        close();
      },
    })),
  ];

  useEffect(() => {
    setActive(0);
  }, [query]);

  useEffect(() => {
    const el = listRef.current?.querySelector('[data-active="true"]');
    el?.scrollIntoView({ block: 'nearest' });
  }, [active]);

  const commit = (row: (typeof rows)[number]) => {
    if (effectiveText.trim()) setHistory(pushHistory(effectiveText.trim()));
    row.run();
  };

  const onInputKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive((i) => Math.min(i + 1, rows.length - 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const row = rows[active];
      if (row) commit(row);
    }
  };

  return (
    <Modal
      open={open}
      onCancel={close}
      footer={null}
      width={560}
      styles={{ body: { padding: 12 } }}
      title={<span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>命令面板</span>}
      destroyOnClose
    >
      <input
        autoFocus
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={onInputKeyDown}
        placeholder="搜索命令与会话…"
        style={{
          width: '100%',
          boxSizing: 'border-box',
          padding: '8px 10px',
          fontSize: 14,
          borderRadius: 8,
          border: '1px solid var(--border, #ddd)',
          outline: 'none',
          background: 'var(--bg, #fff)',
          color: 'var(--text, #333)',
        }}
      />
      <div style={{ margin: '8px 0' }}>
        <Segmented
          size="small"
          value={prefixScope ?? scope}
          onChange={(v) => {
            // tab 点击 = 换前缀（前缀是唯一真源，输入框内容同步改写）
            const v2 = v as Scope;
            const base = effectiveText;
            if (v2 === 'commands') setQuery(`> ${base}`);
            else if (v2 === 'sessions') setQuery(`# ${base}`);
            else setQuery(base);
          }}
          options={[
            { label: '全部', value: 'all' },
            { label: '命令', value: 'commands' },
            { label: '会话', value: 'sessions' },
          ]}
        />
      </div>
      {!query.trim() && history.length > 0 && (
        <div style={{ marginBottom: 8, display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center' }}>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            最近：
          </Typography.Text>
          {history.slice(0, 6).map((h) => (
            <Tag
              key={h}
              style={{ cursor: 'pointer', marginInlineEnd: 0 }}
              onClick={() => setQuery(h)}
            >
              {h}
            </Tag>
          ))}
          <Typography.Link
            style={{ fontSize: 11 }}
            onClick={() => {
              lsRemove(HISTORY_KEY);
              setHistory([]);
            }}
          >
            清空
          </Typography.Link>
        </div>
      )}
      <div ref={listRef} style={{ maxHeight: 360, overflowY: 'auto' }}>
        {rows.length === 0 ? (
          <Typography.Text type="secondary" style={{ display: 'block', textAlign: 'center', padding: 24 }}>
            {words.length ? '没有匹配结果' : '输入以搜索会话'}
          </Typography.Text>
        ) : (
          rows.map((row, i) => (
            <div
              key={row.key}
              data-active={i === active}
              onMouseEnter={() => setActive(i)}
              onClick={() => commit(row)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 4,
                padding: '7px 10px',
                borderRadius: 8,
                cursor: 'pointer',
                fontSize: 13,
                background: i === active ? 'var(--ant-color-fill-tertiary, rgba(0,0,0,0.04))' : undefined,
              }}
            >
              {row.node}
            </div>
          ))
        )}
      </div>
      {/* 快捷键行（批次一百六十九）：scope 前缀语法从标题挪到页脚，新人可发现、老人不占首屏 */}
      <div
        style={{
          marginTop: 8, paddingTop: 8, borderTop: '1px solid var(--border, #eee)',
          display: 'flex', flexWrap: 'wrap', gap: 10, fontSize: 11, color: 'var(--text-secondary, #999)',
        }}
      >
        <span>↑↓ 选择</span>
        <span>Enter 执行</span>
        <span>Esc 关闭</span>
        <span>
          <code>{'>'}</code> 只搜命令
        </span>
        <span>
          <code>#</code> 只搜会话
        </span>
      </div>
    </Modal>
  );
}

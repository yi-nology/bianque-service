// 血缘抽屉（批次三百二十三，octop 三面对标轮）：GET /api/v1/lineage 焦点子图的
// UI 消费面——三页入口（专家卡「血缘」/技能行「血缘」/MCP 卡「血缘」）。
// 对标判定入档：octop 强在调试闭环、扁鹊强在治理与血缘——LineageHub 后端单源
// （used_by/granted_by 反查同源）此前零前端消费者，本组件把这份闲置资产接活。
//
// 交互约定：
// - 点节点=换焦点重查（焦点历史栈可回退，深度上限 10）；
// - 深度 1/2 Segmented（后端钳制同款）；
// - 「打开页面」按焦点 kind 跳对应资产页（useAssetNav 单源）并关抽屉；
// - SVG 图是装饰面（aria-hidden），节点清单（分组按钮）是无障碍等价面——
//   两路点击同源 refocus，测试走清单路。
import { Alert, Button, Drawer, Segmented, Space, Spin, Tag, Typography } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import * as lineageApi from '../../api/lineage';
import { errMsg } from '../../api/client';
import type { LineageView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import {
  KIND_LABEL,
  NODE_H,
  NODE_W,
  RELATION_LABEL,
  layoutLineage,
  truncateLabel,
} from '../../utils/lineageLayout';
import type { LineageNodePos } from '../../utils/lineageLayout';

// 节点配色与装配图（PluginsView AssemblyGraph）同族：专家=品牌、技能=teal、MCP=purple。
const KIND_COLOR: Record<string, string> = {
  expert: 'var(--fn-color-brand)',
  skill: '#13c2c2',
  server: '#722ed1',
};
const RELATION_COLOR: Record<string, string> = {
  skill: '#5b8ff6',
  grants: '#722ed1',
  requires_mcp: '#13c2c2',
};
// 焦点 kind → 资产页键（useAssetNav.navigate 的 AssetView）。
const KIND_VIEW: Record<string, 'experts' | 'skills' | 'mcp'> = {
  expert: 'experts',
  skill: 'skills',
  server: 'mcp',
};

export function LineageDrawer({ focus, onClose }: { focus: string | null; onClose: () => void }) {
  // cur 当前焦点（点节点后与入口 focus 漂移）；hist 焦点历史（回退栈）。
  const [cur, setCur] = useState<string | null>(null);
  const [hist, setHist] = useState<string[]>([]);
  const [depth, setDepth] = useState(1);
  const [view, setView] = useState<LineageView | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [nonce, setNonce] = useState(0); // 重试触发器
  const navigate = useAssetNav((s) => s.navigate);

  // 入口焦点变化：重置漂移态（换入口=新会话式浏览）。
  useEffect(() => {
    if (focus == null) return;
    setCur(focus);
    setHist([]);
    setView(null);
    setError('');
  }, [focus]);

  useEffect(() => {
    if (focus == null || cur == null) return;
    let alive = true;
    setLoading(true);
    lineageApi
      .getLineage(cur, depth)
      .then((v) => {
        if (!alive) return;
        setView(v);
        setError('');
      })
      .catch((e) => {
        if (alive) setError(errMsg(e, '血缘查询失败'));
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [focus, cur, depth, nonce]);

  // refocus 点节点换焦点（历史栈压入旧焦点；StrictMode 双调用安全——不在 updater 内做副作用）。
  const refocus = useCallback(
    (name: string) => {
      if (name === cur) return;
      if (cur) setHist((h) => [...h, cur].slice(-10));
      setCur(name);
    },
    [cur],
  );

  const back = () => {
    if (hist.length === 0) return;
    setCur(hist[hist.length - 1]);
    setHist(hist.slice(0, -1));
  };

  const layout = useMemo(() => (view ? layoutLineage(view) : null), [view]);
  const focusKind = view?.focus?.kind ?? 'skill';
  const openFocusPage = () => {
    if (!cur) return;
    navigate(KIND_VIEW[focusKind] ?? 'experts', cur);
    onClose();
  };

  // 节点清单按 kind 分组（无障碍等价面 + 图例）。
  const groups = useMemo(() => {
    const g: Record<string, LineageNodePos[]> = {};
    for (const n of layout?.nodes ?? []) {
      (g[n.kind] ??= []).push(n);
    }
    return g;
  }, [layout]);

  return (
    <Drawer
      title={
        <Space size={6}>
          装配血缘
          {cur && (
            <>
              <Tag color={KIND_COLOR[focusKind] === 'var(--fn-color-brand)' ? 'blue' : focusKind === 'skill' ? 'cyan' : 'purple'} style={{ marginRight: 0 }}>
                {KIND_LABEL[(focusKind as 'expert' | 'skill' | 'server')] ?? focusKind}
              </Tag>
              <Typography.Text style={{ fontSize: 13 }}>{cur}</Typography.Text>
            </>
          )}
        </Space>
      }
      width={640}
      open={focus != null}
      onClose={onClose}
      extra={
        <Space size={8}>
          <Button size="small" disabled={hist.length === 0} onClick={back}>
            回退
          </Button>
          <Segmented
            size="small"
            value={depth}
            onChange={(v) => setDepth(Number(v))}
            options={[
              { label: '1 跳', value: 1 },
              { label: '2 跳', value: 2 },
            ]}
          />
          <Button size="small" type="primary" disabled={!view} onClick={openFocusPage}>
            打开页面
          </Button>
        </Space>
      }
    >
      {error && (
        <Alert
          type="error"
          showIcon
          message={error}
          style={{ marginBottom: 12 }}
          action={
            <Button size="small" onClick={() => setNonce((n) => n + 1)}>
              重试
            </Button>
          }
        />
      )}
      <Spin spinning={loading}>
        {layout && (
          <>
            <svg
              width="100%"
              viewBox={`0 0 ${layout.width} ${layout.height}`}
              role="img"
              aria-label={`${cur ?? ''} 装配血缘图`}
              style={{ display: 'block' }}
            >
              {layout.edges.map((e, i) => (
                <path
                  key={`e${i}`}
                  d={e.path}
                  fill="none"
                  stroke={RELATION_COLOR[e.relation] ?? '#bfbfbf'}
                  strokeWidth={e.hot ? 2 : 1.2}
                  strokeOpacity={e.hot ? 0.9 : 0.35}
                >
                  <title>{`${e.from.name} → ${e.to.name}（${RELATION_LABEL[e.relation] ?? e.relation}）`}</title>
                </path>
              ))}
              {layout.nodes.map((n) => (
                <g
                  key={`${n.kind}:${n.name}`}
                  style={{ cursor: 'pointer' }}
                  onClick={() => refocus(n.name)}
                  data-lineage-node={n.name}
                >
                  <title>{`${KIND_LABEL[n.kind]} ${n.name}（点击换焦点）`}</title>
                  <rect
                    x={n.x}
                    y={n.y}
                    width={NODE_W}
                    height={NODE_H}
                    rx={6}
                    fill={n.isFocus ? KIND_COLOR[n.kind] : 'var(--fn-bg-container, #fff)'}
                    stroke={KIND_COLOR[n.kind]}
                    strokeWidth={n.isFocus ? 2 : 1.2}
                  />
                  <text
                    x={n.cx}
                    y={n.cy + 4}
                    textAnchor="middle"
                    fontSize={12}
                    fontWeight={n.isFocus ? 600 : 400}
                    fill={n.isFocus ? '#fff' : KIND_COLOR[n.kind]}
                  >
                    {truncateLabel(n.name)}
                  </text>
                </g>
              ))}
            </svg>
            {/* 图例：节点三色 + 边三 relation（与装配图配色同族） */}
            <Space size={12} wrap style={{ margin: '8px 0' }}>
              {(Object.keys(KIND_LABEL) as Array<'expert' | 'skill' | 'server'>).map((k) => (
                <span key={k} style={{ fontSize: 11, color: 'var(--fn-text-tertiary)' }}>
                  <span
                    style={{
                      display: 'inline-block',
                      width: 8,
                      height: 8,
                      borderRadius: 2,
                      background: KIND_COLOR[k],
                      marginRight: 4,
                    }}
                  />
                  {KIND_LABEL[k]}
                </span>
              ))}
              {Object.entries(RELATION_LABEL).map(([r, label]) => (
                <span key={r} style={{ fontSize: 11, color: 'var(--fn-text-tertiary)' }}>
                  <span
                    style={{
                      display: 'inline-block',
                      width: 14,
                      height: 2,
                      background: RELATION_COLOR[r],
                      marginRight: 4,
                      verticalAlign: 'middle',
                    }}
                  />
                  {label}
                </span>
              ))}
            </Space>
            {(layout.edges.length === 0) && (
              <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
                该焦点当前没有装配边（未挂技能 / 未授予 MCP / 无引用方）——图中仅焦点自身。
              </Typography.Paragraph>
            )}
            {/* 节点清单（分组按钮=无障碍等价面；点按钮与点图节点同源 refocus） */}
            {(Object.keys(groups) as Array<'expert' | 'skill' | 'server'>).map((k) =>
              groups[k]?.length ? (
                <div key={k} style={{ marginBottom: 8 }}>
                  <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
                    {KIND_LABEL[k]}（{groups[k].length}）
                  </Typography.Text>
                  <Space size={4} wrap>
                    {groups[k].map((n) => (
                      <Button
                        key={n.name}
                        type={n.isFocus ? 'primary' : 'default'}
                        size="small"
                        style={{ fontSize: 11, height: 22 }}
                        onClick={() => refocus(n.name)}
                      >
                        {n.name}
                      </Button>
                    ))}
                  </Space>
                </div>
              ) : null,
            )}
          </>
        )}
        {!layout && !loading && !error && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            加载中…
          </Typography.Text>
        )}
      </Spin>
    </Drawer>
  );
}

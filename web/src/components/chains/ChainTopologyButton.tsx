// 会话页链运行时拓扑入口：entry=chain 的会话显示「链拓扑」按钮，抽屉内只读画布
// 按 chain_node 事件实况高亮执行路径（跑了哪些节点/命中哪条分支/卡在哪个闸门）。
// 状态源 = sessionStore 事件账本（SSE 实况 + 回放同源），不另拉接口。
import { App as AntApp, Button, Drawer, Space, Tag, Tooltip, Typography } from 'antd';
import { ApartmentOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useState } from 'react';
import { listChains, getChainDef } from '../../api/chains';
import { listExperts } from '../../api/experts';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { ExpertView } from '../../types/api';
import { parseChainSpec } from '../../utils/chainGraph';
import type { ChainSpecVM } from '../../utils/chainGraph';
import { chainRunStates, chainSlugOf } from '../../utils/chainRuntime';
import { ChainCanvas } from './ChainCanvas';

// 图例：节点右上角状态点（与 ChainCanvas RUN_STATE_VISUAL 同色）。
const LEGEND: { color: string; label: string }[] = [
  { color: '#5b8ff6', label: '执行中' },
  { color: '#3fb950', label: '成功/已批准' },
  { color: '#9254de', label: '等待审批' },
  { color: '#faad14', label: '被拦降级' },
  { color: '#ff4d4f', label: '失败/驳回/超时' },
  { color: '#8c8c8c', label: '未执行' },
];

export function ChainTopologyButton({ session }: { session: { entry?: string | null; pinned_expert?: string | null; session_id?: string } }) {
  const { message } = AntApp.useApp();
  const slug = chainSlugOf(session);
  const [open, setOpen] = useState(false);
  const [spec, setSpec] = useState<ChainSpecVM | null>(null);
  const [missing, setMissing] = useState(false);
  const [experts, setExperts] = useState<ExpertView[]>([]);
  const events = useSessionStore((s) => s.events);

  const states = useMemo(() => chainRunStates(events), [events]);
  const expertNames = useMemo(() => {
    const m: Record<string, string> = {};
    for (const e of experts) m[e.slug] = e.name;
    return m;
  }, [experts]);

  // 打开时按 slug 寻结构：自定义链走模板表；包声明链（system-patrol/fault-diagnosis 等
  // 固定在 experts 资产）走 /chains/def 只读面。两处都没有 → 提示模板缺失。
  useEffect(() => {
    if (!open || !slug) return;
    setMissing(false);
    void listChains()
      .then((r) => {
        const t = (r.chains ?? []).find((c) => c.slug === slug);
        if (t) {
          setSpec(parseChainSpec(t.spec_yaml));
          return null;
        }
        return getChainDef(slug).then((d) => {
          if (d.spec_yaml) setSpec(parseChainSpec(d.spec_yaml));
          else setMissing(true);
        });
      })
      .catch((e) => message.error(errMsg(e, '链结构加载失败')));
    void listExperts()
      .then((r) => setExperts(r.experts ?? []))
      .catch(() => {});
  }, [open, slug, message]);

  if (!slug) return null;
  return (
    <>
      <Tooltip title="本次会话由该诊断链编排：画布按真实执行路径高亮（实况跟随）">
        <Button size="small" icon={<ApartmentOutlined />} onClick={() => setOpen(true)}>
          链拓扑
        </Button>
      </Tooltip>
      <Drawer
        title={`链运行拓扑：${slug}`}
        width={Math.min(1080, window.innerWidth - 48)}
        open={open}
        destroyOnClose
        onClose={() => setOpen(false)}
      >
        {missing ? (
          <Typography.Text type="secondary">
            未找到该链的结构定义：自定义链可能已被删除，包声明链需在 experts 资产的 chain.yaml 中存在。
          </Typography.Text>
        ) : spec ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
            <ChainCanvas
              spec={spec}
              expertNames={expertNames}
              states={states}
              fitKey={`${slug}:${session.session_id ?? ''}`}
              emptyHint="这条链没有定义任何步骤"
            />
            <Space size={4} wrap>
              {LEGEND.map((l) => (
                <Tag key={l.label} style={{ margin: 0 }} color={l.color}>
                  {l.label}
                </Tag>
              ))}
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                状态点为节点最新执行状态；未命中分支的节点整体置灰。
                {Object.keys(states).length === 0 && ' 本会话无链节点执行留痕（该编排不经链节点执行器），仅展示结构。'}
              </Typography.Text>
            </Space>
          </div>
        ) : (
          <Typography.Text type="secondary">加载链模板…</Typography.Text>
        )}
      </Drawer>
    </>
  );
}

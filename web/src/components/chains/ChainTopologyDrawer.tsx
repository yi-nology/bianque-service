// 链运行拓扑抽屉（可独立打开）：给定 slug + 会话 id，结构从模板表/包声明链双路寻址，
// 状态源 = sessionStore 事件账本（调用方须先 selectSession 让 SSE/回放流入）。
// 从 ChainTopologyButton 抽出——会话头部按钮与链运行历史「拓扑」直达两处共用。
import { App as AntApp, Drawer, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { listChains, getChainDef } from '../../api/chains';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { parseChainSpec } from '../../utils/chainGraph';
import type { ChainSpecVM } from '../../utils/chainGraph';
import { chainRunStates } from '../../utils/chainRuntime';
import { ChainCanvas } from './ChainCanvas';
import { useExpertOptions } from '../../hooks/useExpertNames';

// 图例：节点右上角状态点（与 ChainCanvas RUN_STATE_VISUAL 同色）。
export const CHAIN_TOPOLOGY_LEGEND: { color: string; label: string }[] = [
  { color: '#5b8ff6', label: '执行中' },
  { color: '#3fb950', label: '成功/已批准' },
  { color: '#9254de', label: '等待审批' },
  { color: '#faad14', label: '被拦降级' },
  { color: '#ff4d4f', label: '失败/驳回/超时' },
  { color: '#8c8c8c', label: '未执行' },
];

export function ChainTopologyDrawer({ open, slug, sessionId, onClose }: {
  open: boolean;
  slug: string;
  sessionId: string;
  onClose: () => void;
}) {
  const { message } = AntApp.useApp();
  const [spec, setSpec] = useState<ChainSpecVM | null>(null);
  const [missing, setMissing] = useState(false);
  const events = useSessionStore((s) => s.events);
  const expertNames = useExpertOptions().bySlug;

  const states = chainRunStates(events);

  // 打开时按 slug 寻结构：自定义链走模板表；包声明链（system-patrol/fault-diagnosis 等
  // 固定在 experts 资产）走 /chains/def 只读面。两处都没有 → 提示模板缺失。
  useEffect(() => {
    if (!open || !slug) return;
    setMissing(false);
    setSpec(null);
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
  }, [open, slug, message]);

  return (
    <Drawer
      title={`链运行拓扑：${slug}`}
      width={Math.min(1080, window.innerWidth - 48)}
      open={open}
      destroyOnClose
      onClose={onClose}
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
            fitKey={`${slug}:${sessionId}`}
            emptyHint="这条链没有定义任何步骤"
          />
          <Space size={4} wrap>
            {CHAIN_TOPOLOGY_LEGEND.map((l) => (
              <Tag key={l.label} style={{ margin: 0 }} color={l.color}>
                {l.label}
              </Tag>
            ))}
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              状态点为节点最新执行状态；未命中分支的节点整体置灰。
              {Object.keys(states).length === 0 && ' 本会话链节点留痕加载中或无留痕（非链节点编排仅展示结构）。'}
            </Typography.Text>
          </Space>
        </div>
      ) : (
        <Typography.Text type="secondary">加载链模板…</Typography.Text>
      )}
    </Drawer>
  );
}

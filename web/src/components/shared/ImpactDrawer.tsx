// reload 影响面 Drawer（完整版规划 Phase E）：结构化 impact 分组渲染 + 人读 warnings；
// 每条 impact 的技能/专家/server 名可点跳转对侧页高亮定位。数据来自 expertsStore.reload。
import { ApiOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Alert, Button, Drawer, Space, Tag, Tooltip, Typography } from 'antd';
import type { ReloadImpactView } from '../../types/api';
import { groupImpacts } from '../../utils/assetView';
import { useAssetNav } from '../../store/assetNavStore';

// impact 里三类主体的跳转目标：技能→skills 页、专家→experts 页、server→mcp 页。
function SubjectChip({ kind, name }: { kind: 'skill' | 'expert' | 'server'; name?: string }) {
  const navigate = useAssetNav((s) => s.navigate);
  if (!name) return null;
  const view = kind === 'skill' ? 'skills' : kind === 'expert' ? 'experts' : 'mcp';
  return (
    <Button type="link" size="small" style={{ padding: 0, fontSize: 12, height: 'auto' }}
      onClick={() => navigate(view, name)}>
      {kind === 'skill' ? <ThunderboltOutlined style={{ fontSize: 11, marginRight: 2 }} /> : kind === 'server' ? <ApiOutlined style={{ fontSize: 11, marginRight: 2 }} /> : null}
      {name}
    </Button>
  );
}

function Delta({ im }: { im: ReloadImpactView }) {
  const diff = (list?: string[], negative = false) =>
    (list ?? []).map((v) => (
      <Tag key={v} color={negative ? 'red' : 'green'} style={{ marginRight: 4, fontSize: 11 }}>
        {negative ? '−' : '+'}
        {v}
      </Tag>
    ));
  if (im.type === 'skill_version_changed' || im.type === 'skill_maturity_changed') {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {im.from || '（新增）'} → <Typography.Text strong style={{ fontSize: 12 }}>{im.to}</Typography.Text>
      </Typography.Text>
    );
  }
  if (im.type === 'deprecation') {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        窗口至 <Typography.Text strong style={{ fontSize: 12 }}>{im.to || '（未设 remove_after）'}</Typography.Text>
      </Typography.Text>
    );
  }
  return (
    <Space size={0} wrap>
      {diff(im.tools_added)}
      {diff(im.tools_removed, true)}
    </Space>
  );
}

export function ImpactDrawer({
  open,
  expertCount,
  warnings,
  impact,
  onClose,
}: {
  open: boolean;
  expertCount: number;
  warnings: string[];
  impact: ReloadImpactView[];
  onClose: () => void;
}) {
  const sections = groupImpacts(impact);
  return (
    <Drawer
      title={`重载影响面 · ${expertCount} 专家`}
      width={520}
      open={open}
      onClose={onClose}
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        {impact.length === 0 && (
          <Typography.Text type="secondary">
            本次重载无可观察变化（重启后首次重载也没有 diff 基线；双副本部署时影响面只在受理重载的副本呈现）。
          </Typography.Text>
        )}
        {sections.map((sec) => (
          <Space key={sec.type} direction="vertical" size={4} style={{ width: '100%' }}>
            <Typography.Text strong style={{ fontSize: 13 }}>
              {sec.title}
              <Tag style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>{sec.items.length}</Tag>
            </Typography.Text>
            {sec.items.map((im, i) => (
              <Space key={i} size={6} wrap style={{ paddingLeft: 8 }}>
                {im.skill ? <SubjectChip kind="skill" name={im.skill} /> : null}
                {im.expert ? <SubjectChip kind="expert" name={im.expert} /> : null}
                {im.server ? <SubjectChip kind="server" name={im.server} /> : null}
                <Delta im={im} />
                {(im.used_by?.length ?? 0) > 0 && (
                  <Tooltip title={`波及：${im.used_by!.join('、')}`}>
                    <Tag style={{ marginRight: 0, fontSize: 11 }}>波及 {im.used_by!.length}</Tag>
                  </Tooltip>
                )}
              </Space>
            ))}
          </Space>
        ))}
        {warnings.length > 0 && (
          <Space direction="vertical" size={4} style={{ width: '100%' }}>
            <Typography.Text strong style={{ fontSize: 13 }}>警告（{warnings.length}）</Typography.Text>
            {warnings.map((w, i) => (
              <Alert key={i} type="warning" showIcon message={w} style={{ fontSize: 12 }} />
            ))}
          </Space>
        )}
      </Space>
    </Drawer>
  );
}

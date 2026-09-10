// 专家卡片：元数据 + 启停开关（三层 UI 递进：注册表命中渲染专属组件，否则通用卡片；
// extra_fields 声明式键值直接铺在卡片上，spec §6）。
import { Button, Card, Switch, Tag, Tooltip, Typography } from 'antd';
import { LockOutlined } from '@ant-design/icons';
import type { ExpertView } from '../../types/api';
import { expertUIRegistry } from './registry';

function LayerTag({ layer }: { layer: string }) {
  const names: Record<string, string> = {
    expert: '领域专家',
    flow: '流程',
    primary: '调度',
    support: '支撑',
    governance: '治理',
  };
  return <Tag style={{ marginRight: 0 }}>{names[layer] ?? layer}</Tag>;
}

function ExpertCardInner({
  expert,
  onToggle,
  onEditSkills,
}: {
  expert: ExpertView;
  onToggle: (slug: string, enabled: boolean) => void;
  onEditSkills?: (expert: ExpertView) => void;
}) {
  const stopped = !expert.enabled;
  return (
    <Card
      size="small"
      style={{ opacity: stopped ? 0.55 : 1 }}
      title={
        <span style={{ fontSize: 13 }}>
          {expert.name}
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 6 }}>
            {expert.slug}
          </Typography.Text>
        </span>
      }
      extra={
        <Tooltip title={expert.locked ? '链路基座/安全红线，不可停用' : stopped ? '已停用（点击启用）' : '启用中（点击停用）'}>
          <span>
            {expert.locked && <LockOutlined style={{ marginRight: 6, color: 'var(--text-secondary)' }} />}
            <Switch
              size="small"
              checked={expert.enabled}
              disabled={expert.locked}
              onChange={(v) => onToggle(expert.slug, v)}
            />
          </span>
        </Tooltip>
      }
    >
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, marginBottom: 6 }}>
        <Tag color="blue" style={{ marginRight: 0 }}>{expert.pack}</Tag>
        <LayerTag layer={expert.layer} />
        {expert.route_priority && <Tag color="purple" style={{ marginRight: 0 }}>{expert.route_priority}</Tag>}
        {expert.route_group && expert.route_group !== '-' && (
          <Tag style={{ marginRight: 0 }}>{expert.route_group}</Tag>
        )}
        <Tag style={{ marginRight: 0 }}>{expert.kind}</Tag>
      </div>
      {expert.route_desc && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 4 }}>
          {expert.route_desc}
        </Typography.Paragraph>
      )}
      {expert.route_keywords.length > 0 && (
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          路由词：{expert.route_keywords.join(' / ')}
        </Typography.Text>
      )}
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center', margin: '4px 0' }}>
        {(expert.skills?.length ?? 0) > 0 ? (
          expert.skills!.map((sk) => (
            <Tooltip key={sk.name} title={sk.description || sk.name}>
              <Tag
                color="geekblue"
                style={{ marginRight: 0, fontSize: 11, cursor: onEditSkills ? 'pointer' : undefined }}
                onClick={() => onEditSkills?.(expert)}
              >
                ⚡{sk.name}
              </Tag>
            </Tooltip>
          ))
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            无技能
          </Typography.Text>
        )}
        {onEditSkills && (
          <Button type="link" size="small" style={{ padding: 0, fontSize: 11 }} onClick={() => onEditSkills(expert)}>
            挂摘技能
            {expert.overridden ? '（已覆盖）' : ''}
          </Button>
        )}
      </div>
      {Object.entries(expert.extras ?? {}).map(([k, v]) => (
        <Typography.Text key={k} type="secondary" style={{ fontSize: 11, display: 'block' }}>
          {k}：{v}
        </Typography.Text>
      ))}
    </Card>
  );
}

export function ExpertCard(props: {
  expert: ExpertView;
  onToggle: (slug: string, enabled: boolean) => void;
  onEditSkills?: (expert: ExpertView) => void;
}) {
  const { expert, onToggle, onEditSkills } = props;
  const Custom = expertUIRegistry[expert.slug];
  if (Custom) {
    return (
      <div style={{ opacity: expert.enabled ? 1 : 0.55 }}>
        <Custom expert={expert} />
      </div>
    );
  }
  return <ExpertCardInner expert={expert} onToggle={onToggle} onEditSkills={onEditSkills} />;
}

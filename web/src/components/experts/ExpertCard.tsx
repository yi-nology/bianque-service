// 专家卡片：元数据 + 启停开关（三层 UI 递进：注册表命中渲染专属组件，否则通用卡片；
// extra_fields 声明式键值直接铺在卡片上，spec §6）。
// 完整版规划 Phase E：技能 chip 带版本区间/optional 约束（契约清单）、grants 血缘行可点跳 MCP 页、
// 跳转 focus 高亮（data-asset-name）。
import { Button, Card, Popover, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import { LockOutlined, ThunderboltOutlined, ApiOutlined} from '@ant-design/icons';
import type { ExpertView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { MaturityTag } from '../shared/MaturityTag';
import { expertUIRegistry } from './registry';
import { useAuthStore } from '../../store/authStore';
import { itemBlocked, useAssetScopeStore } from '../../store/assetScopeStore';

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
  focused,
  onToggle,
  onEditSkills,
  onChat,
  onMakeChain,
  onLineage,
}: {
  expert: ExpertView;
  focused?: boolean;
  onToggle: (slug: string, enabled: boolean) => void;
  onEditSkills?: (expert: ExpertView) => void;
  onChat?: (slug: string) => void;
  onMakeChain?: (expert: ExpertView) => void;
  onLineage?: (expert: ExpertView) => void;
}) {
  const stopped = !expert.enabled;
  const navigate = useAssetNav((s) => s.navigate);
  // 用户可用面（批次六百二十六）：管理员看全局开关；所有人看「对我启用」开关。
  const role = useAuthStore((s) => s.role);
  const surface = useAssetScopeStore((s) => s.surface);
  const myItem = useAssetScopeStore((s) => s.itemOf('experts', expert.slug));
  const setSelf = useAssetScopeStore((s) => s.setSelf);
  const myBlocked = myItem ? itemBlocked(surface, myItem) : null;
  const myOff = !!myItem && (myItem.self_disabled || myItem.admin_denied);
  const unavailable = stopped || myOff;
  return (
    <Card
      size="small"
      data-asset-name={expert.slug}
      className={focused ? 'asset-focus' : undefined}
      style={{ opacity: unavailable ? 0.55 : 1 }}
      title={
        <span style={{ fontSize: 13 }}>
          {expert.name}
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 6 }}>
            {expert.slug}
          </Typography.Text>
        </span>
      }
      extra={
        <Space size={6}>
          {/* 全局启停（管理员）：非 admin 禁用（写这个会 403）——开关仍在位，说明"这是全局项" */}
          <Tooltip
            title={
              role !== 'admin'
                ? '全局启停（仅管理员可改；右侧开关是你的个人可用面）'
                : expert.locked
                  ? '链路基座/安全红线，不可停用'
                  : stopped
                    ? '全局已停用（点击启用）'
                    : '全局启用中（点击停用）'
            }
          >
            <span>
              {expert.locked && <LockOutlined style={{ marginRight: 6, color: 'var(--text-secondary)' }} />}
              <Switch
                size="small"
                checked={expert.enabled}
                disabled={expert.locked || role !== 'admin'}
                onChange={(v) => onToggle(expert.slug, v)}
              />
            </span>
          </Tooltip>
          {/* 对我启用（用户可用面）：只做减法；管理员禁用/全局停用/基座锁定不可操作 */}
          {myItem && (
            <Tooltip title={myBlocked ?? (myItem.self_disabled ? '我的可用面：已关闭（点击启用）' : '我的可用面：已启用（点击关闭）')}>
              <span>
                <Switch
                  size="small"
                  checked={!myItem.self_disabled}
                  disabled={!!myBlocked}
                  onChange={(v) => void setSelf('experts', expert.slug, v)}
                />
              </span>
            </Tooltip>
          )}
        </Space>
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
        {myItem?.admin_denied && <Tag color="orange" style={{ marginRight: 0 }}>管理员禁用</Tag>}
        {myItem?.self_disabled && <Tag color="red" style={{ marginRight: 0 }}>我关闭了</Tag>}
        {/* 能力画像（专家调度设计阶段三透出）：历史执行量+成功率，无数据不显示（0 值=无数据） */}
        {expert.runs != null && expert.runs > 0 && (
          <Tooltip title="能力画像：历史执行量与成功率（调度改派排序依据）">
            <Tag color={expert.success_rate !== undefined && expert.success_rate >= 0.8 ? 'green' : expert.success_rate !== undefined && expert.success_rate >= 0.5 ? 'gold' : 'red'} style={{ marginRight: 0 }}>
              {expert.runs} 次 · {Math.round((expert.success_rate ?? 0) * 100)}%
            </Tag>
          </Tooltip>
        )}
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
            <span key={sk.name} style={{ display: 'inline-flex', alignItems: 'center', gap: 2 }}>
              <Tooltip
                title={
                  [
                    sk.description || sk.name,
                    sk.version ? `实际 v${sk.version}` : '',
                    sk.version_required ? `文件基座区间 ${sk.version_required}` : '',
                    sk.optional ? 'optional 引用（缺失警告降级）' : '',
                    expert.overridden ? '页面挂摘覆盖中，版本约束未校验' : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')
                }
              >
                <Tag
                  color="geekblue"
                  style={{ marginRight: 0, fontSize: 11, cursor: onEditSkills ? 'pointer' : undefined }}
                  onClick={() => onEditSkills?.(expert)}
                >
                  <ThunderboltOutlined style={{ fontSize: 10, marginRight: 2 }} />{sk.name}
                  {sk.version && sk.version !== '0.0.0' ? `@${sk.version}` : ''}
                  {sk.version_required ? ' ≈' : ''}
                </Tag>
              </Tooltip>
              <MaturityTag maturity={sk.maturity} />
            </span>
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
        {onMakeChain && (
          <Tooltip
            title={
              (expert.skills?.length ?? 0) === 0
                ? '该专家未挂技能，无可生成的操作流程（先挂摘技能）'
                : '以该专家为主角、按已挂技能顺序预填「操作流程链」草稿（每步钉扎对应技能），跳转链编辑器确认后保存'
            }
          >
            <Button
              type="link"
              size="small"
              style={{ padding: 0, fontSize: 11 }}
              disabled={(expert.skills?.length ?? 0) === 0}
              onClick={() => onMakeChain(expert)}
            >
              生成链
            </Button>
          </Tooltip>
        )}
        {onChat && (
          <Tooltip title={stopped ? '专家已停用，启用后可对话' : '绑定该专家开新会话：输入直派、多轮追问不再重路由'}>
            <Button
              type="link"
              size="small"
              style={{ padding: 0, fontSize: 11 }}
              disabled={stopped}
              onClick={() => onChat(expert.slug)}
            >
              对话
            </Button>
          </Tooltip>
        )}
        {onLineage && (
          <Tooltip title="装配血缘：该专家挂的技能、授予的 MCP server 与反向引用（1/2 跳焦点子图）">
            <Button type="link" size="small" style={{ padding: 0, fontSize: 11 }} onClick={() => onLineage(expert)}>
              血缘
            </Button>
          </Tooltip>
        )}
      </div>
      {(expert.grants?.length ?? 0) > 0 && (
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center', margin: '4px 0' }}>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>MCP：</Typography.Text>
          {/* 工具级授权正查（批次三百二十五）：hover 展开 allow 白名单明细——此前 grants
              只到 server 粒度，「具体能用哪些工具」页面零可见。unlimited=allow 空（全部工具）。 */}
          {expert.grants!.map((server) => {
            const g = expert.grant_tools?.find((x) => x.server === server);
            const limited = !!g && !g.unlimited && g.tools.length > 0;
            return (
              <Popover
                key={server}
                trigger="hover"
                title={<span style={{ fontSize: 12 }}>工具授权 · {server}</span>}
                content={
                  <div style={{ maxWidth: 320 }}>
                    {g == null ? (
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>（明细未随名册下发——旧后端形态）</Typography.Text>
                    ) : g.unlimited ? (
                      <Tag color="gold" style={{ fontSize: 11 }}>全部工具（allow 未限定）</Tag>
                    ) : (
                      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
                        {g.tools.map((t) => (
                          <Tag key={t} style={{ marginRight: 0, fontSize: 11 }}>{t}</Tag>
                        ))}
                      </div>
                    )}
                    <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 6 }}>
                      点击 server 名跳 MCP 页：契约面（声明 vs 授权差集）与连接态。
                    </Typography.Text>
                  </div>
                }
              >
                <Button type="link" size="small" style={{ padding: 0, fontSize: 11, height: 'auto' }}
                  onClick={() => navigate('mcp', server)}>
                  <ApiOutlined style={{ fontSize: 11, marginRight: 2 }} />{server}
                  {limited ? `·${g!.tools.length}` : ''}
                </Button>
              </Popover>
            );
          })}
        </div>
      )}
      {(expert.chain_refs?.length ?? 0) > 0 && (
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center', margin: '4px 0' }}>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>工作流：</Typography.Text>
          {expert.chain_refs!.map((slug) => (
            <Tooltip key={slug} title="引用本专家的工作流（点击跳工作流页）">
              <Tag
                color="geekblue"
                style={{ marginRight: 0, fontSize: 11, cursor: 'pointer' }}
                onClick={() => navigate('workflows', slug)}
              >
                {slug}
              </Tag>
            </Tooltip>
          ))}
        </div>
      )}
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
  focused?: boolean;
  onToggle: (slug: string, enabled: boolean) => void;
  onEditSkills?: (expert: ExpertView) => void;
  onChat?: (slug: string) => void;
  onMakeChain?: (expert: ExpertView) => void;
  onLineage?: (expert: ExpertView) => void;
}) {
  const { expert, focused, onToggle, onEditSkills, onChat, onMakeChain, onLineage } = props;
  const Custom = expertUIRegistry[expert.slug];
  if (Custom) {
    return (
      <div style={{ opacity: expert.enabled ? 1 : 0.55 }} data-asset-name={expert.slug}
        className={focused ? 'asset-focus' : undefined}>
        <Custom expert={expert} />
      </div>
    );
  }
  return (
    <ExpertCardInner expert={expert} focused={focused} onToggle={onToggle} onEditSkills={onEditSkills} onChat={onChat} onMakeChain={onMakeChain} onLineage={onLineage} />
  );
}

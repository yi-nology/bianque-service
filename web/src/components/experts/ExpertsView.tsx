// 专家页（平台化包管理界面）：route_group 分组名册 + 启停开关 + 重载。
// 启停带确认（停用改变路由语义）；基座锁定项开关禁用；重载失败弹错误清单（旧视图继续服务）。
import { Alert, App as AntApp, Button, Collapse, Empty, Space, Spin, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useEffect } from 'react';
import { useExpertsStore } from '../../store/expertsStore';
import type { ExpertView } from '../../types/api';
import { ExpertCard } from './ExpertCard';
import { GROUP_NAMES } from './registry';

const GROUP_ORDER = ['security', 'system', 'storage', 'network', 'middleware', 'tooling', 'knowledge', 'status_query'];

function groupLabel(g: string): string {
  return GROUP_NAMES[g] ?? g;
}

function sortGroups(groups: string[]): string[] {
  return [...groups].sort((a, b) => {
    const ia = GROUP_ORDER.indexOf(a);
    const ib = GROUP_ORDER.indexOf(b);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib) || a.localeCompare(b);
  });
}

export function ExpertsView() {
  const { message, modal } = AntApp.useApp();
  const { experts, groups, loading, loaded, reloadWarnings, fetch, toggle, reload } = useExpertsStore();

  useEffect(() => {
    if (!loaded) void fetch();
  }, [loaded, fetch]);

  const onToggle = (expert: ExpertView, enabled: boolean) => {
    const apply = () =>
      void toggle(expert.slug, enabled).then((ok) => {
        if (ok) {
          message.success(enabled ? `已启用 ${expert.name}` : `已停用 ${expert.name}（路由即刻走兜底）`);
        } else {
          message.error('操作失败，已回滚显示');
        }
      });
    if (!enabled) {
      modal.confirm({
        title: `停用「${expert.name}」？`,
        content: '停用后路由立即不再命中该专家，相关请求走兜底路径（决策树可见插拔留痕）。已运行会话不中断。',
        okText: '停用',
        okButtonProps: { danger: true },
        cancelText: '取消',
        onOk: apply,
      });
    } else {
      apply();
    }
  };

  const onReload = () => {
    void reload().then((ok) => {
      if (ok) message.success('专家包已重载');
      else message.error('重载失败：领域包校验未通过，旧视图继续服务');
    });
  };

  if (loading && !loaded) {
    return (
      <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <Spin tip="加载专家名册…" />
      </div>
    );
  }

  const items = sortGroups(groups).map((g) => {
    const members = experts.filter((e) => e.route_group === g);
    const enabledCount = members.filter((e) => e.enabled).length;
    return {
      key: g,
      label: (
        <span>
          {groupLabel(g)}
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            {enabledCount}/{members.length} 启用
          </Typography.Text>
        </span>
      ),
      children: (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: 8 }}>
          {members.map((e) => (
            <ExpertCard key={e.slug} expert={e} onToggle={(slug, enabled) => onToggle(e, enabled)} />
          ))}
        </div>
      ),
    };
  });
  // 未登记路由的条目（引擎节点等）归入「其他」。
  const ungrouped = experts.filter((e) => !e.route_group || e.route_group === '-');
  if (ungrouped.length > 0) {
    items.push({
      key: '-',
      label: (
        <span>
          其他
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            {ungrouped.filter((e) => e.enabled).length}/{ungrouped.length} 启用
          </Typography.Text>
        </span>
      ),
      children: (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: 8 }}>
          {ungrouped.map((e) => (
            <ExpertCard key={e.slug} expert={e} onToggle={(slug, enabled) => onToggle(e, enabled)} />
          ))}
        </div>
      ),
    });
  }

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            专家定义外置于 experts/ 领域包（文件管定义、页面管启停）；新增专家无需改动前端。
          </Typography.Text>
          <Button icon={<ReloadOutlined />} size="small" onClick={onReload}>
            重载专家包
          </Button>
        </Space>
        {reloadWarnings.map((w, i) => (
          <Alert key={i} type="warning" showIcon message={w} />
        ))}
        {experts.length === 0 ? (
          <Empty description="名册为空（experts 目录为空？点「重载专家包」或重启触发种子落盘）" />
        ) : (
          <Collapse
            size="small"
            defaultActiveKey={items.map((i) => i.key)}
            items={items}
          />
        )}
        {items.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            <Tag style={{ marginRight: 4 }}>提示</Tag>
            停用立即生效：决策树中可见「插拔闸门」留痕；基座（🔒）不可停用；重装同名包将重置为启用。
          </Typography.Text>
        )}
      </Space>
    </div>
  );
}

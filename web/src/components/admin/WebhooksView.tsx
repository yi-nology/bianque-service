// 事件源管理页主面（告警路由 + 事件源卡片列表 + 菜单动作）；抽屉与共用工具见同目录 WebhookSourceDrawer/WebhookEventsDrawer/webhookHelpers。
import { App as AntApp, Button, Card, Dropdown, Form, Input, Modal, Select, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, EllipsisOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import {
  deleteWebhookSource, listWebhookSources, resetWebhookSecret, updateWebhookSource,
  createAlertRoute, deleteAlertRoute, listAlertRoutes, setAlertRouteEnabled, updateAlertRoute,
  type AlertRouteSaveReq, type AlertRouteUpdateReq, type AlertRouteView, type WebhookFilter, type WebhookSourceView,
} from '../../api/webhooks';
import { fmtDateTime } from '../../utils/datetime';
import { useAuthStore } from '../../store/authStore';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { useListResource } from '../../hooks/useListResource';
import { Tile } from '../shared/Tile';
import { WebhookSourceDrawer } from './WebhookSourceDrawer';
import { WebhookEventsDrawer } from './WebhookEventsDrawer';
import { copyCurl, copyEndpoint, curlLive, endpointOf, secretModal } from './webhookHelpers';

// 路由编辑表单字段集（批次五百五十六 E）：与后端 AlertRouteInput 一一对应。
// ⚠️ 后端 update 端点走**整对象语义**（req 全字段整体覆盖）⇒ 表单字段集必须与
// AlertRouteInput 等宽，漏一个字段即被空值覆盖（team_id 漏传=路由被改回全局）。
interface RouteFormValues {
  name: string;
  severity: string;
  source: string;
  labels: string;
  chain: string;
  team_id: string;
  enabled: boolean;
}

const filtersCountOf = (s: WebhookSourceView): number => {
  try {
    return s.filters ? (JSON.parse(s.filters) as WebhookFilter[]).length : 0;
  } catch {
    return 0;
  }
};

export function WebhooksView() {
  const { message, modal } = AntApp.useApp();
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [routes, setRoutes] = useState<AlertRouteView[]>([]);
  const [routeTeamDraft, setRouteTeamDraft] = useState<string | undefined>(undefined);
  // 正在编辑的路由（null=未打开编辑态）；配合 routeForm 回填全字段。
  const [routeEdit, setRouteEdit] = useState<AlertRouteView | null>(null);
  const [routeForm] = Form.useForm<RouteFormValues>();

  const loadRoutes = useCallback(async () => {
    try {
      const r = await listAlertRoutes();
      setRoutes(r.items ?? []);
    } catch {
      setRoutes([]); // 路由面不可达不阻塞事件源主面（503 语义=旧实例）
    }
  }, []);

  const addRoute = async () => {
    try {
      // AlertRouteSaveReq 全键形状：空串=全匹配档（severity/source/labels/chain 后续行内补）。
      const body: AlertRouteSaveReq = {
        name: '',
        severity: '',
        source: '',
        labels: '',
        chain: '',
        team_id: routeTeamDraft || '',
      };
      await createAlertRoute(body);
      message.success('路由已建（默认全匹配落团；编辑 labels/severity 后生效过滤）');
      await loadRoutes();
    } catch (e) {
      message.error(errMsg(e, '路由创建失败'));
    }
  };

  // 打开编辑：按被编辑行的现值回填全字段（整对象语义 ⇒ 表单必须是完整快照）。
  const openRouteEdit = (r: AlertRouteView) => {
    setRouteEdit(r);
    routeForm.setFieldsValue({
      name: r.name,
      severity: r.severity,
      source: r.source,
      labels: r.labels,
      chain: r.chain,
      team_id: r.team_id,
      enabled: r.enabled,
    });
  };

  const saveRouteEdit = async () => {
    const r = routeEdit;
    if (!r) return;
    try {
      const v = await routeForm.validateFields();
      // 整对象语义（批次五百五十六 E）：7 个字段**全传**，少一个就被空值覆盖。
      // team_id 空串=回全局（仅 admin 可为）⇒ 非 admin 一律回原值，不给越权改归属的入口。
      const body: Omit<AlertRouteUpdateReq, 'id'> = {
        name: v.name ?? '',
        severity: v.severity ?? '',
        source: v.source ?? '',
        labels: v.labels ?? '',
        chain: v.chain ?? '',
        team_id: isAdmin ? (v.team_id ?? '') : r.team_id,
        enabled: v.enabled ?? r.enabled,
      };
      await updateAlertRoute(r.id, body);
      message.success('路由已更新');
      setRouteEdit(null);
      await loadRoutes();
    } catch (e) {
      message.error(errMsg(e, '更新失败'));
    }
  };

  const toggleRoute = async (r: AlertRouteView, next: boolean) => {
    try {
      await setAlertRouteEnabled(r.id, next);
      await loadRoutes();
    } catch (e) {
      message.error(errMsg(e, '路由启停失败'));
    }
  };

  const removeRoute = (r: AlertRouteView) => {
    modal.confirm({
      title: `删除路由 #${r.id}？`,
      content: '删除后对应告警回落 severity 缺省映射（产出全局会话）。',
      okText: '删除',
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteAlertRoute(r.id);
          message.success('路由已删除');
          await loadRoutes();
        } catch (e) {
          message.error(errMsg(e, '删除失败'));
        }
      },
    });
  };
  // 源列表装载走 useListResource 单源（告警路由 loadRoutes 仍独立：双面各自刷新）。
  // 2026-10-04 收敛。
  const { rows: items, loading, refetch: load } = useListResource<WebhookSourceView>(
    async () => (await listWebhookSources()).items ?? [],
    '事件源列表加载失败',
  );
  const [editor, setEditor] = useState<{ open: boolean; editing: WebhookSourceView | null }>({ open: false, editing: null });
  // 团队候选（路由挂团）：抽屉开着才拉（useTeamInfos 单源，消五处逐字拷贝）
  // 团队候选（路由挂团）：抽屉开着或路由编辑态开着才拉（useTeamInfos 单源，消五处逐字拷贝）
  const teamOptions = toTeamOptions(useTeamInfos(editor.open || routeEdit !== null));
  const [events, setEvents] = useState<{ open: boolean; source: string }>({ open: false, source: '' });

  useEffect(() => {
    void loadRoutes();
  }, [loadRoutes]);

  const openCreate = () => setEditor({ open: true, editing: null });
  const openEdit = (s: WebhookSourceView) => setEditor({ open: true, editing: s });

  const resetSecret = async (s: WebhookSourceView) => {
    try {
      const r = await resetWebhookSecret(s.name);
      secretModal(modal, {
        title: '密钥已重置（旧密钥立即失效）', name: r.name, secret: r.secret,
        signatureRequired: !!s.signature_required,
      });
    } catch (e) {
      message.error(errMsg(e, '重置失败'));
    }
  };

  const openEvents = (s: WebhookSourceView) => setEvents({ open: true, source: s.name });

  const del = async (name: string) => {
    try {
      await deleteWebhookSource(name);
      message.success('已删除');
      await load();
    } catch (e) {
      message.error(errMsg(e, '删除失败'));
    }
  };

  const toggleEnabled = async (s: WebhookSourceView, next: boolean) => {
    try {
      await updateWebhookSource(s.name, {
        entry: s.entry, expert_slug: s.expert_slug ?? '', host: s.host ?? '', cluster: s.cluster ?? '',
        filters: s.filters ?? '', template: s.template ?? '',
        signature_required: s.signature_required, rate_per_min: s.rate_per_min, enabled: next,
        sink: s.sink, team_id: s.team_id, // IDL 全键形状：整对象语义，原值透传防意外清空
      });
      message.success(next ? `已启用 ${s.name}` : `已停用 ${s.name}（送达不动作）`);
      await load();
    } catch (e) {
      message.error(errMsg(e, '启停失败'));
    }
  };

  const menuOf = (s: WebhookSourceView) => ({
    items: [
      { key: 'edit', label: '编辑' },
      { key: 'events', label: '触发记录' },
      { key: 'reset', label: '重置密钥', danger: true },
      { key: 'delete', label: '删除', danger: true },
    ],
    onClick: ({ key }: { key: string }) => {
      if (key === 'edit') openEdit(s);
      else if (key === 'events') openEvents(s);
      else if (key === 'reset') {
        modal.confirm({
          title: `重置 ${s.name} 的接入密钥？`,
          content: '旧密钥立即失效，调用方需同步换新。',
          okText: '重置',
          onOk: () => resetSecret(s),
        });
      } else if (key === 'delete') {
        modal.confirm({
          title: `删除事件源 ${s.name}？`,
          content: '触发留痕保留可溯源。',
          okText: '删除',
          okButtonProps: { danger: true },
          onOk: () => del(s.name),
        });
      }
    },
  });

  return (
    <div className="page">
      {/* 页头 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: 12 }}>
        <div>
          <Typography.Title level={3} style={{ margin: 0 }}>
            事件源
          </Typography.Title>
          <Typography.Text type="secondary">
            外部系统 POST /api/v1/hooks/&lt;源名&gt; 触发诊断会话；鉴权 Bearer 密钥或 HMAC 签名
          </Typography.Text>
        </div>
        <Space size={8}>
          <Button icon={<ReloadOutlined />} onClick={() => void load()} title="刷新列表" />
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建事件源
          </Button>
        </Space>
      </div>

      {/* 告警路由（批次一百一十二 DB 化）：命中路由的 team_id 决定告警产出会话归属 */}
      <Card size="small" style={{ maxWidth: 860, marginBottom: 12 }} title="告警路由（labels 匹配 → 链 / 团队）"
        extra={
          <Space size={4}>
            <Select
              size="small" style={{ width: 150 }} allowClear
              placeholder="新建：挂团队（可空=全局）"
              value={routeTeamDraft}
              onChange={setRouteTeamDraft}
              options={teamOptions}
            />
            <Button size="small" icon={<PlusOutlined />} onClick={() => void addRoute()}
              disabled={!isAdmin && !routeTeamDraft}
              title={!isAdmin && !routeTeamDraft ? '成员建路由须挂本队' : '新建路由（severity/labels 后续在行内补）'}
            >新建路由</Button>
          </Space>
        }
      >
        {routes.length === 0 ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            暂无路由：告警走 severity 缺省映射（产出全局会话）。conf chain_routes 已一次性 seed 入此表，此后以本页为单源。
          </Typography.Text>
        ) : (
          <div style={{ display: 'grid', gap: 6 }}>
            {routes.map((r) => (
              <div key={r.id} style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                <Switch size="small" checked={r.enabled} onChange={(next) => void toggleRoute(r, next)} />
                <code style={{ fontSize: 12 }}>#{r.id}</code>
                {r.name && <span style={{ fontSize: 12 }}>{r.name}</span>}
                {r.severity && <Tag style={{ marginRight: 0 }}>{r.severity}</Tag>}
                {r.source && <Tag style={{ marginRight: 0 }}>{r.source}</Tag>}
                {r.labels && <code style={{ fontSize: 11 }}>{r.labels}</code>}
                <span style={{ fontSize: 12 }}>→</span>
                {r.chain ? <Tag color="blue" style={{ marginRight: 0 }}>{r.chain}</Tag> : <Tag style={{ marginRight: 0 }}>默认映射</Tag>}
                {r.team_id ? <Tag color="geekblue" style={{ marginRight: 0 }}>团队 {r.team_id}</Tag> : <Tag style={{ marginRight: 0 }}>全局</Tag>}
                {r.origin === 'conf' && <Tooltip title="conf seed 行（控制台此后单源）"><Tag style={{ marginRight: 0 }}>conf</Tag></Tooltip>}
                {/* 编辑入口的可见面须与后端写权一致（批次五百五十六 E 审查实弹）：
                    后端 EntryTeamWriteAllowed = admin 恒真 / 成员仅限**本队**路由
                    （rowTeam 空=全局行**仅 admin** 可改）⇒ 非 admin 点全局路由的
                    「编辑」必吃 403。
                    读面 TeamRowVisible("") 恒真 ⇒ 全局路由对成员**可见** ⇒ 光靠
                    「列表里没有」挡不住，必须按写权收窄入口（同页「新建路由」按钮
                    同款：disabled + title 说明原因）。
                    成员能看到的**非空** team_id 路由必然挂本队（列表已按本队过滤）
                    ⇒ 不必再判归属。 */}
                <Button size="small" type="text" icon={<EditOutlined />}
                  onClick={() => openRouteEdit(r)}
                  disabled={!isAdmin && !r.team_id}
                  title={!isAdmin && !r.team_id ? '全局路由仅管理员可改' : '编辑路由'}
                >编辑</Button>
                <Button size="small" type="text" danger icon={<DeleteOutlined />}
                  onClick={() => void removeRoute(r)}
                  title="删除路由"
                />
              </div>
            ))}
          </div>
        )}
      </Card>

      {/* 告警路由编辑（批次五百五十六 E）：后端 update 端点是**整对象语义**（req 全字段
          整体覆盖）⇒ 表单必须回填全字段、保存必须提交全字段；少一个字段即被空值覆盖
          （team_id 漏传=路由被改回全局，enabled 漏传=路由被停用）。 */}
      <Modal
        title={routeEdit ? `编辑路由 #${routeEdit.id}` : '编辑路由'}
        open={routeEdit !== null}
        onCancel={() => setRouteEdit(null)}
        onOk={() => void saveRouteEdit()}
        okText="保存"
        // ⚠️ antd Button 对**恰好两个汉字**的文案会插入空格（「保 存」）⇒ 可访问名被打散，
        // 按 name 定位不到。两字文案须显式关掉自动插空格（autoInsertSpace=false）。
        okButtonProps={{ autoInsertSpace: false }}
        cancelText="取消"
        forceRender
        width={520}
      >
        <Form form={routeForm} layout="vertical">
          <Form.Item name="name" label="名称">
            <Input placeholder="如 磁盘告警" />
          </Form.Item>
          <Form.Item name="severity" label="严重档（空=任意档）">
            <Input placeholder="critical / warning / info" />
          </Form.Item>
          <Form.Item name="source" label="来源（空=任意源）">
            <Input placeholder="如 node_exporter" />
          </Form.Item>
          <Form.Item name="labels" label="labels（JSON map 全键值命中）">
            <Input placeholder='如 {"disk":"high"}' />
          </Form.Item>
          <Form.Item name="chain" label="链（空=纯挂团路由）">
            <Input placeholder="如 ops" />
          </Form.Item>
          <Form.Item name="team_id" label="团队（空=全局）">
            <Select allowClear options={teamOptions} disabled={!isAdmin} placeholder="空=全局" />
          </Form.Item>
          <Form.Item name="enabled" label="启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      {items.length === 0 && !loading ? (
        /* 空态=三步接入向导 */
        <Card style={{ maxWidth: 860, marginTop: 8 }} styles={{ body: { padding: '20px 24px' } }}>
          <Typography.Text strong>把外部告警接进扁鹊，三步：</Typography.Text>
          <ol style={{ margin: '12px 0', paddingLeft: 20, display: 'grid', gap: 6 }}>
            <li>
              点右上「<b>新建事件源</b>」——起名、选入口（incident/query/patrol/chain），保存后立即复制一次性展示的接入密钥。
            </li>
            <li>
              外部系统（监控/告警/CI）向 <code>POST /api/v1/hooks/&lt;源名&gt;</code> 发 JSON，头带 <code>Authorization: Bearer &lt;secret&gt;</code>；命中过滤条件即建诊断会话。
            </li>
            <li>
              回到本页点「<b>触发记录</b>」核对送达与建会话结果，会话号可直达诊断详情。
            </li>
          </ol>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>curl 示例（源名以 prod-alerts 为例）：</Typography.Text>
            <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyCurl(message, curlLive('prod-alerts'))}>
              复制
            </Button>
          </div>
          <pre style={{ margin: 0, padding: '10px 12px', background: 'rgba(0,0,0,0.06)', borderRadius: 8, fontSize: 12, overflowX: 'auto', userSelect: 'all' }}>
            {curlLive('prod-alerts')}
          </pre>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
            提示：载荷字段可在「会话输入模板」里引用（<code>{'{{path}}'}</code>），过滤条件全部命中才触发；不命中=送达留痕但不动作。
          </Typography.Text>
        </Card>
      ) : (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
          {items.map((s) => {
            const nFilters = filtersCountOf(s);
            const target = s.cluster ? `集群 ${s.cluster}` : s.host || '按事件识别';
            const meta = [
              `目标 ${target}`,
              s.rate_per_min > 0 ? `限频 ${s.rate_per_min}/分` : '不限频',
              nFilters > 0 ? `${nFilters} 条过滤` : '无过滤',
              s.expert_slug ? `绑定 ${s.expert_slug}` : '自动路由',
              `更新 ${fmtDateTime(s.updated_at, '—')}`,
            ].join(' · ');
            return (
              <Card key={s.name} size="small" styles={{ body: { padding: '14px 16px' } }}>
                <div style={{ display: 'flex', gap: 12 }}>
                  <Tile name={s.name} />
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                      <Space size={6} style={{ minWidth: 0 }}>
                        <code>{s.name}</code>
                        <Tag style={{ marginRight: 0 }}>{s.entry}</Tag>
                        {s.team_id ? (
                          <Tooltip title="团队源：本队成员可管理，事件产出的会话归属该团队">
                            <Tag color="geekblue" style={{ marginRight: 0 }}>团队 {s.team_id}</Tag>
                          </Tooltip>
                        ) : (
                          <Tag style={{ marginRight: 0 }}>全局</Tag>
                        )}
                        {s.signature_required && <Tag color="purple" style={{ marginRight: 0 }}>HMAC 签名</Tag>}
                        {!s.enabled && <Tag color="warning" style={{ marginRight: 0 }}>停用</Tag>}
                      </Space>
                      <Space size={4}>
                        <Switch size="small" checked={s.enabled} onChange={(next) => void toggleEnabled(s, next)} />
                        <Dropdown menu={menuOf(s)}>
                          <Button size="small" icon={<EllipsisOutlined />} />
                        </Dropdown>
                      </Space>
                    </div>
                    {/* 接入端点：常驻卡面 + 一键复制 */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginTop: 8, minWidth: 0 }}>
                      <code style={{ fontSize: 12, padding: '2px 8px', background: 'rgba(0,0,0,0.06)', borderRadius: 5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        POST {endpointOf(s.name)}
                      </code>
                      <Button type="text" size="small" icon={<CopyOutlined />} onClick={() => copyEndpoint(message, s.name)} title="复制完整接入 URL" />
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 6 }}>
                      {meta}
                    </Typography.Text>
                  </div>
                </div>
              </Card>
            );
          })}
        </div>
      )}

      {/* 编辑/新建抽屉 */}
      <WebhookSourceDrawer
        open={editor.open}
        editing={editor.editing}
        onClose={() => setEditor({ open: false, editing: null })}
        onSaved={load}
      />

      {/* 触发留痕抽屉 */}
      <WebhookEventsDrawer
        open={events.open}
        source={events.source}
        onClose={() => setEvents({ open: false, source: '' })}
        canReload={items.some((x) => x.name === events.source)}
      />
    </div>
  );
}

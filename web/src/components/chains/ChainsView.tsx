// 链模板页（spec 2026-09-18-chain-v2-workflow §9）：自定义诊断链管理——列表（启停/运行/
// 编辑/删除）+ YAML 编辑抽屉（保存期校验清单回显）+ 触发弹窗。一期不做画布：DSL 即 YAML。
// 语义提醒：链可派发不可路由——触发只有手动 run / automation entry=chain / 告警 labels.chain。
import { App as AntApp, Alert, Button, Drawer, Form, Input, Popconfirm, Space, Spin, Switch, Table, Tag, Typography } from 'antd';
import { CaretRightOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as chainsApi from '../../api/chains';
import type { ChainTemplateView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { BianqueEmpty } from '../shared/BianqueEmpty';

const SPEC_TEMPLATE = `slug: workflow/custom/my-chain
name: 我的诊断链
description: 示例：内存分析 → 低置信转人工闸门
steps:
  - agent: specialists/memory-analysis
    instruction: "针对 {{input}} 做内存分析"
  - type: condition
    when: {field: confidence, op: eq, value: low}
    then:
      - type: approval
        prompt: "自动分析置信度不足，是否继续深度诊断？"
  - type: notify
    message: "诊断链完成：{{summary}}"
`;

export function ChainsView() {
  const { message } = AntApp.useApp();
  const [rows, setRows] = useState<ChainTemplateView[]>([]);
  const [loading, setLoading] = useState(false);
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<ChainTemplateView | null>(null);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<{ slug: string; name: string; description: string; spec_yaml: string }>();
  const [runFor, setRunFor] = useState<ChainTemplateView | null>(null);
  const [runInput, setRunInput] = useState('');
  const selectSession = useSessionStore((s) => s.selectSession);

  const fetchList = () => {
    setLoading(true);
    void chainsApi
      .listChains()
      .then((r) => setRows(r.chains ?? []))
      .catch(() => message.error('链模板清单加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchList();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const openCreate = () => {
    setEditing(null);
    form.setFieldsValue({ slug: '', name: '', description: '', spec_yaml: SPEC_TEMPLATE });
    setFormOpen(true);
  };

  const openEdit = (t: ChainTemplateView) => {
    setEditing(t);
    form.setFieldsValue({ slug: t.slug, name: t.name, description: t.description, spec_yaml: t.spec_yaml });
    setFormOpen(true);
  };

  const save = async (): Promise<void> => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      if (editing) {
        await chainsApi.updateChain(editing.id, {
          name: values.name,
          description: values.description,
          spec_yaml: values.spec_yaml,
        });
        message.success('链模板已更新');
      } else {
        await chainsApi.createChain({
          slug: values.slug,
          name: values.name,
          description: values.description,
          spec_yaml: values.spec_yaml,
        });
        message.success('链模板已创建（默认停用，启用后可触发）');
      }
      setFormOpen(false);
      fetchList();
    } catch (e) {
      // 校验失败 400 清单原样回显（逐条问题定位到 steps[i]）
      message.error(e instanceof Error ? e.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const toggle = async (t: ChainTemplateView, enabled: boolean): Promise<void> => {
    try {
      await chainsApi.setChainEnabled(t.id, enabled);
      message.success(enabled ? `已启用（引擎视图已并入）` : '已停用（引擎视图已摘除）');
      fetchList();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '启停失败');
      fetchList();
    }
  };

  const remove = async (t: ChainTemplateView): Promise<void> => {
    try {
      await chainsApi.deleteChain(t.id);
      message.success('已删除');
      fetchList();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '删除失败（启用中或被定时任务绑定时不可删）');
    }
  };

  const run = async (): Promise<void> => {
    if (!runFor || !runInput.trim()) {
      message.warning('请输入触发输入');
      return;
    }
    try {
      const r = await chainsApi.runChain(runFor.id, runInput);
      message.success('已触发，正在打开会话时间线');
      setRunFor(null);
      setRunInput('');
      void selectSession(r.session_id);
    } catch (e) {
      message.error(e instanceof Error ? e.message : '触发失败');
    }
  };

  return (
    <div style={{ padding: 16, overflowY: 'auto', flex: 1 }}>
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Space>
          <Button icon={<ReloadOutlined />} onClick={fetchList}>
            刷新
          </Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建链模板
          </Button>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            自定义诊断链：可派发不可路由；触发 = 手动运行 / 定时任务 entry=chain / 告警 labels.chain
          </Typography.Text>
        </Space>
        <Alert
          type="info"
          showIcon
          message="节点五类：agent（专家）/ tool（只读 MCP 工具）/ condition（确定性分支）/ approval（人工闸门）/ notify（通知）"
          style={{ padding: '4px 12px' }}
        />
        <Table<ChainTemplateView>
          rowKey="id"
          size="small"
          loading={loading}
          locale={{ emptyText: <Spin tip="加载中" /> }}
          dataSource={rows}
          pagination={false}
          columns={[
            {
              title: '启停',
              width: 70,
              render: (_, t) => (
                <Switch size="small" checked={t.enabled} onChange={(v) => void toggle(t, v)} />
              ),
            },
            {
              title: '链',
              render: (_, t) => (
                <Space direction="vertical" size={0}>
                  <b>{t.name}</b>
                  <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                    {t.slug}
                  </Typography.Text>
                  {t.description && (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {t.description}
                    </Typography.Text>
                  )}
                </Space>
              ),
            },
            { title: '节点', width: 70, render: (_, t) => <Tag>{t.node_count}</Tag> },
            { title: '创建人', width: 110, dataIndex: 'created_by' },
            {
              title: '操作',
              width: 250,
              render: (_, t) => (
                <Space size={4}>
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    icon={<CaretRightOutlined />}
                    disabled={!t.enabled}
                    onClick={() => setRunFor(t)}
                  >
                    运行
                  </Button>
                  <Button size="small" onClick={() => openEdit(t)}>
                    编辑
                  </Button>
                  <Popconfirm title="确认删除该链模板？" onConfirm={() => void remove(t)}>
                    <Button size="small" danger>
                      删除
                    </Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
        {rows.length === 0 && !loading && (
          <div style={{ display: 'grid', placeItems: 'center', padding: 24 }}>
            <BianqueEmpty />
          </div>
        )}
      </Space>

      <Drawer
        title={editing ? `编辑链模板：${editing.slug}` : '新建链模板'}
        width={640}
        open={formOpen}
        destroyOnClose
        extra={
          <Space>
            <Button onClick={() => setFormOpen(false)}>取消</Button>
            <Button type="primary" loading={saving} onClick={() => void save()}>
              保存
            </Button>
          </Space>
        }
        onClose={() => setFormOpen(false)}
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="slug"
            label="slug"
            rules={editing ? [] : [{ required: true, pattern: /^workflow\/custom\/[a-z0-9-]+$/, message: '须匹配 workflow/custom/[a-z0-9-]+' }]}
            extra={editing ? 'slug 不可变（定时任务/告警按 slug 寻址）' : '全局唯一；与包声明链同名会被拒绝'}
          >
            <Input disabled={!!editing} placeholder="workflow/custom/disk-triage" />
          </Form.Item>
          <Form.Item name="name" label="名称">
            <Input placeholder="磁盘告警分诊链" />
          </Form.Item>
          <Form.Item name="description" label="描述">
            <Input placeholder="告警进来自动分诊，低置信才人工介入" />
          </Form.Item>
          <Form.Item
            name="spec_yaml"
            label="链定义（YAML）"
            rules={[{ required: true, message: '链定义必填' }]}
            extra="步骤专家须已注册；condition 分支深度一层；扁平节点总数 ≤ 12；保存期服务端全量校验"
          >
            <Input.TextArea rows={18} style={{ fontFamily: 'monospace', fontSize: 12 }} />
          </Form.Item>
        </Form>
      </Drawer>

      <Drawer
        title={`运行链：${runFor?.slug ?? ''}`}
        width={480}
        open={!!runFor}
        destroyOnClose
        onClose={() => setRunFor(null)}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            以 entry=chain 创建会话（与报障同一治理链：P0 红线/审计门/审批闸门全程生效）。
          </Typography.Text>
          <Input.TextArea
            rows={5}
            value={runInput}
            onChange={(e) => setRunInput(e.target.value)}
            placeholder="触发输入，如：检查 /data 分盘 IO 异常"
          />
          <Button type="primary" block onClick={() => void run()}>
            触发
          </Button>
        </Space>
      </Drawer>
    </div>
  );
}

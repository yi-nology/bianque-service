// 凭证管理页（凭证平面，spec 2026-09-11 §11）：实例卡片（掩码视图/启停/测试/删除）
// + 按类型 schema 动态表单 + 审计轨迹。
// 语义提醒：凭证在 MCP server 进程启动时装载（staging-at-boot），修改需重启生效。
import { App as AntApp, Alert, Button, Card, Empty, Modal, Segmented, Space, Spin, Switch, Table, Tabs, Tag, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as credApi from '../../api/credentials';
import type { AuditItemView, CredentialTypeView, CredentialView } from '../../types/api';

// 配置中心分组标签（集成平面：凭据/连接/服务）。
const CATEGORY_LABEL: Record<string, string> = {
  credential: '凭据',
  connection: '连接',
  service: '服务',
};
import { MaturityTag } from '../shared/MaturityTag';
import { CredentialFormModal } from './CredentialFormModal';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';

export function CredentialsView() {
  const { message, modal } = AntApp.useApp();
  const [rows, setRows] = useState<CredentialView[]>([]);
  const [types, setTypes] = useState<CredentialTypeView[]>([]);
  const [audit, setAudit] = useState<AuditItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  // 表单会话：选择类型（新建第一步）或编辑目标
  const [pickOpen, setPickOpen] = useState(false);
  const [formType, setFormType] = useState<CredentialTypeView | null>(null);
  const [editing, setEditing] = useState<CredentialView | undefined>(undefined);
  // 配置中心分组筛选（凭据/连接/服务；全部=不过滤）
  const [catFilter, setCatFilter] = useState<string>('all');

  const categoryOf = (r: CredentialView) => types.find((t) => t.name === r.type)?.category ?? 'connection';
  const visibleRows = catFilter === 'all' ? rows : rows.filter((r) => categoryOf(r) === catFilter);

  const fetchList = () => {
    setLoading(true);
    void Promise.all([credApi.listCredentials(), credApi.listCredentialTypes()])
      .then(([r, t]) => {
        setRows(r.credentials ?? []);
        setTypes(t.types ?? []);
      })
      .catch(() => message.error('凭证清单加载失败'))
      .finally(() => setLoading(false));
  };

  const fetchAudit = () => {
    void credApi
      .listAudit('credential_', 50)
      .then((r) => setAudit(r.items ?? []))
      .catch(() => message.error('审计轨迹加载失败'));
  };

  useEffect(() => {
    fetchList();
    fetchAudit();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const typeOf = (name: string) => types.find((t) => t.name === name);

  const submitForm = (values: { name: string; fields: Record<string, string>; labels: string[]; scope: string; team_id: string }) => {
    if (!formType) return;
    setSubmitting(true);
    const done = () => {
      setSubmitting(false);
      setFormType(null);
      setEditing(undefined);
      fetchList();
      fetchAudit();
    };
    const req = editing
      ? credApi.updateCredential(editing.name, values.fields, values.labels, values.scope, values.team_id)
      : credApi.createCredential({ name: values.name, type: formType.name, fields: values.fields, labels: values.labels, scope: values.scope, team_id: values.team_id });
    void req
      .then(() => {
        message.success(editing ? `已更新 ${values.name}` : `已创建 ${values.name}`);
        done();
      })
      .catch((e) => {
        setSubmitting(false);
        message.error(errMsg(e, '保存失败'));
      });
  };

  const toggle = (r: CredentialView, enabled: boolean) => {
    const apply = () =>
      void credApi
        .setCredentialEnabled(r.name, enabled)
        .then(() => {
          message.success(enabled ? `已启用 ${r.name}` : `已禁用 ${r.name}（重启 MCP server 后生效）`);
          fetchList();
          fetchAudit();
        })
        .catch((e) => message.error(errMsg(e, '操作失败')));
    const staged = r.staged_servers ?? [];
    confirmOnDisable(modal, enabled, {
      title: `禁用凭证「${r.name}」？`,
      content: staged.length > 0 ? `当前已装载于 ${staged.join('、')}；禁用后下次启动不再装载。` : '禁用后下次启动不再装载。',
      okText: '禁用',
    }, apply);
  };

  const runTest = (r: CredentialView) => {
    void credApi
      .testCredential(r.name)
      .then((res) => {
        if (!res.supported) message.info('该类型暂不支持自动测试');
        else if (res.skipped) message.info('该实例不适用此测试（如 mode=local）');
        else if (res.ok) message.success(`连通正常（${res.latency_ms}ms）`);
        else message.warning(`未连通：${res.reason ?? '未知原因'}`);
        fetchList();
        fetchAudit();
      })
      .catch((e) => message.error(errMsg(e, '测试失败')));
  };

  const remove = (r: CredentialView) => {
    const staged = r.staged_servers ?? [];
    modal.confirm({
      title: `删除凭证「${r.name}」？`,
      content:
        staged.length > 0
          ? `注意：当前已装载于 ${staged.join('、')}（运行中进程不受影响，重启后失效）。此操作不可恢复。`
          : '此操作不可恢复（密文随之销毁）。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () =>
        void credApi
          .deleteCredential(r.name)
          .then(() => {
            message.success(`已删除 ${r.name}`);
            fetchList();
            fetchAudit();
          })
          .catch((e) => message.error(errMsg(e, '删除失败'))),
    });
  };

  const openEdit = (r: CredentialView) => {
    const t = typeOf(r.type);
    if (!t) {
      message.error('凭证类型未注册');
      return;
    }
    setFormType(t);
    setEditing(r);
  };

  const auditColumns = [
    { title: '时间', dataIndex: 'created_at', width: 180, render: (v: string) => fmtDateTime(v) },
    { title: '事件', dataIndex: 'type', width: 170, render: (v: string) => <Tag>{v}</Tag> },
    { title: '详情', dataIndex: 'payload', ellipsis: true, render: (v: string) => <Typography.Text style={{ fontSize: 12 }}>{v}</Typography.Text> },
  ];

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="配置中心（集成平面）：凭据/连接/服务类集成配置，密文字段加密存储（AES-256-GCM）、任何接口不回传明文；装载发生在 MCP server 启动时（ssh 类可用「resync」免重启），修改后需重启生效。SSH 实例名须与目标机别名一致。"
        />
        <Space>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            disabled={types.length === 0}
            onClick={() => setPickOpen(true)}
          >
            新建凭证
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => { fetchList(); fetchAudit(); }}>
            刷新
          </Button>
          <Segmented
            value={catFilter}
            onChange={(v) => setCatFilter(v as string)}
            options={[
              { label: `全部 ${rows.length}`, value: 'all' },
              { label: '凭据', value: 'credential' },
              { label: '连接', value: 'connection' },
              { label: '服务', value: 'service' },
            ]}
          />
        </Space>
        <Spin spinning={loading}>
          <Tabs
            items={[
              {
                key: 'instances',
                label: `实例（${visibleRows.length}${catFilter === 'all' ? '' : ' / ' + rows.length}）`,
                children: (
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(360px, 1fr))', gap: 8 }}>
                    {visibleRows.map((r) => {
                      const t = typeOf(r.type);
                      const staged = r.staged_servers ?? [];
                       return (
                        // 标题只留名称+类型：分类/成熟度标签下行放——头行右侧还有开关+三按钮，
                        // 全挤一行会被 antd 标题 nowrap 拦腰截断（stable 只剩 stabl，实弹在案）
                        <Card
                          key={r.name}
                          size="small"
                          title={
                            <Space size={6}>
                              <b>{r.name}</b>
                              <Tag color="blue">{r.type}</Tag>
                            </Space>
                          }
                          extra={
                            <Space size={4}>
                              <Switch size="small" checked={r.enabled} onChange={(v) => toggle(r, v)} />
                              {t?.testable && (
                                <Button size="small" type="link" onClick={() => runTest(r)}>
                                  测试
                                </Button>
                              )}
                              <Button size="small" type="link" onClick={() => openEdit(r)}>
                                编辑
                              </Button>
                              <Button size="small" type="link" danger onClick={() => remove(r)}>
                                删除
                              </Button>
                            </Space>
                          }
                        >
                          <Space direction="vertical" size={2} style={{ width: '100%' }}>
                            {Object.entries(r.masked).map(([k, v]) => (
                              <Typography.Text key={k} style={{ fontSize: 12 }} type="secondary">
                                {k}: <Typography.Text code>{v}</Typography.Text>
                              </Typography.Text>
                            ))}
                            <Space size={6} wrap>
                              <Tag>{CATEGORY_LABEL[categoryOf(r)] ?? categoryOf(r)}</Tag>
                              {t && <MaturityTag maturity={t.maturity} />}
                              <TestTag ok={r.last_test_ok} has={r.has_last_test} reason={r.last_test_reason} />
                              {staged.length > 0 && <Tag color="green">已装载: {staged.join('、')}</Tag>}
                              {(r.used_by_packs ?? []).map((pk) => (
                                <Tag key={pk} color="purple" title="该包 requires_credentials 引用此凭证类型">
                                  包引用: {pk}
                                </Tag>
                              ))}
                              {(r.labels ?? []).map((l) => (
                                <Tag key={l}>{l}</Tag>
                              ))}
                            </Space>
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                              更新于 {fmtDateTime(r.updated_at)}
                            </Typography.Text>
                          </Space>
                        </Card>
                      );
                    })}
                    {rows.length === 0 && !loading && <BianqueCredEmpty />}
                  </div>
                ),
              },
              {
                key: 'audit',
                label: '审计轨迹',
                children: (
                  <Table<AuditItemView>
                    size="small"
                    rowKey="id"
                    columns={auditColumns}
                    dataSource={audit}
                    pagination={{ pageSize: 10 }}
                  />
                ),
              },
            ]}
          />
        </Spin>
      </Space>

      <Modal
        title="选择凭证类型"
        open={pickOpen}
        footer={null}
        onCancel={() => setPickOpen(false)}
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          {types.map((t) => (
            <Card
              key={t.name}
              size="small"
              hoverable
              onClick={() => {
                setPickOpen(false);
                setFormType(t);
                setEditing(undefined);
              }}
              title={
                <Space size={6}>
                  <b>{t.title}</b>
                  <Tag color="blue">{t.name}</Tag>
                  <MaturityTag maturity={t.maturity} />
                </Space>
              }
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                字段：{t.fields.map((f) => f.title).join('、')}
                {t.testable ? '；支持连通性测试' : ''}
              </Typography.Text>
            </Card>
          ))}
        </Space>
      </Modal>

      {formType && (
        <CredentialFormModal
          open
          type={formType}
          initial={editing}
          refOptions={rows.filter((r) => r.enabled)}
          submitting={submitting}
          onOk={submitForm}
          onCancel={() => {
            setFormType(null);
            setEditing(undefined);
          }}
        />
      )}
    </div>
  );
}

function TestTag({ ok, has, reason }: { ok?: boolean; has?: boolean; reason?: string }) {
  if (!has) return <Tag>未测试</Tag>;
  if (reason && reason.includes('前置字段未填')) return <Tag title={reason}>不适用</Tag>;
  return (
    <Tag color={ok ? 'green' : 'red'} title={reason}>
      {ok ? '连通正常' : '未连通'}
    </Tag>
  );
}

function BianqueCredEmpty() {
  return (
    <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 48 }}>
      <Empty description="还没有凭证——先在上方新建一条 SSH 凭证接入目标机" />
    </div>
  );
}

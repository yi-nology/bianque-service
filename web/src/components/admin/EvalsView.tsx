// 评测页（admin-only，批次九十七 G5）：案例集导入（TSV 粘贴）→ 跑批 → 运行矩阵
// （逐案状态/路由/成本）→ 两运行对比。数据面 /api/v1/evals；真实 LLM 额度面（admin）。
import { App as AntApp, Button, Form, Input, Modal, Space, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { BASE, get, post } from '../../api/client';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';

interface EvalSet {
  id: number;
  name: string;
  case_count: number;
  created_by: string;
  created_at: string;
}

interface EvalRun {
  id: number;
  set_id: number;
  set_name: string;
  status: string;
  total: number;
  done: number;
  route_hits: number;
  note: string;
  created_at: string;
  updated_at: string;
}

interface EvalCase {
  case_id: string;
  entry: string;
  host: string;
  session_id: string;
  status: string;
  route_hit: boolean;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  error: string;
}

const statusTag = (s: string) => (
  <Tag color={s === 'succeeded' ? 'green' : s === 'running' ? 'blue' : s === 'failed' ? 'red' : 'default'}>{s}</Tag>
);

export function EvalsView() {
  const { message } = AntApp.useApp();
  const [sets, setSets] = useState<EvalSet[]>([]);
  const [runs, setRuns] = useState<EvalRun[]>([]);
  const [loading, setLoading] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [importForm] = Form.useForm<{ name: string; tsv: string; team_id?: string }>();
  const [detail, setDetail] = useState<{ run: EvalRun; cases: EvalCase[] } | null>(null);
  const [cmp, setCmp] = useState<{ a: number; b: number } | null>(null);
  const [cmpBody, setCmpBody] = useState<string>('');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [s, r] = await Promise.all([get(`${BASE}/evals/sets`), get(`${BASE}/evals/runs`)]);
      setSets((s as { items: EvalSet[] }).items ?? []);
      setRuns((r as { items: EvalRun[] }).items ?? []);
    } catch (e) {
      message.error(errMsg(e, '评测面加载失败'));
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
  }, [load]);

  const refreshRunning = useCallback(() => {
    if (runs.some((r) => r.status === 'running')) void load();
  }, [runs, load]);

  useEffect(() => {
    const t = setInterval(refreshRunning, 3000);
    return () => clearInterval(t);
  }, [refreshRunning]);

  const doImport = async () => {
    const v = await importForm.validateFields();
    try {
      await post(`${BASE}/evals/sets`, { name: v.name.trim(), tsv: v.tsv, team_id: v.team_id || undefined });
      message.success('案例集已导入');
      setImportOpen(false);
      importForm.resetFields();
      await load();
    } catch (e) {
      message.error(errMsg(e, '导入失败'));
    }
  };

  const startRun = async (set: EvalSet) => {
    try {
      await post(`${BASE}/evals/runs`, { set_id: set.id, note: '' });
      message.success('运行已发起（真实 LLM 额度面，逐案回放）');
      await load();
    } catch (e) {
      message.error(errMsg(e, '发起失败'));
    }
  };

  const openDetail = async (run: EvalRun) => {
    try {
      const d = await get(`${BASE}/evals/runs/${run.id}`);
      setDetail(d as unknown as { run: EvalRun; cases: EvalCase[] });
    } catch (e) {
      message.error(errMsg(e, '详情加载失败'));
    }
  };

  const compare = async (a: number, b: number) => {
    try {
      const [da, db_] = await Promise.all([
        get(`${BASE}/evals/runs/${a}`),
        get(`${BASE}/evals/runs/${b}`),
      ]);
      const A = (da as unknown as { run: EvalRun; cases: EvalCase[] });
      const B = (db_ as unknown as { run: EvalRun; cases: EvalCase[] });
      const sum = (cs: EvalCase[]) => ({
        cost: cs.reduce((s, c) => s + (c.cost_usd || 0), 0).toFixed(4),
        ptok: cs.reduce((s, c) => s + (c.prompt_tokens || 0), 0),
        ctok: cs.reduce((s, c) => s + (c.completion_tokens || 0), 0),
        hits: cs.filter((c) => c.route_hit).length,
      });
      const sa = sum(A.cases ?? []);
      const sb = sum(B.cases ?? []);
      setCmp({ a, b });
      setCmpBody(
        `路由命中 ${sa.hits} vs ${sb.hits}｜cost $${sa.cost} vs $${sb.cost}｜tokens ${sa.ptok}+${sa.ctok} vs ${sb.ptok}+${sb.ctok}`,
      );
    } catch (e) {
      message.error(errMsg(e, '对比失败'));
    }
  };

  const runColumns: ColumnsType<EvalRun> = [
    { title: '运行', dataIndex: 'id', width: 70 },
    { title: '案例集', dataIndex: 'set_name', width: 140 },
    { title: '状态', dataIndex: 'status', width: 100, render: statusTag },
    { title: '进度', width: 90, render: (_, r) => `${r.done}/${r.total}` },
    { title: '路由命中', dataIndex: 'route_hits', width: 90 },
    { title: '备注', dataIndex: 'note', ellipsis: true },
    { title: '更新', dataIndex: 'updated_at', width: 150, render: (t: string) => fmtDateTime(t) },
    {
      title: '操作',
      width: 190,
      render: (_, r) => (
        <Space size={4}>
          <Button size="small" onClick={() => void openDetail(r)}>
            逐案
          </Button>
          {cmp && cmp.a !== r.id && cmp.b !== r.id && (
            <Button size="small" onClick={() => void compare(cmp.a, r.id)}>
              与 #{cmp.a} 对比
            </Button>
          )}
          {!cmp && (
            <Button size="small" onClick={() => setCmp({ a: r.id, b: 0 })}>
              对比基准
            </Button>
          )}
        </Space>
      ),
    },
  ];

  const caseColumns: ColumnsType<EvalCase> = [
    { title: '案例', dataIndex: 'case_id', width: 130 },
    { title: 'entry', dataIndex: 'entry', width: 80 },
    { title: '会话状态', dataIndex: 'status', width: 100, render: statusTag },
    { title: '路由', dataIndex: 'route_hit', width: 80, render: (h: boolean) => (h ? <Tag color="green">命中</Tag> : <Tag>未中</Tag>) },
    { title: 'tokens(P/C)', width: 120, render: (_, c) => `${c.prompt_tokens}/${c.completion_tokens}` },
    { title: 'LLM 次数', dataIndex: 'llm_calls', width: 90 },
    { title: 'cost', dataIndex: 'cost_usd', width: 90, render: (v: number) => `$${(v || 0).toFixed(4)}` },
    { title: '备注', dataIndex: 'error', ellipsis: true },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={() => setImportOpen(true)}>
          导入案例集（TSV）
        </Button>
        <Button onClick={() => void load()}>刷新</Button>
        {cmp && <Tag closable onClose={() => setCmp(null)}>对比基准 #{cmp.a}</Tag>}
        {cmpBody && <Tag color="blue">{cmpBody}</Tag>}
      </Space>
      <Table<EvalSet>
        rowKey="id"
        size="small"
        style={{ marginBottom: 20 }}
        footer={() => `共 ${sets.length} 个案例集`}
        dataSource={sets}
        pagination={false}
        columns={[
          { title: '名称', dataIndex: 'name' },
          { title: '案例数', dataIndex: 'case_count', width: 90 },
          { title: '创建者', dataIndex: 'created_by', width: 120 },
          { title: '创建时间', dataIndex: 'created_at', width: 150, render: (t: string) => fmtDateTime(t) },
          {
            title: '操作',
            width: 100,
            render: (_, r) => (
              <Button size="small" type="primary" onClick={() => void startRun(r)}>
                跑批
              </Button>
            ),
          },
        ]}
      />
      <Table<EvalRun>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={runs}
        pagination={false}
        columns={runColumns}
        onRow={(r) => ({ onClick: () => void openDetail(r), style: { cursor: 'pointer' } })}
      />
      <Modal
        title="导入案例集（TSV，与 eval-golden/cases.tsv 同构）"
        open={importOpen}
        onOk={() => void doImport()}
        onCancel={() => setImportOpen(false)}
        width={640}
        destroyOnClose
      >
        <Form form={importForm} layout="vertical">
          <Form.Item name="name" rules={[{ required: true, message: '请输入名称' }]}>
            <Input placeholder="案例集名称" />
          </Form.Item>
          <Form.Item name="team_id" label="所属团队" extra="留空=全局案例集（仅管理员）；挂团队后本队成员可见（批次一百一十六）">
            <Input placeholder="团队 slug（可空=全局）" />
          </Form.Item>
          <Form.Item
            name="tsv"
            rules={[{ required: true, message: '请粘贴 TSV' }]}
            extra="五列表（tab 分隔）：id / entry / host / input / hint；金标准 id 自动回填期望路由"
          >
            <Input.TextArea rows={10} placeholder={'id\tentry\thost\tinput\thint\ncpu-load\tincident\tlocalhost\t服务器负载…\tos-basics 负载'} />
          </Form.Item>
        </Form>
      </Modal>
      <Modal title={`运行 #${detail?.run.id ?? ''} 逐案`} open={detail != null} footer={null} onCancel={() => setDetail(null)} width={900}>
        {detail && (
          <Table<EvalCase> rowKey="case_id" size="small" dataSource={detail.cases} pagination={false} columns={caseColumns} />
        )}
      </Modal>
    </div>
  );
}

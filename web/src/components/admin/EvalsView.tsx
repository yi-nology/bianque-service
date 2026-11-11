// 评测页（admin-only，批次九十七 G5）：案例集导入（TSV 粘贴）→ 跑批 → 运行矩阵
// （逐案状态/路由/成本）→ 两运行对比。数据面 /api/v1/evals（域模块 api/evals.ts）；
// 真实 LLM 额度面（admin）。装载/轮询走 useListResource/usePolling 单源（2026-10-04
// 收敛：此前手写 load+setInterval 是全项目孤例，401 不静默会重复轰 toast）。
import { App as AntApp, Button, Form, Input, Modal, Space, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { errMsg } from '../../api/client';
import { cancelEvalRun, getEvalRun, importEvalSet, listEvalRuns, listEvalSets, startEvalRun } from '../../api/evals';
import type { CreateEvalSetReq, EvalRunDetail } from '../../api/evals';
import { useListResource } from '../../hooks/useListResource';
import { usePolling } from '../../hooks/usePolling';
import type { EvalCaseView, EvalRunView, EvalSetView } from '../../types/api';
import { fmtDateTime } from '../../utils/datetime';

const statusTag = (s: string) => (
  <Tag color={s === 'succeeded' ? 'green' : s === 'running' ? 'blue' : s === 'failed' ? 'red' : 'default'}>{s}</Tag>
);

export function EvalsView() {
  const { message, modal } = AntApp.useApp();
  const setsRes = useListResource<EvalSetView>(listEvalSets, '评测面加载失败');
  const runsRes = useListResource<EvalRunView>(listEvalRuns, '评测面加载失败');
  const sets = setsRes.rows;
  const runs = runsRes.rows;
  const [importOpen, setImportOpen] = useState(false);
  const [importForm] = Form.useForm<{ name: string; tsv: string; team_id?: string }>();
  const [detail, setDetail] = useState<EvalRunDetail | null>(null);
  const [cmp, setCmp] = useState<{ a: number; b: number } | null>(null);
  const [cmpBody, setCmpBody] = useState<string>('');

  // 有运行在跑才轮询（usePolling mount 即拍一拍：此刻 runs 尚空，自然空转）。
  usePolling(() => {
    if (runs.some((r) => r.status === 'running')) {
      setsRes.refetch();
      runsRes.refetch();
    }
  }, 3000);

  const refreshAll = () => {
    setsRes.refetch();
    runsRes.refetch();
  };

  const doImport = async () => {
    const v = await importForm.validateFields();
    try {
      // CreateEvalSetReq 全键形状：cases_json 空=仅按 TSV 五列导入（wire 缺省等价）。
      const body: CreateEvalSetReq = {
        name: v.name.trim(),
        tsv: v.tsv,
        cases_json: '',
        team_id: v.team_id || '',
      };
      await importEvalSet(body);
      message.success('案例集已导入');
      setImportOpen(false);
      importForm.resetFields();
      refreshAll();
    } catch (e) {
      message.error(errMsg(e, '导入失败'));
    }
  };

  const startRun = async (set: EvalSetView) => {
    try {
      await startEvalRun(set.id);
      message.success('运行已发起（真实 LLM 额度面，逐案回放）');
      runsRes.refetch();
    } catch (e) {
      message.error(errMsg(e, '发起失败'));
    }
  };

  // 停止在途运行（批次五百五十六 B）：后端语义=当前案例跑完即停，非立即中止，
  // 故确认框与成功文案都如实措辞，不写「立即终止/立刻中断」。
  const doStop = (run: EvalRunView) => {
    modal.confirm({
      title: '停止本次运行？',
      content: '停止后当前案例跑完即停，剩余案例不再执行。',
      onOk: async () => {
        try {
          await cancelEvalRun(run.id);
          message.success('已请求停止（当前案例跑完即停）');
          runsRes.refetch();
        } catch (e) {
          message.error(errMsg(e, '停止失败'));
        }
      },
    });
  };

  const openDetail = async (run: EvalRunView) => {
    try {
      setDetail(await getEvalRun(run.id));
    } catch (e) {
      message.error(errMsg(e, '详情加载失败'));
    }
  };

  const compare = async (a: number, b: number) => {
    try {
      const [da, db_] = await Promise.all([getEvalRun(a), getEvalRun(b)]);
      const sum = (cs: EvalCaseView[]) => ({
        cost: cs.reduce((s, c) => s + (c.cost_usd || 0), 0).toFixed(4),
        ptok: cs.reduce((s, c) => s + (c.prompt_tokens || 0), 0),
        ctok: cs.reduce((s, c) => s + (c.completion_tokens || 0), 0),
        hits: cs.filter((c) => c.route_hit).length,
      });
      const sa = sum(da.cases ?? []);
      const sb = sum(db_.cases ?? []);
      setCmp({ a, b });
      setCmpBody(
        `路由命中 ${sa.hits} vs ${sb.hits}｜cost $${sa.cost} vs $${sb.cost}｜tokens ${sa.ptok}+${sa.ctok} vs ${sb.ptok}+${sb.ctok}`,
      );
    } catch (e) {
      message.error(errMsg(e, '对比失败'));
    }
  };

  const runColumns: ColumnsType<EvalRunView> = [
    { title: '运行', dataIndex: 'id', width: 70 },
    { title: '案例集', dataIndex: 'set_name', width: 140 },
    { title: '状态', dataIndex: 'status', width: 100, render: statusTag },
    { title: '进度', width: 90, render: (_, r) => `${r.done}/${r.total}` },
    { title: '路由命中', dataIndex: 'route_hits', width: 90 },
    // 列宽契约（批次四百七十二）：弹性列必须有显式 width，否则窄容器里被压成 0 宽。
    { title: '备注', dataIndex: 'note', width: 240, ellipsis: true },
    { title: '更新', dataIndex: 'updated_at', width: 150, render: (t: string) => fmtDateTime(t) },
    {
      title: '操作',
      width: 240,
      render: (_, r) => (
        <Space size={4}>
          <Button size="small" onClick={() => void openDetail(r)}>
            逐案
          </Button>
          {r.status === 'running' && (
            // stopPropagation：表格行整体可点（打开逐案详情），停止按钮不该顺带打开详情。
            <Button
              size="small"
              onClick={(e) => {
                e.stopPropagation();
                doStop(r);
              }}
            >
              停止
            </Button>
          )}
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

  const caseColumns: ColumnsType<EvalCaseView> = [
    { title: '案例', dataIndex: 'case_id', width: 130 },
    { title: 'entry', dataIndex: 'entry', width: 80 },
    { title: '会话状态', dataIndex: 'status', width: 100, render: statusTag },
    { title: '路由', dataIndex: 'route_hit', width: 80, render: (h: boolean) => (h ? <Tag color="green">命中</Tag> : <Tag>未中</Tag>) },
    { title: 'tokens(P/C)', width: 120, render: (_, c) => `${c.prompt_tokens}/${c.completion_tokens}` },
    { title: 'LLM 次数', dataIndex: 'llm_calls', width: 90 },
    { title: 'cost', dataIndex: 'cost_usd', width: 90, render: (v: number) => `$${(v || 0).toFixed(4)}` },
    { title: '备注', dataIndex: 'error', width: 240, ellipsis: true },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={() => setImportOpen(true)}>
          导入案例集（TSV）
        </Button>
        <Button onClick={refreshAll}>刷新</Button>
        {cmp && <Tag closable onClose={() => setCmp(null)}>对比基准 #{cmp.a}</Tag>}
        {cmpBody && <Tag color="blue">{cmpBody}</Tag>}
      </Space>
      <Table<EvalSetView>
        rowKey="id"
        size="small"
        style={{ marginBottom: 20 }}
        scroll={{ x: 700 }}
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
      <Table<EvalRunView>
        scroll={{ x: 1000 }}
        rowKey="id"
        size="small"
        loading={runsRes.loading}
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
            extra="六列表（tab 分隔）：id / entry / host / input / hint / expect_routes；第 6 列可缺省=金标准 id 自动回填期望路由，显式声明用分号分隔路由 slug（如 specialists/memory-analysis）"
          >
            <Input.TextArea rows={10} placeholder={'id\tentry\thost\tinput\thint\ncpu-load\tincident\tlocalhost\t服务器负载…\tos-basics 负载'} />
          </Form.Item>
        </Form>
      </Modal>
      <Modal title={`运行 #${detail?.run.id ?? ''} 逐案`} open={detail != null} footer={null} onCancel={() => setDetail(null)} width={900}>
        {detail && (
          <Table<EvalCaseView> rowKey="case_id" size="small" dataSource={detail.cases} pagination={false} columns={caseColumns} />
        )}
      </Modal>
    </div>
  );
}

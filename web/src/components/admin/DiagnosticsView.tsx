// 一键诊断包页（批次四百四十七）：把「早就实现、但零曝光」的能力做成一个按钮。
//
// # 为什么值得做
//
// 台账 §1.5：诊断包（版本/配置摘要/表行数/迁移账本/审计链校验/健康/近期错误/
// 24h 会话统计）早就实现了，但 README/docs/控制台**三处零曝光** ⇒ 出故障时运维
// 只能手工拼 curl（要 admin token、要 trace_id、不知返回结构）。⇒ 支持成本最高的
// 时刻恰恰最需要它——这是「已实现但零曝光」里 ROI 最高的一条。
//
// # 界面形态
//
// ① **关键事实摘要**（人读）：版本/健康/存储方言/表行数/迁移账本/24h 会话——运维
//    第一眼要判断的是「平台还活着吗、跑的是哪版、数据面正常吗」，不是一坨 JSON。
// ② **一键复制全文**（给支持方）：排障要的是**原样**的包，不是人读摘要。
//
// ⚠️ 脱敏红线在**服务端**（internal/service/hostdiag/diag_svc.go）——本页面不
// 二次加工、不本地落盘（不进 localStorage、不下载文件）⇒ 敏感面留在服务端那道闸。
import { App as AntApp, Button, Card, Descriptions, Space, Spin, Tag, Typography } from 'antd';
import { useState } from 'react';
import { errMsg } from '../../api/client';
import { getDiagnosticsBundle } from '../../api/diagnostics';

type Bundle = Record<string, unknown>;

/** 近 24h 会话摘要的人话化（已知键位翻成「新建 1 · 成功 1」；未知结构回退原文）。 */
function sessionSummary(sessions: Record<string, unknown>): string {
  const known: [string, string][] = [
    ['created_24h', '新建'],
    ['succeeded_24h', '成功'],
    ['failed_24h', '失败'],
    ['running_24h', '运行'],
    ['cancelled_24h', '取消'],
  ];
  const parts = known
    .filter(([k]) => typeof sessions[k] === 'number')
    .map(([k, label]) => `${label} ${sessions[k]}`);
  if (parts.length === 0) {
    return Object.keys(sessions).length ? JSON.stringify(sessions) : '—';
  }
  return parts.join(' · ');
}

export function DiagnosticsView() {
  const { message } = AntApp.useApp();
  const [busy, setBusy] = useState(false);
  const [at, setAt] = useState('');
  const [bundle, setBundle] = useState<Bundle | null>(null);
  const [raw, setRaw] = useState('');

  const load = async () => {
    setBusy(true);
    try {
      const res = await getDiagnosticsBundle();
      const text = res.bundle ?? '{}';
      setRaw(text);
      setAt(res.generated_at ?? '');
      try {
        setBundle(JSON.parse(text) as Bundle);
      } catch {
        setBundle(null);
      }
    } catch (e) {
      message.error(errMsg(e, '诊断包生成失败'));
    } finally {
      setBusy(false);
    }
  };

  const copy = async () => {
    if (!raw) return;
    try {
      await navigator.clipboard.writeText(raw);
      message.success('诊断包已复制（可直接贴给支持方）');
    } catch {
      message.warning('剪贴板不可用，请用「下载」保存');
    }
  };

  const download = () => {
    if (!raw) return;
    const blob = new Blob([raw], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `bianque-diagnostics-${at ? at.replace(/[:.]/g, '-') : 'now'}.json`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const str = (v: unknown): string => (typeof v === 'string' ? v : JSON.stringify(v ?? ''));
  const obj = (v: unknown): Record<string, unknown> =>
    v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
  const storage = obj(bundle?.storage);
  const health = obj(bundle?.health);
  const sessions = obj(bundle?.sessions);
  // 入口准入（批次五百二十五，方案 §3.2）：只读台账，不重算。
  // ⚠️ 0 条有两种成因（没开闸 / 开了但没入站），而本段**不带 mode**（那是行为开关），
  // 故文案必须同时说出两种可能——把 0 说成「没有入站」是在替服务端编结论。
  const admission = obj(bundle?.admission);
  const admissionBuckets = Array.isArray(admission.buckets)
    ? (admission.buckets as Record<string, unknown>[])
    : [];
  const admissionTotal = typeof admission.total === 'number' ? admission.total : null;
  const admissionAccept = typeof admission.would_accept === 'number' ? admission.would_accept : null;
  const migrations = Array.isArray(bundle?.migrations) ? (bundle?.migrations as unknown[]) : [];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }} wrap>
        <Button type="primary" loading={busy} onClick={() => void load()}>
          生成诊断包
        </Button>
        <Button disabled={!raw} onClick={() => void copy()}>
          复制全文
        </Button>
        <Button disabled={!raw} onClick={download}>
          下载 JSON
        </Button>
        {at && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            生成于 {at}
          </Typography.Text>
        )}
      </Space>
      <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
        诊断包含版本、配置摘要、存储与表行数、迁移账本、审计链校验、健康状态与近 24h
        会话统计；服务端已按脱敏红线处理。出故障时复制全文给支持方即可，不必手工拼命令。
      </Typography.Paragraph>

      {busy && !bundle && (
        <Card>
          <Spin tip="正在汇总诊断信息…">
            <div style={{ height: 80 }} />
          </Spin>
        </Card>
      )}

      {bundle && (
        <Card size="small" title="关键事实">
          <Descriptions size="small" column={2} bordered>
            <Descriptions.Item label="版本">{str(bundle.version) || '—'}</Descriptions.Item>
            <Descriptions.Item label="健康">
              {health.db ? (
                <Tag color={String(health.db).startsWith('ok') ? 'green' : 'red'}>{str(health.db)}</Tag>
              ) : (
                '—'
              )}
            </Descriptions.Item>
            <Descriptions.Item label="存储方言">{str(storage.dialect) || '—'}</Descriptions.Item>
            <Descriptions.Item label="表行数">
              {Object.keys(obj(storage.tables)).length
                ? `${Object.keys(obj(storage.tables)).length} 张表`
                : '—'}
            </Descriptions.Item>
            <Descriptions.Item label="迁移账本">{migrations.length} 条</Descriptions.Item>
            <Descriptions.Item label="近 24h 会话">
              {/* ⚠️ **不要直接吐 JSON 串**（实测目视：{"cancelled_24h":0,...} 对运维是噪音）
                  ⇒ 已知键位翻成人话（新建/成功/失败/运行/取消），未知结构才回退原文。 */}
              {sessionSummary(sessions)}
            </Descriptions.Item>
          </Descriptions>
        </Card>
      )}

      {bundle && (
        <Card size="small" title="入口准入台账（近 24h）" style={{ marginTop: 12 }}>
          {typeof admission.error === 'string' ? (
            <Typography.Text type="danger">台账读取失败：{admission.error}</Typography.Text>
          ) : admissionTotal === null ? (
            <Typography.Text type="secondary">
              本诊断包没有准入段（旧版本服务端或未装该模块）。
            </Typography.Text>
          ) : (
            <>
              <Descriptions size="small" column={2} bordered>
                <Descriptions.Item label="判定条数">{admissionTotal}</Descriptions.Item>
                <Descriptions.Item label="判定为正">
                  {admissionAccept ?? '—'}
                  {admissionAccept !== null && admissionTotal > 0
                    ? `（${Math.round((admissionAccept / admissionTotal) * 100)}%）`
                    : ''}
                </Descriptions.Item>
              </Descriptions>
              {admissionTotal === 0 ? (
                <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 8 }}>
                  0 条台账有两种成因：准入闸没开，或开了但本期没有入站。本段不区分二者（档位
                  是行为开关，不混进判定账）。
                </Typography.Paragraph>
              ) : (
                <div style={{ marginTop: 8 }}>
                  {admissionBuckets.slice(0, 10).map((b, i) => (
                    <div key={i} style={{ fontSize: 12 }}>
                      <Tag>{str(b.scope) || '—'}</Tag>
                      <Tag color={str(b.disposition) === 'ignore' ? 'red' : 'green'}>
                        {str(b.disposition)}
                      </Tag>
                      <Typography.Text code>{str(b.reason_code)}</Typography.Text>
                      <Typography.Text type="secondary"> · {str(b.cell)}</Typography.Text>
                      <Typography.Text strong> ×{str(b.count)}</Typography.Text>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </Card>
      )}
    </div>
  );
}

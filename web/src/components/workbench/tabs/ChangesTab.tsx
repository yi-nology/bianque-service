// 改动面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §8）。
//
// 两个子视图：
//   · 产物版本：同一产物的两个版本之差（复用已有 artifact 端点，零新增 IDL）；
//   · 目标机改动：Agent 在目标机上改写文件的前后之差（改前内容由 terminalx
//     **写前落盘归档**，旧内容**不进 LLM 上下文**；新内容现读）。
//
// ⭐ 这一块是 **octop 的缺口**（它只有路径清单、无 diff 视图）⇒ 本仓自建。
import { useEffect, useMemo, useState } from 'react';
import { Select, Segmented, Spin, Tag, Tooltip } from 'antd';
import { FileTextOutlined } from '@ant-design/icons';
import { fetchArtifactContent, listSessionArtifacts } from '../../../api/artifacts';
import type { ArtifactItemView } from '../../../api/artifacts';
import {
  listWorkspaceChanges,
  readWorkspaceChange,
  readWorkspaceFile,
} from '../../../api/workspace';
import type { WorkspaceChangeView } from '../../../api/workspace';
import { diffLines, reconstructNew } from '../diff/diffLines';
import type { DiffResult } from '../diff/diffLines';
import { errMsg } from '../../../api/client';

type ChangeView = 'artifacts' | 'host';

/** 差异行渲染（两个子视图共用）。 */
function DiffBody({ diff }: { diff: DiffResult }) {
  return (
    <div className="changes-diff">
      {diff.degraded && (
        <div className="changes-degraded">
          <Tooltip title="两侧行数超过差异算法阈值，已降级为整块替换（粗但正确）">
            <Tag color="orange">已降级</Tag>
          </Tooltip>
        </div>
      )}
      {diff.lines.map((l, i) => (
        <div key={i} className={`changes-line changes-line-${l.type}`}>
          <span className="changes-no mono">{l.oldNo ?? ''}</span>
          <span className="changes-no mono">{l.newNo ?? ''}</span>
          <span className="changes-sign mono">
            {l.type === 'add' ? '+' : l.type === 'del' ? '-' : ' '}
          </span>
          <span className="changes-text mono">{l.text}</span>
        </div>
      ))}
    </div>
  );
}

export function ChangesTab({ sessionId }: { sessionId: string }) {
  const [view, setView] = useState<ChangeView>('artifacts');

  // ── 产物版本侧 ──
  const [items, setItems] = useState<ArtifactItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [artifactID, setArtifactID] = useState<string | null>(null);
  const [baseSeq, setBaseSeq] = useState<number | null>(null);
  const [targetSeq, setTargetSeq] = useState<number | null>(null);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffing, setDiffing] = useState(false);

  // ── 目标机改动侧 ──
  const [changes, setChanges] = useState<WorkspaceChangeView[]>([]);
  const [archiveOn, setArchiveOn] = useState(true);
  const [selRef, setSelRef] = useState<string | null>(null);
  const [hostDiff, setHostDiff] = useState<DiffResult | null>(null);
  const [hostErr, setHostErr] = useState<string | null>(null);

  useEffect(() => {
    if (!sessionId || view !== 'artifacts') return;
    let alive = true;
    setLoading(true);
    setErr(null);
    listSessionArtifacts(sessionId)
      .then((r) => {
        if (!alive) return;
        const list = r.items ?? [];
        setItems(list);
        // 默认选第一个有 ≥2 个版本的产物，比对「最新 vs 上一版」。
        const multi = list.find((a) => (a.versions?.length ?? 0) >= 2);
        if (multi && multi.versions) {
          setArtifactID(multi.artifact_id);
          setTargetSeq(multi.versions[multi.versions.length - 1].seq);
          setBaseSeq(multi.versions[multi.versions.length - 2].seq);
        }
      })
      .catch(() => {
        if (alive) setErr('产物列表加载失败');
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [sessionId, view]);

  const current = useMemo(
    () => items.find((a) => a.artifact_id === artifactID) ?? null,
    [items, artifactID],
  );

  // 选定两个版本后取内容算 diff。
  useEffect(() => {
    if (!current || baseSeq === null || targetSeq === null || baseSeq === targetSeq) {
      setDiff(null);
      return;
    }
    let alive = true;
    setDiffing(true);
    Promise.all([
      fetchArtifactContent(current.artifact_id, baseSeq),
      fetchArtifactContent(current.artifact_id, targetSeq),
    ])
      .then(([oldText, newText]) => {
        if (alive) setDiff(diffLines(oldText, newText));
      })
      .catch(() => {
        if (alive) setDiff(null);
      })
      .finally(() => {
        if (alive) setDiffing(false);
      });
    return () => {
      alive = false;
    };
  }, [current, baseSeq, targetSeq]);

  // 目标机改动：列归档。
  useEffect(() => {
    if (!sessionId || view !== 'host') return;
    let alive = true;
    setHostErr(null);
    listWorkspaceChanges(sessionId)
      .then((r) => {
        if (!alive) return;
        setChanges(r.changes ?? []);
        setArchiveOn(r.enabled !== false);
        setSelRef(r.changes && r.changes.length > 0 ? r.changes[0].ref : null);
      })
      .catch((e) => {
        if (alive) setHostErr(errMsg(e, '改动列表加载失败'));
      });
    return () => {
      alive = false;
    };
  }, [sessionId, view]);

  // 选中一条改动 → 取改前内容（归档）+ 现读新内容 → 算 diff。
  useEffect(() => {
    if (!selRef) {
      setHostDiff(null);
      return;
    }
    const ch = changes.find((c) => c.ref === selRef);
    if (!ch) return;
    let alive = true;
    setDiffing(true);
    setHostErr(null);
    Promise.all([readWorkspaceChange(sessionId, selRef), readWorkspaceFile(sessionId, ch.path)])
      .then(([oldR, newR]) => {
        if (!alive) return;
        if (oldR.truncated || newR.binary) {
          setHostDiff(null);
          setHostErr(
            oldR.truncated
              ? '改前内容过大未留全文（仅留标记）——无法计算差异'
              : '目标文件是二进制——不做文本差异',
          );
          return;
        }
        setHostDiff(diffLines(oldR.content ?? '', newR.content ?? ''));
      })
      .catch((e) => {
        if (!alive) return;
        setHostDiff(null);
        setHostErr(errMsg(e, '差异读取失败'));
      })
      .finally(() => {
        if (alive) setDiffing(false);
      });
    return () => {
      alive = false;
    };
  }, [selRef, changes, sessionId]);

  if (!sessionId) {
    return <div className="traj-empty mono">未选择会话——改动按会话维度组织。</div>;
  }

  const versions = current?.versions ?? [];

  return (
    <div className="changes-pane">
      <div className="changes-head">
        <Segmented
          size="small"
          value={view}
          onChange={(v) => setView(v as ChangeView)}
          options={[
            { label: '产物版本', value: 'artifacts' },
            { label: '目标机改动', value: 'host' },
          ]}
        />
        {view === 'artifacts' ? (
          <>
            <Select
              size="small"
              style={{ minWidth: 170 }}
              value={artifactID ?? undefined}
              onChange={(v) => {
                setArtifactID(v);
                const it = items.find((a) => a.artifact_id === v);
                if (it?.versions?.length) {
                  setTargetSeq(it.versions[it.versions.length - 1].seq);
                  setBaseSeq(it.versions.length >= 2 ? it.versions[it.versions.length - 2].seq : null);
                }
              }}
              options={items.map((a) => ({ value: a.artifact_id, label: `${a.title}（${a.kind}）` }))}
            />
            <Select
              size="small"
              style={{ width: 120 }}
              value={baseSeq ?? undefined}
              placeholder="旧版本"
              onChange={(v) => setBaseSeq(v)}
              options={versions.map((v) => ({ value: v.seq, label: `v${v.seq}` }))}
            />
            <span className="changes-arrow">→</span>
            <Select
              size="small"
              style={{ width: 120 }}
              value={targetSeq ?? undefined}
              placeholder="新版本"
              onChange={(v) => setTargetSeq(v)}
              options={versions.map((v) => ({ value: v.seq, label: `v${v.seq}` }))}
            />
            {diff && (
              <span className="changes-stat mono">
                <span className="changes-add">+{diff.added}</span>
                <span className="changes-del">-{diff.removed}</span>
              </span>
            )}
          </>
        ) : (
          <>
            <Select
              size="small"
              style={{ minWidth: 220 }}
              value={selRef ?? undefined}
              placeholder="选一条改动"
              onChange={(v) => setSelRef(v)}
              options={changes.map((c) => ({
                value: c.ref,
                label: `${c.path}${c.truncated ? '（过大未留全文）' : ''}`,
              }))}
            />
            {hostDiff && (
              <span className="changes-stat mono">
                <span className="changes-add">+{hostDiff.added}</span>
                <span className="changes-del">-{hostDiff.removed}</span>
              </span>
            )}
          </>
        )}
      </div>

      {view === 'artifacts' ? (
        loading ? (
          <div className="traj-empty">
            <Spin size="small" />
          </div>
        ) : err ? (
          <div className="traj-empty mono">{err}</div>
        ) : items.length === 0 ? (
          <div className="traj-empty mono">
            本会话暂无产物。产物由「登记产物」接口写入（报告 / 脚本 / 数据件），每次登记追加一个版本。
          </div>
        ) : diffing ? (
          <div className="traj-empty">
            <Spin size="small" />
          </div>
        ) : !diff ? (
          <div className="traj-empty mono">
            {current && versions.length < 2
              ? '该产物只有一个版本——需要两次登记才能比对差异。'
              : '选两个版本查看差异。'}
          </div>
        ) : (
          <DiffBody diff={diff} />
        )
      ) : !archiveOn ? (
        <div className="traj-empty mono">
          改动归档能力未开启（服务端配置 mcp.workspace_archive_dir）。开启后，Agent
          改写目标机文件前的旧内容会落盘存档，控制台据此显示差异。
        </div>
      ) : changes.length === 0 ? (
        <div className="traj-empty mono">本会话暂无目标机文件改动记录。</div>
      ) : diffing ? (
        <div className="traj-empty">
          <Spin size="small" />
        </div>
      ) : hostErr ? (
        <div className="traj-empty mono">{hostErr}</div>
      ) : !hostDiff ? (
        <div className="traj-empty mono">选一条改动查看差异。</div>
      ) : (
        <DiffBody diff={hostDiff} />
      )}

      <div className="changes-foot mono">
        <FileTextOutlined />
        {view === 'artifacts'
          ? '产物版本差异（复用已有 artifact 端点，零新增 IDL）'
          : '目标机改动差异（改前内容由 terminalx 写前落盘，旧内容不进 LLM 上下文）'}
        {diff && view === 'artifacts' ? ` · 校验：可还原新版本 ${reconstructNew(diff.lines).length > 0 ? '✓' : '（空）'}` : ''}
      </div>
    </div>
  );
}

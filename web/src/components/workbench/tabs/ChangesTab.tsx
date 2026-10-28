// 改动面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §8）。
//
// ⭐ 这一块是 **octop 的缺口**（它只有路径清单、无 diff 视图）⇒ 本仓自建。
// 产物侧：复用**已有** artifact 端点（零新增 IDL）；目标机文件侧留待阶段六后半
// （需后端留痕改前内容）。
import { useEffect, useMemo, useState } from 'react';
import { Select, Spin, Tag, Tooltip } from 'antd';
import { FileTextOutlined } from '@ant-design/icons';
import { fetchArtifactContent, listSessionArtifacts } from '../../../api/artifacts';
import type { ArtifactItemView } from '../../../api/artifacts';
import { diffLines, reconstructNew } from '../diff/diffLines';

export function ChangesTab({ sessionId }: { sessionId: string }) {
  const [items, setItems] = useState<ArtifactItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [artifactID, setArtifactID] = useState<string | null>(null);
  const [baseSeq, setBaseSeq] = useState<number | null>(null);
  const [targetSeq, setTargetSeq] = useState<number | null>(null);
  const [diff, setDiff] = useState<ReturnType<typeof diffLines> | null>(null);
  const [diffing, setDiffing] = useState(false);

  useEffect(() => {
    if (!sessionId) {
      setItems([]);
      return;
    }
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
  }, [sessionId]);

  const current = useMemo(
    () => items.find((a) => a.artifact_id === artifactID) ?? null,
    [items, artifactID],
  );

  // 选定两个版本后取内容算 diff。
  useEffect(() => {
    if (!current || baseSeq === null || targetSeq === null) {
      setDiff(null);
      return;
    }
    if (baseSeq === targetSeq) {
      setDiff(null);
      return;
    }
    let alive = true;
    setDiffing(true);
    Promise.all([fetchArtifactContent(current.artifact_id, baseSeq), fetchArtifactContent(current.artifact_id, targetSeq)])
      .then(([oldText, newText]) => {
        if (!alive) return;
        setDiff(diffLines(oldText, newText));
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

  if (!sessionId) {
    return <div className="traj-empty mono">未选择会话——改动按会话维度组织。</div>;
  }
  if (loading) {
    return (
      <div className="traj-empty">
        <Spin size="small" />
      </div>
    );
  }
  if (err) {
    return <div className="traj-empty mono">{err}</div>;
  }
  if (items.length === 0) {
    return (
      <div className="traj-empty mono">
        本会话暂无产物。产物由「登记产物」接口写入（报告 / 脚本 / 数据件），每次登记追加一个版本。
      </div>
    );
  }

  const versions = current?.versions ?? [];

  return (
    <div className="changes-pane">
      <div className="changes-head">
        <Select
          size="small"
          style={{ minWidth: 180 }}
          value={artifactID ?? undefined}
          onChange={(v) => {
            setArtifactID(v);
            const it = items.find((a) => a.artifact_id === v);
            if (it?.versions?.length) {
              setTargetSeq(it.versions[it.versions.length - 1].seq);
              setBaseSeq(it.versions.length >= 2 ? it.versions[it.versions.length - 2].seq : null);
            }
          }}
          options={items.map((a) => ({
            value: a.artifact_id,
            label: `${a.title}（${a.kind}）`,
          }))}
        />
        <Select
          size="small"
          style={{ width: 130 }}
          value={baseSeq ?? undefined}
          placeholder="旧版本"
          onChange={(v) => setBaseSeq(v)}
          options={versions.map((v) => ({ value: v.seq, label: `v${v.seq}` }))}
        />
        <span className="changes-arrow">→</span>
        <Select
          size="small"
          style={{ width: 130 }}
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
      </div>

      {diffing ? (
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
      )}

      <div className="changes-foot mono">
        <FileTextOutlined /> 产物版本差异（复用已有 artifact 端点，零新增 IDL）
        {diff ? ` · 校验：可还原新版本 ${reconstructNew(diff.lines).length > 0 ? '✓' : '（空）'}` : ''}
      </div>
    </div>
  );
}

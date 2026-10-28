// 工作区面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）。
//
// 两个子视图（用户拍板「远端树 + 产物区两个子视图」）：
//   · 产物区：**已实现**（复用已有 artifact 端点，零新增 IDL）；
//   · 远端文件树：阶段五实现（走 terminalx file_manager + 复用 securityx 的
//     ParseLSLong）——当前是占位，**明确写明未实现**，不假装可用。
import { useEffect, useState } from 'react';
import { Segmented, Spin, Tag } from 'antd';
import { FolderOpenOutlined, FileTextOutlined } from '@ant-design/icons';
import { listSessionArtifacts } from '../../../api/artifacts';
import type { ArtifactItemView } from '../../../api/artifacts';

type WorkspaceView = 'artifacts' | 'remote';

export function WorkspaceTab({ sessionId }: { sessionId: string }) {
  const [view, setView] = useState<WorkspaceView>('artifacts');
  const [items, setItems] = useState<ArtifactItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (!sessionId || view !== 'artifacts') return;
    let alive = true;
    setLoading(true);
    listSessionArtifacts(sessionId)
      .then((r) => {
        if (alive) setItems(r.items ?? []);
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

  return (
    <div className="ws-pane">
      <div className="ws-head">
        <Segmented
          size="small"
          value={view}
          onChange={(v) => setView(v as WorkspaceView)}
          options={[
            { label: '产物区', value: 'artifacts' },
            { label: '远端文件树', value: 'remote' },
          ]}
        />
      </div>
      {view === 'artifacts' ? (
        loading ? (
          <div className="traj-empty">
            <Spin size="small" />
          </div>
        ) : err ? (
          <div className="traj-empty mono">{err}</div>
        ) : items.length === 0 ? (
          <div className="traj-empty mono">本会话暂无产物。</div>
        ) : (
          <div className="ws-artifacts">
            {items.map((a) => (
              <div key={a.artifact_id} className="ws-artifact">
                <FileTextOutlined />
                <span className="ws-artifact-title">{a.title}</span>
                <Tag>{a.kind}</Tag>
                <span className="mono ws-artifact-meta">
                  {a.versions?.length ?? 0} 版本 · 最新 v{a.latest_seq}
                </span>
              </div>
            ))}
          </div>
        )
      ) : (
        <div className="traj-empty">
          <FolderOpenOutlined style={{ fontSize: 26, color: 'var(--fn-text-quaternary)' }} />
          <div className="workbench-empty-title">远端文件树</div>
          <div className="workbench-empty-detail">
            阶段五实现：走 terminalx 的 file_manager（read/list），解析复用 securityx 的
            ParseLSLong；后端新增端点须先登记 IDL。
          </div>
          <div className="workbench-empty-stage">阶段：五（施工中）</div>
        </div>
      )}
    </div>
  );
}

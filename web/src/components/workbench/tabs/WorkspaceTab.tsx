// 工作区面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）。
//
// 两个子视图（用户拍板「远端树 + 产物区两个子视图」）：
//   · 远端文件树：目标主机的目录树（懒加载）+ 文件内容预览（只读）；
//   · 产物区：会话产物 artifact 列表（复用已有 artifact 端点，零新增 IDL）。
import { useCallback, useState } from 'react';
import { Segmented, Spin, Tag, Tooltip } from 'antd';
import { FileTextOutlined, FolderOpenOutlined } from '@ant-design/icons';
import { listSessionArtifacts } from '../../../api/artifacts';
import type { ArtifactItemView } from '../../../api/artifacts';
import { readWorkspaceFile } from '../../../api/workspace';
import type { WorkspaceEntry } from '../../../api/workspace';
import { RemoteFileTree } from '../workspace/RemoteFileTree';

type WorkspaceView = 'remote' | 'artifacts';

export function WorkspaceTab({ sessionId }: { sessionId: string }) {
  const [view, setView] = useState<WorkspaceView>('remote');
  const [items, setItems] = useState<ArtifactItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  // 远端文件预览状态。
  const [preview, setPreview] = useState<{
    entry: WorkspaceEntry;
    content: string;
    truncated: boolean;
    binary: boolean;
    mime: string;
  } | null>(null);
  const [previewing, setPreviewing] = useState(false);

  const loadArtifacts = useCallback(() => {
    if (!sessionId) return;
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
  }, [sessionId]);

  const openFile = useCallback(
    (entry: WorkspaceEntry) => {
      setPreviewing(true);
      readWorkspaceFile(sessionId, entry.path)
        .then((r) => {
          setPreview({
            entry,
            content: r.content ?? '',
            truncated: r.truncated,
            binary: r.binary,
            mime: r.mime,
          });
        })
        .catch(() => setPreview(null))
        .finally(() => setPreviewing(false));
    },
    [sessionId],
  );

  return (
    <div className="ws-pane">
      <div className="ws-head">
        <Segmented
          size="small"
          value={view}
          onChange={(v) => {
            const nv = v as WorkspaceView;
            setView(nv);
            if (nv === 'artifacts' && items.length === 0) loadArtifacts();
          }}
          options={[
            { label: '远端文件树', value: 'remote' },
            { label: '产物区', value: 'artifacts' },
          ]}
        />
        {view === 'remote' && sessionId ? (
          <span className="ws-head-hint mono">目标主机 · 只读</span>
        ) : null}
      </div>

      {view === 'remote' ? (
        <div className="ws-remote">
          <div className="ws-remote-tree">
            <RemoteFileTree sessionId={sessionId} onOpenFile={openFile} />
          </div>
          <div className="ws-remote-preview">
            {previewing ? (
              <div className="traj-empty">
                <Spin size="small" />
              </div>
            ) : !preview ? (
              <div className="traj-empty mono">选一个文件查看内容。</div>
            ) : (
              <>
                <div className="ws-preview-head">
                  <FolderOpenOutlined />
                  <span className="ws-preview-path mono">{preview.entry.path}</span>
                  {preview.truncated ? (
                    <Tooltip title="内容超过读取上限，已截断">
                      <Tag color="orange">已截断</Tag>
                    </Tooltip>
                  ) : null}
                  {preview.binary ? <Tag color="orange">二进制</Tag> : null}
                  <span className="ws-preview-meta mono">
                    {preview.entry.mode} {preview.entry.owner}:{preview.entry.group} ·{' '}
                    {preview.entry.modified_at}
                  </span>
                </div>
                <pre className="ws-preview-body mono">
                  {preview.binary ? '（二进制内容不展示）' : preview.content}
                </pre>
              </>
            )}
          </div>
        </div>
      ) : loading ? (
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
      )}
    </div>
  );
}

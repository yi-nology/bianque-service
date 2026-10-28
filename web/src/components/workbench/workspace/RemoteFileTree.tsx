// 远端文件树（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7.1）。
//
// ⭐ 懒加载：后端只提供**单层列目录**（`ls -la`），前端按需展开⇒组装成树
// （与 octop 同款：后端保持简单，树的组装在前端）。
// ⭐ 路径安全在服务端（ShellQuote + 主机归属）；前端**不拼 shell 片段**。
import { useCallback, useEffect, useState } from 'react';
import { Spin, Tooltip } from 'antd';
import {
  FileOutlined,
  FolderOpenOutlined,
  FolderOutlined,
  LinkOutlined,
} from '@ant-design/icons';
import { listWorkspaceFiles } from '../../../api/workspace';
import type { WorkspaceEntry } from '../../../api/workspace';
import { errMsg } from '../../../api/client';

interface TreeNode {
  key: string;
  entry: WorkspaceEntry;
  children?: TreeNode[];
  loaded: boolean;
  loading: boolean;
}

function nodeKey(entry: WorkspaceEntry): string {
  return `${entry.type}:${entry.path}`;
}

export interface RemoteFileTreeProps {
  sessionId: string;
  /** 选中文件（回传路径 + 条目）。 */
  onOpenFile?: (entry: WorkspaceEntry) => void;
}

export function RemoteFileTree({ sessionId, onOpenFile }: RemoteFileTreeProps) {
  const [roots, setRoots] = useState<TreeNode[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [selected, setSelected] = useState<string | null>(null);

  const load = useCallback(
    (path: string): Promise<WorkspaceEntry[]> =>
      listWorkspaceFiles(sessionId, path)
        .then((r) => r.entries ?? [])
        .catch((e) => {
          setErr(errMsg(e, '目录加载失败'));
          return [];
        }),
    [sessionId],
  );

  // 首屏：根目录。
  useEffect(() => {
    if (!sessionId) {
      setRoots([]);
      return;
    }
    let alive = true;
    setLoading(true);
    setErr(null);
    load('/')
      .then((entries) => {
        if (!alive) return;
        setRoots(
          entries.map((e) => ({
            key: nodeKey(e),
            entry: e,
            loaded: false,
            loading: false,
          })),
        );
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [load, sessionId]);

  // 展开一个目录：按需拉单层。
  const toggle = useCallback(
    (node: TreeNode) => {
      const next = new Set(expanded);
      if (next.has(node.key)) {
        next.delete(node.key);
        setExpanded(next);
        return;
      }
      next.add(node.key);
      setExpanded(next);
      if (node.loaded || node.entry.type !== 'dir') return;
      // 标记加载中（就地改树，避免整体重拉）。
      setRoots((prev) => markLoading(prev, node.key, true));
      load(node.entry.path)
        .then((entries) => {
          setRoots((prev) =>
            attachChildren(prev, node.key, entries),
          );
        })
        .finally(() => {
          setRoots((prev) => markLoading(prev, node.key, false));
        });
    },
    [expanded, load],
  );

  const openFile = useCallback(
    (entry: WorkspaceEntry) => {
      setSelected(entry.path);
      onOpenFile?.(entry);
    },
    [onOpenFile],
  );

  if (!sessionId) {
    return <div className="traj-empty mono">未选择会话。</div>;
  }
  if (loading) {
    return (
      <div className="traj-empty">
        <Spin size="small" />
      </div>
    );
  }
  if (err && roots.length === 0) {
    return <div className="traj-empty mono">{err}</div>;
  }
  if (roots.length === 0) {
    return <div className="traj-empty mono">目标主机目录为空或不可读。</div>;
  }

  return (
    <div className="ws-tree">
      {renderNodes(roots, expanded, selected, toggle, openFile)}
    </div>
  );
}

/** 就地把某节点标成加载中。 */
function markLoading(nodes: TreeNode[], key: string, loading: boolean): TreeNode[] {
  return nodes.map((n) => {
    if (n.key === key) return { ...n, loading };
    if (n.children) return { ...n, children: markLoading(n.children, key, loading) };
    return n;
  });
}

/** 就地给某节点挂上子节点。 */
function attachChildren(nodes: TreeNode[], key: string, entries: WorkspaceEntry[]): TreeNode[] {
  return nodes.map((n) => {
    if (n.key === key) {
      return {
        ...n,
        loaded: true,
        loading: false,
        children: entries.map((e) => ({
          key: nodeKey(e),
          entry: e,
          loaded: false,
          loading: false,
        })),
      };
    }
    if (n.children) return { ...n, children: attachChildren(n.children, key, entries) };
    return n;
  });
}

function renderNodes(
  nodes: TreeNode[],
  expanded: Set<string>,
  selected: string | null,
  toggle: (n: TreeNode) => void,
  openFile: (e: WorkspaceEntry) => void,
): React.ReactNode {
  return nodes.map((n) => {
    const isDir = n.entry.type === 'dir';
    const isOpen = expanded.has(n.key);
    return (
      <div key={n.key}>
        <div
          className={`ws-tree-row${selected === n.entry.path ? ' is-selected' : ''}`}
          onClick={() => (isDir ? toggle(n) : openFile(n.entry))}
          role="button"
          tabIndex={0}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              if (isDir) toggle(n);
              else openFile(n.entry);
            }
          }}
        >
          {isDir ? (
            isOpen ? (
              <FolderOpenOutlined className="ws-tree-icon" />
            ) : (
              <FolderOutlined className="ws-tree-icon" />
            )
          ) : n.entry.type === 'link' ? (
            <LinkOutlined className="ws-tree-icon" />
          ) : (
            <FileOutlined className="ws-tree-icon" />
          )}
          <span className="ws-tree-name">{n.entry.name}</span>
          {n.loading ? <Spin size="small" /> : null}
          {!isDir && n.entry.size > 0 ? (
            <Tooltip title={`${n.entry.mode} ${n.entry.owner}:${n.entry.group} · ${n.entry.modified_at}`}>
              <span className="ws-tree-meta mono">{n.entry.size}B</span>
            </Tooltip>
          ) : null}
        </div>
        {isOpen && n.children && n.children.length > 0 ? (
          <div className="ws-tree-children">{renderNodes(n.children, expanded, selected, toggle, openFile)}</div>
        ) : null}
        {isOpen && n.loaded && n.children && n.children.length === 0 ? (
          <div className="ws-tree-children">
            <div className="ws-tree-empty mono">（空目录）</div>
          </div>
        ) : null}
      </div>
    );
  });
}

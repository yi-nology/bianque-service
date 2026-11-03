// 远端文件树（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7.1）。
//
// ⭐ 懒加载：后端只提供**单层列目录**（`ls -la`），前端按需展开⇒组装成树
// （与 octop 同款：后端保持简单，树的组装在前端）。
// ⭐ 路径安全在服务端（ShellQuote + 主机归属）；前端**不拼 shell 片段**。
import { useCallback, useEffect, useRef, useState } from 'react';
import { Spin, Tooltip } from 'antd';
import {
  FileOutlined,
  FolderOpenOutlined,
  FolderOutlined,
  LinkOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { listWorkspaceFiles } from '../../../api/workspace';
import type { WorkspaceEntry } from '../../../api/workspace';
import { errMsgUser } from '../../../api/client';
import { useSessionStore } from '../../../store/sessionStore';
import { isWorkspaceMutatingCall } from './workspaceEvents';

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
  // version 失效计数：Agent 改写文件后自增 ⇒ 树重载（补 octop 的手动刷新缺口）。
  const [version, setVersion] = useState(0);

  const load = useCallback(
    (path: string): Promise<WorkspaceEntry[]> =>
      listWorkspaceFiles(sessionId, path)
        .then((r) => r.entries ?? [])
        .catch((e) => {
          setErr(errMsgUser(e, '目录加载失败'));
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
  }, [load, sessionId, version]);

  // ⭐ 失效信号：Agent 改写目标机文件（tool_call 命中文件工具）⇒ 树重载。
  // 见 workspaceEvents.ts 的判据说明（不解析 args ⇒ 无截断漏判面）。
  const events = useSessionStore((s) => s.events);
  const seenToolCallID = useRef(0);
  useEffect(() => {
    for (const ev of events) {
      if (ev.type !== 'tool_call') continue;
      if (ev.id <= seenToolCallID.current) continue;
      seenToolCallID.current = ev.id;
      if (!isWorkspaceMutatingCall(ev)) continue;
      // 失效：清空已加载的子节点（标未加载）⇒ 展开时重新拉。
      setRoots((prev) => clearLoaded(prev));
      setVersion((v) => v + 1);
    }
  }, [events]);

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
    // 错误面可读性（批次四百七十）：此前是**裸文本**（`.traj-empty mono`）⇒ 服务端的
    // 英文黑话（"internal server error"）与正常空态（"目录为空或不可读"）**长得一样**
    // ⇒ 用户分不清「出错了」与「真的没文件」。⇒ 独立错误面（ErrorPanel 形态）：
    //    标题说清发生了什么 + 给出可行动建议。
    return (
      <div className="ws-tree-error">
        <div className="ws-tree-error-title">目标主机文件面不可用</div>
        <div className="ws-tree-error-detail">{err}</div>
        <div className="ws-tree-error-hint">
          该能力依赖目标主机工具通道（ask-ops / terminal-assistant）。请确认目标主机已纳管、
          且平台的 MCP 工具已启用；也可切到「产物区」查看本次会话的产物。
        </div>
        <button
          type="button"
          className="ws-tree-refresh ws-tree-error-retry"
          onClick={() => {
            setRoots((prev) => clearLoaded(prev));
            setVersion((v) => v + 1);
          }}
        >
          <ReloadOutlined /> 重试
        </button>
      </div>
    );
  }
  if (roots.length === 0) {
    return <div className="traj-empty mono">目标主机目录为空或不可读。</div>;
  }

  return (
    <div className="ws-tree-wrap">
      <div className="ws-tree-head">
        <span className="ws-tree-head-label mono">目标主机文件</span>
        <Tooltip title="重新列举目录">
          <button
            type="button"
            className="ws-tree-refresh"
            onClick={() => {
              setRoots((prev) => clearLoaded(prev));
              setVersion((v) => v + 1);
            }}
            aria-label="刷新目录"
          >
            <ReloadOutlined />
          </button>
        </Tooltip>
      </div>
      <div className="ws-tree">{renderNodes(roots, expanded, selected, toggle, openFile)}</div>
    </div>
  );
}

/** clearLoaded 把所有已加载的子节点标记为未加载（下次展开重新拉）。 */
function clearLoaded(nodes: TreeNode[]): TreeNode[] {
  return nodes.map((n) => ({
    ...n,
    loaded: false,
    loading: false,
    children: n.children ? clearLoaded(n.children) : undefined,
  }));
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

// useListResource 列表页「装载→渲染→错误 toast」骨架单源（批次三十一收敛 5 个 View 的
// fetchList 五连样板）：apiFn 返回行数组（调用方负责从响应提取字段），mount 自动拉取，
// refetch 供操作后刷新。错误经 errMsg 透出后端信息，回退 fallback 文案。
// 带参数的查询（ApprovalsView 按 tab 重拉）与多响应聚合（CredentialsView rows+types
// Promise.all）不适用此骨架，保留手写。
import { useEffect, useRef, useState } from 'react';
import { App } from 'antd';
import { errMsg, isAuthError } from '../api/client';

export function useListResource<T>(apiFn: () => Promise<T[]>, errorFallback: string) {
  const [rows, setRows] = useState<T[]>([]);
  const [loading, setLoading] = useState(false);
  const { message } = App.useApp();
  const latest = useRef({ apiFn, errorFallback, message });
  latest.current = { apiFn, errorFallback, message };
  const refetch = () => {
    setLoading(true);
    void latest.current
      .apiFn()
      .then(setRows)
      .catch((e) => {
        if (isAuthError(e)) return; // 未登录/过期：登录框已接管，轮询面不重复轰炸
        latest.current.message.error(errMsg(e, latest.current.errorFallback));
      })
      .finally(() => setLoading(false));
  };
  useEffect(() => {
    refetch();
  }, []);
  return { rows, loading, refetch };
}

// useAsyncResource 多响应聚合装载骨架（useListResource 的非列表泛化，2026-10-04）：
// apiFn 返回任意 T——多端点 Promise.all、角色分支聚合、条件附加拉取都由调用方在闭包
// 里组装；mount 自动拉取，refetch 供操作后刷新。错误口径与 useListResource 同一
// （isAuthError 静默 + errMsg 兜底 toast）。数据以单对象持有，消费侧 `data?.x ?? 初值` 解包。
export function useAsyncResource<T>(apiFn: () => Promise<T>, errorFallback: string) {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(false);
  const { message } = App.useApp();
  const latest = useRef({ apiFn, errorFallback, message });
  latest.current = { apiFn, errorFallback, message };
  const refetch = () => {
    setLoading(true);
    void latest.current
      .apiFn()
      .then(setData)
      .catch((e) => {
        if (isAuthError(e)) return; // 未登录/过期：登录框已接管
        latest.current.message.error(errMsg(e, latest.current.errorFallback));
      })
      .finally(() => setLoading(false));
  };
  useEffect(() => {
    refetch();
  }, []);
  return { data, loading, refetch };
}

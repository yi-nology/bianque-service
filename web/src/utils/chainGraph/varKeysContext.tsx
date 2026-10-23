// 图模型变量键表的 **React Context**（批次四百二十一）。
//
// ⭐ 为什么用 Context 而不是逐层传 prop：变量选择器（VarPicker）在属性面板里有
// 6 处调用点，逐处传 `varKeys` 会把「键表从哪来」的知识漏到每个调用点 ⇒
// 键表换了地方（后端导出 → 本地兜底）要改 6 处。
// ⇒ Context：编辑器顶层拉一次（loadVarKeys），下面自动消费。
//
// 拉取失败 ⇒ 用 FALLBACK_VAR_KEYS（保守键表）⇒ 编辑器**不会因为一个辅助接口
// 不可达就打不开**（兜底表刻意不给不确定的键）。
import { createContext, useContext, useEffect, useState } from 'react';
import type { ReactNode } from 'react';

import { EMPTY_VAR_KEYS, FALLBACK_VAR_KEYS, loadVarKeys } from './varKeys';
import type { GraphVarKeys } from './varKeys';

const VarKeysContext = createContext<GraphVarKeys>(EMPTY_VAR_KEYS);

/** 提供变量键表（编辑器顶层用一次）。 */
export function VarKeysProvider({ children }: { children: ReactNode }): JSX.Element {
  const [keys, setKeys] = useState<GraphVarKeys>(EMPTY_VAR_KEYS);
  useEffect(() => {
    let alive = true;
    void loadVarKeys()
      .then((k) => {
        if (alive) setKeys(k);
      })
      .catch(() => {
        if (alive) setKeys(FALLBACK_VAR_KEYS);
      });
    return () => {
      alive = false;
    };
  }, []);
  return <VarKeysContext.Provider value={keys}>{children}</VarKeysContext.Provider>;
}

/** 消费变量键表（无 Provider 时返回空表——调用点不必判空）。 */
export function useVarKeys(): GraphVarKeys {
  return useContext(VarKeysContext);
}

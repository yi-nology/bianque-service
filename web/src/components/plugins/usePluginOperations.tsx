// usePluginOperations（批597 前端第二步）：组件侧把 pluginManagementStore 的操作
// 接 antd 反馈（message/modal）。分工纪律：store 只管操作队列与披露分类（不弹任何
// UI），本 hook 负责「知情同意」披露弹窗、动作前确认弹窗与成败消息——全部文案逐字
// 沿用旧 PluginsView 单文件（披露文案是交互不变式，一字不改）。
import { App as AntApp } from 'antd';
import * as pluginsApi from '../../api/plugins';
import { reloadExperts } from '../../api/experts';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { OperationResult, PluginOpKind } from '../../store/pluginManagementStore';

export interface InstallOrUpgradeParams {
  // null=安装（bundle）；非 null=升级目标包名
  name: string | null;
  // 服务端可见路径（已 trim；file 通道时忽略）
  path?: string;
  // zip 按值直传（批次一百四十 G1）；非空时走 multipart 通道
  file?: File | null;
  // 强制安装（跳过未满足的环境前提；Modal 勾选框在前，故 missing_deps 拒绝不弹窗）
  allowMissingDeps?: boolean;
}

export function usePluginOperations() {
  const { message, modal } = AntApp.useApp();
  const runOperation = usePluginManagementStore((s) => s.runOperation);
  const setToggling = usePluginManagementStore((s) => s.setToggling);
  const installFromMarket = usePluginManagementStore((s) => s.installFromMarket);
  const upgradeFromMarket = usePluginManagementStore((s) => s.upgradeFromMarket);

  // installOrUpgrade：装/升两通道（路径/zip）× 两动词共用一套披露闭环——
  // 首次不带 allow_destructive_tools ⇒ 服务端拒绝词面命中 destructive_tools 时
  // 弹「知情同意」披露（服务端原话呈给管理员）⇒ 确认后带标记重试一次。
  // missing_deps 与 generic 拒绝沿用现状走 message.error（勾选框在前是 missing_deps 的同意面）。
  const installOrUpgrade = async (params: InstallOrUpgradeParams): Promise<OperationResult> => {
    const { name, path = '', file = null, allowMissingDeps = false } = params;
    const verb = name === null ? '安装' : '升级';
    const kind: PluginOpKind = name === null ? 'install' : 'upgrade';

    const attempt = async (allowDestructiveTools: boolean): Promise<OperationResult> => {
      // 成功文案需要结果包名（PluginOpView.name）——store 只回执 ok/error，闭包捕获。
      let opName = '';
      const r = await runOperation(kind, verb, async () => {
        const v = file
          ? name === null
            ? await pluginsApi.installPluginUpload(file, allowMissingDeps, allowDestructiveTools)
            : await pluginsApi.upgradePluginUpload(name, file, allowMissingDeps, allowDestructiveTools)
          : name === null
            ? await pluginsApi.installPlugin(path, undefined, allowMissingDeps, allowDestructiveTools)
            : await pluginsApi.upgradePlugin(name, path, undefined, allowMissingDeps, allowDestructiveTools);
        opName = v.name;
      });
      if (r.ok) message.success(`${verb}成功：${opName}（已热生效）`);
      return r;
    };

    const r = await attempt(false);
    if (r.ok) return r;
    if (r.consent === 'destructive_tools') {
      // 披露弹窗（文案逐字照旧组件 doInstall 的确认框）：直接报错的话，管理员只能
      // 看到一句拒绝 ⇒ 既不知道能做什么，也没有出口。
      modal.confirm({
        title: '该包带入了变更面（破坏性）工具授权',
        content: (
          <div>
            <p style={{ marginBottom: 6 }}>{r.error}</p>
            <p style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
              「装包 = 放开一批工具」——确认知情后再继续。
            </p>
          </div>
        ),
        okText: '知情确认，继续安装',
        cancelText: '取消',
        onOk: () => attempt(true),
      });
      return r;
    }
    message.error(r.error);
    return r;
  };

  // uninstall：确认弹窗（文案逐字）→ 队列操作 → 成败消息。
  const uninstall = (name: string): void => {
    modal.confirm({
      title: `卸载 ${name}？`,
      content: '目录移入 experts/_trash，可手工找回。',
      okText: '卸载',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        const r = await runOperation('uninstall', `卸载 ${name}`, () => pluginsApi.uninstallPlugin(name));
        if (r.ok) message.success(`已卸载 ${name}（目录在 experts/_trash 可手工找回）`);
        else message.error(r.error);
      },
    });
  };

  // rollback 回滚到最近一个历史版本（批次四百三十八）：升级/接管后旧版留在
  // experts/_trash/，此前无任何入口能装回去 ⇒ 装到坏包只能手工搬目录。
  const rollback = (name: string): void => {
    modal.confirm({
      title: `回滚 ${name}？`,
      content: '换回最近一个历史版本；当前版本存入历史版本目录（回滚可再回滚）。校验不通过将自动还原。',
      okText: '回滚',
      cancelText: '取消',
      onOk: async () => {
        const r = await runOperation('rollback', `回滚 ${name}`, () => pluginsApi.rollbackPlugin(name));
        if (r.ok) message.success(`已回滚 ${name}（当前版本已存入历史版本目录，可再回滚）`);
        else message.error(r.error);
      },
    });
  };

  // toggle 包级启停：setToggling 防双击（Switch disabled 判断在 Card 层读 togglingPluginName）。
  const toggle = async (name: string, next: boolean): Promise<void> => {
    setToggling(name);
    try {
      const r = await runOperation('toggle', next ? `启用 ${name}` : `禁用 ${name}`, () =>
        pluginsApi.setPluginEnabled(name, next),
      );
      if (r.ok) message.success(next ? `已启用 ${name}` : `已禁用 ${name}（整包跳过加载）`);
      else message.error(r.error);
    } finally {
      setToggling(null);
    }
  };

  // reload 全量重载（语义不变：确认 → 重扫/校验/热替换 → 完成消息）。
  const reload = (): void => {
    modal.confirm({
      title: '重载全部领域包？',
      content: '重扫 experts/ 目录 → 全量校验 → 原子热替换；校验失败旧视图继续服务。',
      okText: '重载',
      cancelText: '取消',
      onOk: async () => {
        const r = await runOperation('reload', '重载', () => reloadExperts());
        if (r.ok) message.success('重载完成');
        else message.error(r.error);
      },
    });
  };

  // marketInstall 市场按名安装（批598 A）：与 installOrUpgrade 同款披露闭环——首次不带
  // allow_destructive_tools ⇒ 服务端拒绝词面命中 destructive_tools 时弹**同一披露 Modal**
  //（title/okText/cancelText 逐字同款）⇒ 确认后带标记重试一次。
  // ⚠️ 本批后端 MarketInstallReq 仅 name（consent 通道未随批落地，MarketInstall 硬编码
  // false）：重试的 allow_destructive_tools 先行上送（api 层注释见 installMarketPlugin），
  // 服务端补字段之前带破坏性工具授权的包重试仍会被拒——如实显形，不静默吞。
  const marketInstall = async (name: string): Promise<OperationResult> => {
    const attempt = async (allowDestructiveTools: boolean): Promise<OperationResult> => {
      // 按名安装的服务端回执包名恒等于入参 name（成功文案与 installOrUpgrade 同款词面）。
      const r = await installFromMarket(name, allowDestructiveTools);
      if (r.ok) message.success(`安装成功：${name}（已热生效）`);
      return r;
    };

    const r = await attempt(false);
    if (r.ok) return r;
    if (r.consent === 'destructive_tools') {
      // 披露弹窗：文案与 installOrUpgrade 逐字同款（交互不变式，一字不改）。
      modal.confirm({
        title: '该包带入了变更面（破坏性）工具授权',
        content: (
          <div>
            <p style={{ marginBottom: 6 }}>{r.error}</p>
            <p style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
              「装包 = 放开一批工具」——确认知情后再继续。
            </p>
          </div>
        ),
        okText: '知情确认，继续安装',
        cancelText: '取消',
        onOk: () => attempt(true),
      });
      return r;
    }
    message.error(r.error);
    return r;
  };

  // marketUpgrade 市场在线升级（批599 C，后端 812daace）：披露闭环与 marketInstall
  // 同款——首次不带 allow_destructive_tools ⇒ 服务端拒绝词面命中 destructive_tools 时
  // 弹**同一披露 Modal**（title/content/okText/cancelText 逐字同款）⇒ 确认后带标记重试。
  // 与 bundle 升级的差异：市场通道无 allow_missing_deps 勾选面（缺前提/闭包缺失走
  // message.error 如实显形）；未装拒绝（指路安装）/hub 不可达 502 同走 message.error。
  // 成功文案如实：市场升级无版本比较（同版本重升=原位替换），旧版进 _trash 可回滚
  //（已安装页回滚按钮照旧）。
  const marketUpgrade = async (name: string): Promise<OperationResult> => {
    const attempt = async (allowDestructiveTools: boolean): Promise<OperationResult> => {
      const r = await upgradeFromMarket(name, allowDestructiveTools);
      if (r.ok) message.success(`已升级 ${name}（旧版可回滚）`);
      return r;
    };

    const r = await attempt(false);
    if (r.ok) return r;
    if (r.consent === 'destructive_tools') {
      // 披露弹窗：文案与 marketInstall/installOrUpgrade 逐字同款（交互不变式，一字不改）。
      modal.confirm({
        title: '该包带入了变更面（破坏性）工具授权',
        content: (
          <div>
            <p style={{ marginBottom: 6 }}>{r.error}</p>
            <p style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
              「装包 = 放开一批工具」——确认知情后再继续。
            </p>
          </div>
        ),
        okText: '知情确认，继续安装',
        cancelText: '取消',
        onOk: () => attempt(true),
      });
      return r;
    }
    message.error(r.error);
    return r;
  };

  return { installOrUpgrade, marketInstall, marketUpgrade, uninstall, rollback, toggle, reload };
}

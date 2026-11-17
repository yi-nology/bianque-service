// 安装/升级 Modal（批597 前端第二步自 PluginsView 单文件迁出，文案逐字沿用）：
// 上传 zip / 服务端路径二选一 + 强制安装勾选。打开态与升级目标由壳（PluginsView）
// 受控；路径/文件/勾选是本组件内部 UI 态，打开时按旧组件的两条打开路径逐字复位：
// 头部「安装 bundle」（upgradeName===null）复位全部；卡片「升级…」（upgradeName!=null）
// 只清路径与文件、强制安装勾选保留（旧 closeInstall 不重置勾选，语义同款）。
// 确认后的操作与披露弹窗在 usePluginOperations.installOrUpgrade；成功后由壳收口关弹窗。
import { useEffect, useState } from 'react';
import { App as AntApp, Button, Checkbox, Input, Modal, Space, Typography, Upload } from 'antd';
import { UploadOutlined } from '@ant-design/icons';

export interface InstallSubmitParams {
  // 已 trim 的服务端路径（file 通道时为空串）
  path: string;
  file: File | null;
  allowMissingDeps: boolean;
}

export function PluginInstallModal({
  open,
  upgradeName,
  onClose,
  onOk,
}: {
  open: boolean;
  upgradeName: string | null;
  onClose: () => void;
  // 返回 Promise（OperationResult.ok===true 时壳负责关弹窗）；本组件不解读结果。
  onOk: (params: InstallSubmitParams) => Promise<void>;
}) {
  const { message } = AntApp.useApp();
  // 强制安装（跳过未满足的环境前提 depends_on；批次四百四十二）：
  // 默认关 —— 缺前提即拒（装上去也是半残包）；强装是**明确的例外动作**。
  const [path, setPath] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [allowMissingDeps, setAllowMissingDeps] = useState(false);

  // 打开时复位输入态（逐字对齐旧组件两条打开路径，见文件头注）。
  useEffect(() => {
    if (!open) return;
    setPath('');
    setFile(null);
    if (upgradeName === null) setAllowMissingDeps(false);
  }, [open, upgradeName]);

  const handleSubmit = () => {
    if (file) {
      void onOk({ path: '', file, allowMissingDeps });
      return;
    }
    const p = path.trim();
    if (!p) {
      message.warning('请上传 zip 或填写 bundle 路径');
      return;
    }
    void onOk({ path: p, file: null, allowMissingDeps });
  };

  return (
    <Modal
      title={upgradeName === null ? '安装插件 bundle' : `升级插件：${upgradeName}`}
      open={open}
      onCancel={onClose}
      onOk={handleSubmit}
      okText={upgradeName === null ? '安装' : '升级'}
      cancelText="取消"
      destroyOnClose
    >
      <Space direction="vertical" size={8} style={{ width: '100%' }}>
        <Typography.Text type="secondary">
          二选一：<b>上传 zip</b>（按值直传，远端/容器部署免拷文件，50MB 上限）或填写
          <b>服务端可见路径</b>（须与扁鹊实例同机）。两种通道同走原子安装：物化到
          experts/_staging 预检 → 激活+热重载，校验失败自动回滚，旧视图持续服务。
        </Typography.Text>
        <Upload
          accept=".zip"
          maxCount={1}
          beforeUpload={() => false}
          onRemove={() => setFile(null)}
          onChange={(info) => setFile(info.fileList.length > 0 ? (info.fileList[0].originFileObj ?? null) : null)}
        >
          <Button icon={<UploadOutlined />}>选择 zip 包</Button>
        </Upload>
        <Input
          placeholder="或填服务端路径：/opt/bundles/demo-pack(.zip)"
          value={path}
          onChange={(e) => setPath(e.target.value)}
        />
        <Checkbox
          checked={allowMissingDeps}
          onChange={(e) => setAllowMissingDeps(e.target.checked)}
        >
          强制安装（忽略未满足的环境前提：缺依赖时装上去是半残包，运行时才暴露）
        </Checkbox>
      </Space>
    </Modal>
  );
}

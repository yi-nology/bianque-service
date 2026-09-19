# aiops-tools Python 真相源（随仓对拍基线子集）

Python 时代实现的退场基线仓（完整仓在开发机 lacus/aiops-tools，1.5G 不随仓）。
Go server 的命令表/docstring/路径校验 tripwire 测试按**逐字对拍**这些源文件，
故只随仓携带被测试引用的真相源子集（4 个 tools.py）。

- 同步：基线仓变更后 `cp <基线仓>/<server>/tools.py tools/aiops-tools/<server>/`
- 解析：`legacypath.Home()`——AIOPS_LEGACY_HOME env → 本目录 → 旧布局同级目录
- 全量对拍跑分历史见bianque 主仓批次记录；本目录**只读**，改 Go 侧而非改基线

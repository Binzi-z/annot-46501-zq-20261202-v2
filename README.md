# 隔离仓合成时间线 · 销毁权限离线验证器

只处理**本地合成输入**（`synthetic: true`），不访问任何外部系统。用 Windows Go 标准库实现，
枚举所有合法的物理迁移解释，回答：

> 在所有合法物理迁移解释下，某封存销毁动作是否**一定不违规**？

- 两个**独立来源**都能发布持有令（`holds[].source` 任意标识，互不依赖，约束取并集）。
- 临时**上诉冻结的是整个物理容器**，不是单个档案。
- 同一档案可以**换容器**（物理迁移），迁移执行日不确定时产生多个解释。
- **冻结中移交**后，跨仓约束可能跟随档案保留到上诉自然结束。

## 判定语义（合成规则，可逐条复算）

某一天允许销毁，当且仅当下面四类约束在该天都不命中（取并集，命中任意一条即阻塞）：

1. **持有令 `hold`**：任一来源仍有效的持有令覆盖该天。发布回执 `receipt.valid=false`
   的持有令**自始无效**，在校验阶段就被剔除，不产生任何约束。
2. **容器冻结 `container-freeze`**：档案当天所在物理容器正被某条上诉冻结。
3. **跨仓约束 `attached-freeze`**：若档案在源容器仍被冻结的当天迁出，则该冻结作为
   “跟随档案的个人冻结”保留到该次上诉区间自然结束日；期间即便换到别的容器仍被阻塞，
   结束日后自动解除（不是永久标签）。
4. **保留期 `retention`**：每个容器有保留天数要求。**保留期按累计在驻年龄继承**——
   年龄 = 当天 − 入仓封存日 + 1，换容器**不重置**；当天所在容器的保留天数 > 年龄则阻塞。

### 合法物理迁移解释

每条迁移 `move` 给一个闭区间窗口 `[from,to]`：

- 窗口内每一天都是候选执行日；不同迁移的执行日组合构成一个解释。
- 同一档案的多条迁移执行日必须**严格递增**，且迁移链的容器要首尾相接。
- 执行日撞上**目标容器被上诉冻结**的候选当场剪枝（冻结期禁止迁入）。
- 全部候选都被剪光时报错（不存在合法解释），绝不给出虚假裁决。
- 笛卡尔组合有上限 `maxInterpretations`（默认 `200000`），触发截断会在报告里标 `truncated`。

## 输出字段（`check` / `Analyze`）

| 字段 | 含义 |
| --- | --- |
| `interpretations` | 枚举到的合法解释数 |
| `earliestAllowed` | **所有最早允许日期**的直方图：每个日期 + 落到该日期的解释数 |
| `minEarliest` / `maxEarliest` | 最早允许日的最小/最大值 |
| `verdict` | `always-allowed`（所有解释都允许）/ `partial`（部分允许）/ `never-allowed`（全不允许） |
| `witness` | 一个**允许**解释的可复算轨迹（`partial`/`always` 时） |
| `counterexample` | 一个**反例**解释的可复算轨迹（`partial`/`never` 时） |

每条轨迹 `Trace` 含：

- `moveAssignments` + `recipeHash`：该解释给每条迁移指派的实际执行日，可独立复算；
- `segments`：完整在驻段（容器、起止、该容器保留天数），用于人工核对保留期继承；
- `blockers`：最早允许日前一天 / 提议日当天命中的阻塞（类型、引用、解除日）；
- `proposedAllowed`：提议销毁日在该解释下是否合法。

## 插入一条上诉后的增量重算（`recompute` / `InsertAppealRecompute`）

对比插入上诉前后两个世界，并与插入后的**全量重算逐条交叉核对**（`crossCheckOK` 必须为 `true`）：

- `invalidated`：旧解释里有“迁入动作落在新冻结区间内”的，直接失效，给出失效原因与迁移指派。
- `windows[]`：每条**存活**解释实际需要重算的时间段 `[from,to]`、实际扫描天数 `scannedDays`、
  全量等效扫描天数 `fullDays`、新旧最早允许日与 `changed`。
  - 短路规则：旧最早允许日早于冻结起点 `L` 的解释结论不受影响，扫描天数为 0。
- `unionRecomputeRange`：所有存活解释重算段的并集。
- `scannedDaysSaved`：同口径下相对全量扫描省下的逐日判定总数。
- `scanIncrementalMicros` / `scanFullEquivalentMicros`：在**同一条重建好的时间线**上，
  分别按增量段、全量段扫描的纯扫描耗时（口径一致，可直接比较）。
  另外的 `incrementalMicros` / `fullRecomputeMicros` 是含重建与枚举的端到端墙钟时间。

## 小例子（独立夹具，位于 `testdata/`）

| 文件 | 独立验证点 |
| --- | --- |
| `ex1_moves.json` | **迁移枚举**：宽 3 天的窗口中间日撞上目标容器冻结被剪枝，2 个解释、最早日分裂、`partial` + 反例 |
| `ex2_retention.json` | **保留期继承**：换容器不重置年龄，Jan-04 当天年龄 4 ≥ 新容器保留 3，立即允许 |
| `ex3_receipt.json` | **失效回执**：司法持有令回执无效被忽略；改成有效后最早日被并集推迟 |
| `ex4_crossvault.json` | **跨仓约束**：冻结当天迁出，`attached-freeze` 跟随到上诉结束日，结束日后自动解除 |

## 命令行（`cmd/validator`，仅标准库）

```powershell
# 枚举所有解释并输出裁决（文件路径与标志顺序可互换）
go run ./cmd/validator check testdata/ex1_moves.json

# 在输入上插入一条上诉，输出失效解释、重算时间段与全量交叉核对
go run ./cmd/validator recompute testdata/ex1_moves.json `
  --container C1 --from 2026-01-04 --to 2026-01-04

# 生成确定性合成输入
go run ./cmd/validator gen --moves 8 --long-hold 80 --out sample.json

# 规模实测：3^N 个解释，插入一条上诉，对比全量/增量
go run ./cmd/validator bench --moves 10 --cover 2

# 跑全部内置小例子的一行摘要
go run ./cmd/validator demo
```

## 规模实测（本机 Windows / i5-12500H，数值可重跑复现）

`bench --moves 10 --cover 2`：3^10 = **59049** 个解释，在第 6 条迁移窗口前 2 天插入上诉。

- 失效解释 39366（该迁移 3 个候选日中 2 个撞冻结），存活 19683；
- 实际重算段并集仅 2 天；`scannedDaysSaved = 925101` 次逐日判定；
- 纯扫描对照：增量约 18ms vs 全量等效约 50ms；`crossCheckOK=true`。

`bench --moves 8`（6561 解释）下，Go 基准（`go test -bench .`）：

```
BenchmarkAnalyzeScale-16            ~46 ms/op    ~50 MB/op    ~794k allocs/op
BenchmarkInsertAppealRecompute-16   ~88 ms/op    ~89 MB/op   ~1424k allocs/op
```

端到端墙钟里增量路径仍含“按存活解释重建时间线”的固定成本，因此优势主要体现在
`scannedDaysSaved` 与同口径纯扫描耗时上；这也是报告把两类计时分开列的原因。

## 测试

```powershell
go vet ./...
go test ./... -count=1            # 14 个测试：4 小例子 + 剪枝/双来源/继承/合成守门/无可行日/截断 + 增量与交叉核对
go test -bench . -benchmem .      # 规模基准
```

## 输入 JSON 骨架

```json
{
  "synthetic": true,
  "epoch": "2026-01-01",
  "horizon": "2026-12-31",
  "maxInterpretations": 200000,
  "containers": [{ "id": "C0", "retentionDays": 7 }],
  "archives":   [{ "id": "A1", "container": "C0", "storedOn": "2026-01-01" }],
  "holds": [{
    "id": "H1", "archive": "A1", "source": "regulator",
    "issuedOn": "2026-01-02", "releasedOn": "2026-01-05",
    "receipt": { "id": "R1", "valid": true, "recordedOn": "2026-01-02" }
  }],
  "appeals": [{ "id": "AP1", "container": "C0", "from": "2026-01-03", "to": "2026-01-04" }],
  "move": [{
    "id": "M1", "archive": "A1",
    "from": "2026-01-03", "to": "2026-01-05",
    "source": "C0", "target": "C1"
  }],
  "query": { "archive": "A1", "proposedDate": "2026-01-10" }
}
```

## 包结构

- `types.go`：输入/输出结构与裁决常量；
- `date.go`：ISO 日历日 ↔ 相对 `epoch` 的整数日；
- `validate.go`：引用/日期/窗口校验、无效回执剔除、容器冻结查询；
- `engine.go`：解释枚举（DFS + 冻结剪枝）、在驻段/跨仓约束/保留期、四类阻塞判定与报告；
- `incremental.go`：上诉插入的失效判定、重算时间段、全量交叉核对；
- `generator.go`：确定性合成输入与上诉生成器；
- `cmd/validator`：离线 CLI；`*_test.go` + `testdata/`：小例子与规模实测。

package fixture

// 本文件只定义合成时间线的输入/输出数据结构。所有字段都来自本地合成输入，
// 验证器不访问任何外部系统。日期统一使用 "YYYY-MM-DD"（ISO 8601 日历日）。

// Input 是一次销毁权限验收的完整合成输入。
type Input struct {
	// Synthetic 必须为 true，验证器只接受合成输入。
	Synthetic bool `json:"synthetic"`
	// Epoch 是日期计数原点；内部把日期编码为相对 Epoch 的整数日。
	Epoch Date `json:"epoch"`
	// Horizon 是扫描上界（含）。若任何解释下到 Horizon 仍不可销毁则报告无可行日。
	Horizon Date `json:"horizon"`
	// MaxInterpretations 是不确定迁移组合的枚举上限；0 表示用默认上限。
	MaxInterpretations int `json:"maxInterpretations,omitempty"`

	Containers []Container `json:"containers"`
	Archives   []Archive   `json:"archives"`
	// Holds 是两个独立来源发布的持有令，按档案归档。
	Holds []Hold `json:"holds"`
	// Appeals 是临时上诉，冻结的是整个物理容器而不是单个档案。
	Appeals []Appeal `json:"appeals"`
	// Moves 是物理迁移（换容器）。日期不确定的迁移产生多个合法解释。
	Moves []Move `json:"move"`

	Query Query `json:"query"`
}

// Container 是物理容器（隔离仓）。
type Container struct {
	ID        string `json:"id"`
	Retention int    `json:"retentionDays"`
}

// Archive 是可被封存/销毁的档案。
type Archive struct {
	ID        string `json:"id"`
	Container string `json:"container"` // 初始所在容器
	StoredOn  Date   `json:"storedOn"`  // 入仓封存日（保留期起算）
}

// Hold 是持有令。两个独立来源（监管方/司法方）均可发布。
type Hold struct {
	ID       string `json:"id"`
	Archive  string `json:"archive"`
	Source   string `json:"source"` // 任意非空来源标识；两个来源各自独立计数
	IssuedOn Date   `json:"issuedOn"`
	// ReleasedOn 为空表示在 Horizon 内仍未解除。
	ReleasedOn *Date `json:"releasedOn,omitempty"`
	// Receipt 是发布回执；Receipt.Valid=false 的持有令自始无效，不产生任何约束。
	Receipt *Receipt `json:"receipt,omitempty"`
}

// Receipt 是持有令发布回执。
type Receipt struct {
	ID         string `json:"id"`
	Valid      bool   `json:"valid"`
	RecordedOn Date   `json:"recordedOn"`
	// Reason 仅用于报告展示，不参与判定。
	Reason string `json:"reason,omitempty"`
}

// Appeal 是临时上诉。冻结粒度是物理容器：区间内整个容器都被冻结。
type Appeal struct {
	ID        string `json:"id"`
	Container string `json:"container"`
	From      Date   `json:"from"`
	To        Date   `json:"to"` // 含端点
}

// Move 是一次物理迁移。
//
// 当 From==To 时执行日确定；否则执行日 d 可以是闭区间 [From,To] 内任意一天，
// 每个不同的执行日组合构成一个“合法物理迁移解释”。
type Move struct {
	ID      string `json:"id"`
	Archive string `json:"archive"`
	From    Date   `json:"from"` // 不确定窗口下界（含）；确定迁移时等于 To
	To      Date   `json:"to"`   // 不确定窗口上界（含）
	Source  string `json:"source"`
	Target  string `json:"target"`
}

// Query 描述待验收的封存销毁动作。
type Query struct {
	Archive      string `json:"archive"`
	ProposedDate Date   `json:"proposedDate"` // 待验收销毁日
}

// Date 是 "YYYY-MM-DD" 格式的日历日。
type Date string

// DateCount 是报告中按日期聚合的计数。
type DateCount struct {
	Date  Date `json:"date"`
	Count int  `json:"count"`
}

// Report 是 Analyze 的完整结果。
type Report struct {
	Archive           string      `json:"archive"`
	ProposedDate      Date        `json:"proposedDate"`
	Interpretations   int         `json:"interpretations"`
	Truncated         bool        `json:"truncated,omitempty"`
	EarliestAllowed   []DateCount `json:"earliestAllowed"`
	MinEarliest       Date        `json:"minEarliest"`
	MaxEarliest       Date        `json:"maxEarliest"`
	Verdict           string      `json:"verdict"` // always-allowed | partial | never-allowed
	Witness           *Trace      `json:"witness,omitempty"`
	Counterexample    *Trace      `json:"counterexample,omitempty"`
	NoEarliestCount   int         `json:"noEarliestCount,omitempty"`
	InterpretationCap int         `json:"interpretationCap"`
}

// Trace 是一个具体解释的可复算轨迹。
type Trace struct {
	InterpretationIndex int        `json:"interpretationIndex"`
	MoveAssignments     []MovePick `json:"moveAssignments"`
	EarliestAllowed     Date       `json:"earliestAllowed"`
	ProposedAllowed     bool       `json:"proposedAllowed"`
	Blockers            []Blocker  `json:"blockers,omitempty"`
	Segments            []SegTrace `json:"segments,omitempty"`
	RecipeHash          string     `json:"recipeHash"`
}

// MovePick 是某条迁移在该解释下被指派的实际执行日。
type MovePick struct {
	MoveID string `json:"moveID"`
	Day    Date   `json:"day"`
}

// Blocker 解释某一天为什么不能销毁。
type Blocker struct {
	Day   Date   `json:"day"`
	Kind  string `json:"kind"` // hold | container-freeze | attached-freeze | retention
	Ref   string `json:"ref"`
	Until Date   `json:"until,omitempty"`
}

// SegTrace 是解释中一段连续在驻记录，用于人工复算保留期继承。
type SegTrace struct {
	Container     string `json:"container"`
	From          Date   `json:"from"`
	To            Date   `json:"to"` // 含端点；最后一段到 Horizon
	RetentionDays int    `json:"retentionDays"`
}

const (
	// VerdictAlways 表示待验收日期在所有合法解释下都允许。
	VerdictAlways = "always-allowed"
	// VerdictPartial 表示只在部分解释中允许。
	VerdictPartial = "partial"
	// VerdictNever 表示在任何解释下都不允许。
	VerdictNever = "never-allowed"
)

// DefaultInterpretationCap 是默认枚举上限，防止笛卡尔组合爆炸。
const DefaultInterpretationCap = 200000

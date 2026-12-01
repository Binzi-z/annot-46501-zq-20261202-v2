package fixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func loadExample(t *testing.T, name string) *Input {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var in Input
	if err := json.Unmarshal(data, &in); err != nil {
		t.Fatal(err)
	}
	return &in
}

// TestExample1Moves 独立枚举迁移：一条宽 3 天的不确定迁移，中间日因目标容器
// 被上诉冻结而剪枝，只剩 2 个合法解释，最早允许日分裂为两天，裁决 partial。
func TestExample1Moves(t *testing.T) {
	rep, err := Analyze(loadExample(t, "ex1_moves.json"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Interpretations != 2 {
		t.Fatalf("want 2 legal interpretations after freeze prune, got %d", rep.Interpretations)
	}
	if rep.Verdict != VerdictPartial {
		t.Fatalf("want partial verdict, got %s", rep.Verdict)
	}
	wantHist := map[Date]int{"2026-01-04": 1, "2026-01-05": 1}
	if len(rep.EarliestAllowed) != len(wantHist) {
		t.Fatalf("earliest histogram = %+v", rep.EarliestAllowed)
	}
	for _, dc := range rep.EarliestAllowed {
		if wantHist[dc.Date] != dc.Count {
			t.Fatalf("hist mismatch at %s: got %d", dc.Date, dc.Count)
		}
	}
	if rep.MinEarliest != "2026-01-04" || rep.MaxEarliest != "2026-01-05" {
		t.Fatalf("min/max earliest = %s/%s", rep.MinEarliest, rep.MaxEarliest)
	}
	if rep.Witness == nil || !rep.Witness.ProposedAllowed {
		t.Fatal("missing allowing witness")
	}
	if rep.Counterexample == nil || rep.Counterexample.ProposedAllowed {
		t.Fatal("missing blocking counterexample")
	}
	// 反例必须能复算：迁移指派落在 Jan-03（冻结当天进入 C1），阻塞类型为容器冻结。
	var blockedOnFreeze bool
	for _, b := range rep.Counterexample.Blockers {
		if b.Kind == "container-freeze" {
			blockedOnFreeze = true
		}
	}
	if rep.Counterexample.MoveAssignments[0].Day != "2026-01-03" || !blockedOnFreeze {
		t.Fatalf("counterexample not reproducible: %+v blockers %+v",
			rep.Counterexample.MoveAssignments, rep.Counterexample.Blockers)
	}
	if rep.Witness.RecipeHash == rep.Counterexample.RecipeHash {
		t.Fatal("witness and counterexample must be distinct interpretations")
	}
}

// TestExample2Retention 保留期继承：Jan-04 换入保留期 3 天的 C1，
// 累计在驻年龄从入仓日 Jan-01 连续计算（当天年龄 4），当天即可销毁。
// 若错误地在换容器时重置保留期，最早允许日会被推迟到 Jan-06。
func TestExample2Retention(t *testing.T) {
	rep, err := Analyze(loadExample(t, "ex2_retention.json"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Interpretations != 1 {
		t.Fatalf("fixed move must yield 1 interpretation, got %d", rep.Interpretations)
	}
	if got := rep.EarliestAllowed[0].Date; got != "2026-01-04" {
		t.Fatalf("retention inheritance: want earliest 2026-01-04 (age 4 >= 3), got %s", got)
	}
	if rep.Verdict != VerdictAlways {
		t.Fatalf("single-interpretation allow must be always, got %s", rep.Verdict)
	}
	seg := rep.Witness.Segments
	if len(seg) != 2 || seg[1].Container != "C1" || seg[1].RetentionDays != 3 {
		t.Fatalf("segment trace not reproducible: %+v", seg)
	}
}

// TestExample3Receipt 失效回执：司法来源持有令回执无效，自始不产生约束，
// 最早允许日只由监管来源持有令决定（Jan-06）。
func TestExample3Receipt(t *testing.T) {
	rep, err := Analyze(loadExample(t, "ex3_receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.EarliestAllowed[0].Date; got != "2026-01-06" {
		t.Fatalf("invalid receipt must be ignored, want earliest 2026-01-06, got %s", got)
	}
	if rep.Verdict != VerdictAlways {
		t.Fatalf("got verdict %s", rep.Verdict)
	}

	// 对照：把司法回执改为有效后，两个独立来源的持有令取并集，最早日推迟到 Jan-09。
	in := loadExample(t, "ex3_receipt.json")
	in.Holds[1].Receipt.Valid = true
	rep2, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep2.EarliestAllowed[0].Date; got != "2026-01-09" {
		t.Fatalf("with court hold effective, want 2026-01-09, got %s", got)
	}
	// 提议日 Jan-06 落在司法持有令（Jan-03..Jan-08）内，必须给出 hold 类反例。
	if rep2.Verdict != VerdictNever || rep2.Counterexample == nil {
		t.Fatalf("proposed date should be blocked by court hold: %+v", rep2.Verdict)
	}
	var holdRef string
	for _, b := range rep2.Counterexample.Blockers {
		if b.Kind == "hold" {
			holdRef = b.Ref
		}
	}
	if holdRef != "H2-COURT" {
		t.Fatalf("counterexample must cite court hold, got %+v", rep2.Counterexample.Blockers)
	}
}

// TestExample4CrossVault 冻结中移交：档案在 C0 冻结当天迁入 C1，
// 跨仓约束跟随档案到 Jan-04；Jan-04 在 C1 仍被 attached-freeze 阻塞，Jan-05 解除。
func TestExample4CrossVault(t *testing.T) {
	in := loadExample(t, "ex4_crossvault.json")
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.EarliestAllowed[0].Date; got != "2026-01-02" {
		t.Fatalf("want earliest 2026-01-02 before the move, got %s", got)
	}
	if rep.Verdict != VerdictNever {
		t.Fatalf("proposed Jan-04 must be blocked by attached freeze, got %s", rep.Verdict)
	}
	var sawAttached bool
	for _, b := range rep.Counterexample.Blockers {
		if b.Kind == "attached-freeze" && b.Until == "2026-01-04" {
			sawAttached = true
		}
	}
	if !sawAttached {
		t.Fatalf("counterexample lacks attached-freeze blocker: %+v", rep.Counterexample.Blockers)
	}

	// 上诉约束在 Jan-04 自然结束后，Jan-05 起销毁合法（跨仓约束不是永久标签）。
	after := *in
	after.Query.ProposedDate = "2026-01-05"
	rep2, err := Analyze(&after)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Verdict != VerdictAlways {
		t.Fatalf("want always-allowed on 2026-01-05, got %s", rep2.Verdict)
	}
}

// TestFrozenTargetPrunesAllCandidates 当迁移窗口每一天都撞上目标容器冻结时，
// 不存在任何合法解释，分析器必须报错而不是给出虚假裁决。
func TestFrozenTargetPrunesAllCandidates(t *testing.T) {
	in := loadExample(t, "ex1_moves.json")
	in.Appeals[0].From = "2026-01-03"
	in.Appeals[0].To = "2026-01-05"
	if _, err := Analyze(in); err == nil {
		t.Fatal("want error when every move candidate lands in a frozen target")
	}
}

// TestTwoIndependentSources 两个来源同时持有令时按并集阻塞，
// 最早允许日是“最晚解除日”的次日。
func TestTwoIndependentSources(t *testing.T) {
	in := loadExample(t, "ex3_receipt.json")
	in.Holds[1].Receipt.Valid = true
	in.Holds[0].ReleasedOn = ptrDate("2026-01-07") // 监管方 Jan-02..Jan-07
	in.Holds[1].ReleasedOn = ptrDate("2026-01-05") // 司法方 Jan-03..Jan-05
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.EarliestAllowed[0].Date; got != "2026-01-08" {
		t.Fatalf("union of two sources wants 2026-01-08, got %s", got)
	}
}

// TestRetentionInheritanceExplicit 用最小时间线显式验证“换容器不重置年龄”：
// 入仓 Jan-01，Jan-04 换入 C1（保留期 3 天），Jan-04 当天年龄 4，立即满足。
func TestRetentionInheritanceExplicit(t *testing.T) {
	in := &Input{
		Synthetic: true, Epoch: "2026-01-01", Horizon: "2026-01-31",
		Containers: []Container{{ID: "C0", Retention: 5}, {ID: "C1", Retention: 3}},
		Archives:   []Archive{{ID: "A1", Container: "C0", StoredOn: "2026-01-01"}},
		Moves: []Move{{
			ID: "M1", Archive: "A1", Source: "C0", Target: "C1",
			From: "2026-01-04", To: "2026-01-04",
		}},
		Query: Query{Archive: "A1", ProposedDate: "2026-01-04"},
	}
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if rep.EarliestAllowed[0].Date != "2026-01-04" {
		t.Fatalf("age must be inherited across containers: %+v", rep.EarliestAllowed)
	}
}

// TestRejectsNonSynthetic 只处理合成输入。
func TestRejectsNonSynthetic(t *testing.T) {
	in := loadExample(t, "ex1_moves.json")
	in.Synthetic = false
	if _, err := Analyze(in); err == nil {
		t.Fatal("non-synthetic input must be rejected")
	}
}

// TestNoEarliestWithinHorizon 持有令到 horizon 仍未解除时，horizon 内无可行日：
// 最早允许日留空、计数进入 noEarliestCount，反例给出 horizon 当天的 hold 阻塞。
func TestNoEarliestWithinHorizon(t *testing.T) {
	in := &Input{
		Synthetic: true, Epoch: "2026-01-01", Horizon: "2026-01-10",
		Containers: []Container{{ID: "C0", Retention: 1}},
		Archives:   []Archive{{ID: "A1", Container: "C0", StoredOn: "2026-01-01"}},
		Holds: []Hold{{
			ID: "H1", Archive: "A1", Source: "regulator",
			IssuedOn: "2026-01-01", // 不设 ReleasedOn：horizon 内持续有效
			Receipt:  &Receipt{ID: "R1", Valid: true, RecordedOn: "2026-01-01"},
		}},
		Query: Query{Archive: "A1", ProposedDate: "2026-01-09"},
	}
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.EarliestAllowed) != 0 || rep.MinEarliest != "" || rep.MaxEarliest != "" {
		t.Fatalf("want no earliest within horizon, got %+v", rep.EarliestAllowed)
	}
	if rep.NoEarliestCount != 1 || rep.Verdict != VerdictNever {
		t.Fatalf("want noEarliest=1 and never-allowed, got %+v", rep)
	}
	if rep.Counterexample == nil || rep.Counterexample.EarliestAllowed != "" {
		t.Fatal("counterexample must carry no earliest date")
	}
	var holdAtHorizon bool
	for _, b := range rep.Counterexample.Blockers {
		if b.Kind == "hold" && b.Day == "2026-01-10" {
			holdAtHorizon = true
		}
	}
	if !holdAtHorizon {
		t.Fatalf("missing horizon-day hold blocker: %+v", rep.Counterexample.Blockers)
	}
}

// TestTruncationMarked 解释数超过上限时必须显式标记 truncated，而不是静默只给部分结果。
func TestTruncationMarked(t *testing.T) {
	in := &Input{
		Synthetic: true, Epoch: "2026-01-01", Horizon: "2026-06-30",
		MaxInterpretations: 5,
		Containers: []Container{
			{ID: "C0", Retention: 1}, {ID: "C1", Retention: 1}, {ID: "C2", Retention: 1},
		},
		Archives: []Archive{{ID: "A1", Container: "C0", StoredOn: "2026-01-01"}},
		Moves: []Move{
			{ID: "M1", Archive: "A1", Source: "C0", Target: "C1", From: "2026-01-02", To: "2026-01-05"},
			{ID: "M2", Archive: "A1", Source: "C1", Target: "C2", From: "2026-01-10", To: "2026-01-13"},
		},
		Query: Query{Archive: "A1", ProposedDate: "2026-02-01"},
	}
	rep, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Truncated || rep.Interpretations != 5 {
		t.Fatalf("want truncated report capped at 5, got interp=%d truncated=%v",
			rep.Interpretations, rep.Truncated)
	}
}

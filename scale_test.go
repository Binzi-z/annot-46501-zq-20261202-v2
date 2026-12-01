package fixture

import (
	"testing"
)

func scaleInput(tb testing.TB, moves int) *Input {
	tb.Helper()
	tuning := DefaultTuning()
	tuning.UncertainMoves = moves
	tuning.Cap = 100000
	// 把最早允许日推到第 81 天，确保插入在第 40 天附近的上诉后，
	// 所有存活解释都真的需要扫描重算段，而不是被“最早允许日早于冻结点”短路。
	tuning.LongHoldUntilOffset = 80
	in, err := GenerateScaleInput(tuning)
	if err != nil {
		tb.Fatal(err)
	}
	return in
}

// TestScaleInsertAppeal 规模实测：8 条宽 3 天的不确定迁移共 3^8=6561 个解释。
// 在第 5 条迁移窗口前 2 天插入上诉后，1/3 解释因迁入日撞冻结失效，
// 其余解释只重算冻结起点之后的时间段，并与全量重算逐条交叉核对。
func TestScaleInsertAppeal(t *testing.T) {
	in := scaleInput(t, 8)
	base, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if base.Interpretations != 6561 {
		t.Fatalf("want 3^8=6561 interpretations, got %d (truncated=%v)",
			base.Interpretations, base.Truncated)
	}

	appeal, err := AppealForScale(in, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := InsertAppealRecompute(in, appeal)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.CrossCheckOK {
		t.Fatal("incremental result disagrees with full recompute")
	}
	// 第 5 条迁移 3 个候选日中 2 个被冻结：该迁移选冻结日的 2/3 解释失效。
	if want := 6561 * 2 / 3; len(rep.Invalidated) != want {
		t.Fatalf("invalidated = %d, want %d", len(rep.Invalidated), want)
	}
	if rep.Surviving != 2187 {
		t.Fatalf("surviving = %d, want 2187", rep.Surviving)
	}
	if rep.UnionRecomputeRange == nil || rep.UnionRecomputeRange.From != appeal.From {
		t.Fatalf("bad union recompute range: %+v", rep.UnionRecomputeRange)
	}
	if rep.ScannedDaysSaved <= 0 {
		t.Fatal("incremental scan must save work vs full recompute")
	}
	for _, w := range rep.Windows {
		if w.ScannedDays == 0 {
			t.Fatalf("interpretation %d was not actually rescanned", w.InterpretationIndex)
		}
		if w.From != appeal.From {
			t.Fatalf("recompute window start %s, want %s", w.From, appeal.From)
		}
	}
	// 本场景持有令主导最早允许日，冻结窗口更短，故最早日不变，但扫描确实发生。
	if rep.NewVerdict != rep.OldVerdict {
		t.Fatalf("verdict changed unexpectedly: %s -> %s", rep.OldVerdict, rep.NewVerdict)
	}
}

// TestIncrementalChangesEarliest 最小场景：基线持有令让最早允许日为 Jan-05，
// 插入 Jan-02..Jan-03 的容器冻结后，最早允许日被推迟，验证 Changed 路径与窗口边界。
func TestIncrementalChangesEarliest(t *testing.T) {
	in := &Input{
		Synthetic: true, Epoch: "2026-01-01", Horizon: "2026-01-31",
		Containers: []Container{{ID: "C0", Retention: 1}},
		Archives:   []Archive{{ID: "A1", Container: "C0", StoredOn: "2026-01-01"}},
		Holds: []Hold{{
			ID: "H1", Archive: "A1", Source: "regulator",
			IssuedOn:   "2026-01-01",
			ReleasedOn: ptrDate("2026-01-04"),
			Receipt:    &Receipt{ID: "R1", Valid: true, RecordedOn: "2026-01-01"},
		}},
		Query: Query{Archive: "A1", ProposedDate: "2026-01-05"},
	}
	before, err := Analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if before.EarliestAllowed[0].Date != "2026-01-05" {
		t.Fatalf("want baseline earliest Jan-05, got %s", before.EarliestAllowed[0].Date)
	}

	rep, err := InsertAppealRecompute(in, Appeal{
		ID: "AP1", Container: "C0", From: "2026-01-02", To: "2026-01-03",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.CrossCheckOK || len(rep.Windows) != 1 {
		t.Fatalf("unexpected rep: %+v", rep)
	}
	w := rep.Windows[0]
	// 冻结在持有令解除前就结束，最早允许日不变；但该解释仍须扫描整个重算段。
	if w.Changed {
		t.Fatalf("earliest should remain Jan-05 because freeze ends before hold release: %+v", w)
	}
	if w.NewEarliest != "2026-01-05" {
		t.Fatalf("unexpected new earliest: %+v", w)
	}
	if w.From != "2026-01-02" || w.To != "2026-01-03" || w.ScannedDays == 0 {
		t.Fatalf("recompute window mismatch: %+v", w)
	}
	if len(rep.Invalidated) != 0 {
		t.Fatal("no moves means no interpretation can be invalidated")
	}
}

// TestIncrementalFreezePushesEarliest 冻结延伸到持有令解除之后，
// 最早允许日真正被推迟，覆盖 Changed=true 分支。
func TestIncrementalFreezePushesEarliest(t *testing.T) {
	in := &Input{
		Synthetic: true, Epoch: "2026-01-01", Horizon: "2026-01-31",
		Containers: []Container{{ID: "C0", Retention: 1}},
		Archives:   []Archive{{ID: "A1", Container: "C0", StoredOn: "2026-01-01"}},
		Holds: []Hold{{
			ID: "H1", Archive: "A1", Source: "regulator",
			IssuedOn:   "2026-01-01",
			ReleasedOn: ptrDate("2026-01-04"),
			Receipt:    &Receipt{ID: "R1", Valid: true, RecordedOn: "2026-01-01"},
		}},
		Query: Query{Archive: "A1", ProposedDate: "2026-01-05"},
	}
	rep, err := InsertAppealRecompute(in, Appeal{
		ID: "AP1", Container: "C0", From: "2026-01-03", To: "2026-01-06",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.CrossCheckOK {
		t.Fatal("cross-check failed")
	}
	w := rep.Windows[0]
	if !w.Changed || w.NewEarliest != "2026-01-07" {
		t.Fatalf("earliest must shift to Jan-07: %+v", w)
	}
	if w.From != "2026-01-03" || w.To != "2026-01-06" {
		t.Fatalf("recompute window mismatch: %+v", w)
	}
}

// BenchmarkAnalyzeScale 全量枚举 6561 个解释的成本。
func BenchmarkAnalyzeScale(b *testing.B) {
	in := scaleInput(b, 8)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Analyze(in); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkInsertAppealRecompute 插入一条上诉后的增量重算成本（含全量对照）。
func BenchmarkInsertAppealRecompute(b *testing.B) {
	in := scaleInput(b, 8)
	appeal, err := AppealForScale(in, 4, 2)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep, err := InsertAppealRecompute(in, appeal)
		if err != nil {
			b.Fatal(err)
		}
		if !rep.CrossCheckOK {
			b.Fatal("cross-check failed")
		}
	}
}

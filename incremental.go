package fixture

import (
	"fmt"
	"sort"
	"time"
)

// RecomputeWindow 描述插入一条上诉后，单条解释实际需要重算的时间段。
type RecomputeWindow struct {
	InterpretationIndex int  `json:"interpretationIndex"`
	From                Date `json:"from"`
	To                  Date `json:"to"`
	ScannedDays         int  `json:"scannedDays"`
	FullDays            int  `json:"fullDays"` // 对照：全量重算需要扫描的天数
	OldEarliest         Date `json:"oldEarliest,omitempty"`
	NewEarliest         Date `json:"newEarliest,omitempty"`
	Changed             bool `json:"changed"`
}

// Invalidation 是因新冻结而不再合法的旧解释（迁入动作落在冻结区间内）。
type Invalidation struct {
	InterpretationIndex int        `json:"interpretationIndex"`
	MoveAssignments     []MovePick `json:"moveAssignments"`
	RecipeHash          string     `json:"recipeHash"`
	Reason              string     `json:"reason"`
}

// RecomputeReport 是 InsertAppealRecompute 的结果。
type RecomputeReport struct {
	InsertedAppeal       Appeal            `json:"insertedAppeal"`
	OldInterpretations   int               `json:"oldInterpretations"`
	Invalidated          []Invalidation    `json:"invalidated"`
	Surviving            int               `json:"surviving"`
	UnionRecomputeRange  *DateRange        `json:"unionRecomputeRange,omitempty"`
	Windows              []RecomputeWindow `json:"windows"`
	ChangedEarliestDates []DateCount       `json:"changedEarliestDates,omitempty"`
	OldVerdict           string            `json:"oldVerdict"`
	NewVerdict           string            `json:"newVerdict"`
	FullRecomputeMicros  int64             `json:"fullRecomputeMicros"`
	IncrementalMicros    int64             `json:"incrementalMicros"`
	// 同口径纯扫描对照：两者都在“插入后重建好的时间线”上逐日判定，
	// 区别只是增量版从冻结起点 L 扫，全量版从入仓日扫。
	ScanIncrementalMicros    int64 `json:"scanIncrementalMicros"`
	ScanFullEquivalentMicros int64 `json:"scanFullEquivalentMicros"`
	ScannedDaysSaved         int   `json:"scannedDaysSaved"`
	CrossCheckOK             bool  `json:"crossCheckOK"`
}

// DateRange 是闭区间日期段。
type DateRange struct {
	From Date `json:"from"`
	To   Date `json:"to"`
}

// InsertAppealRecompute 在给定输入上“插入一条上诉”，对比插入前后两个世界：
// 被新冻结直接判死的解释列入 invalidated；其余解释只重算受影响时间段，
// 并与插入后全量重算逐条交叉核对。
func InsertAppealRecompute(in *Input, added Appeal) (*RecomputeReport, error) {
	oldEngine, err := analyzeEngine(in)
	if err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}

	// 插入后的新输入（复制切片，不改调用方对象）。
	next := *in
	next.Appeals = make([]Appeal, len(in.Appeals)+1)
	copy(next.Appeals, in.Appeals)
	next.Appeals[len(in.Appeals)] = added

	t0 := time.Now()
	newEngine, err := analyzeEngine(&next)
	fullMicros := time.Since(t0).Microseconds()
	if err != nil {
		return nil, fmt.Errorf("after insertion: %w", err)
	}

	t1 := time.Now()
	rep, err := incrementalRecompute(oldEngine, newEngine, added)
	if err != nil {
		return nil, err
	}
	incMicros := time.Since(t1).Microseconds()

	// 交叉核对：增量结果必须与插入后全量重算完全一致。
	rep.FullRecomputeMicros = fullMicros
	rep.IncrementalMicros = incMicros
	rep.CrossCheckOK = crossCheck(oldEngine, newEngine, rep)
	if !rep.CrossCheckOK {
		return rep, fmt.Errorf("incremental recompute failed cross-check against full recompute")
	}
	return rep, nil
}

func incrementalRecompute(oldE, newE *engine, added Appeal) (*RecomputeReport, error) {
	ov, nv := oldE.v, newE.v
	from, err := nv.dayIndex(added.From)
	if err != nil {
		return nil, fmt.Errorf("inserted appeal from: %w", err)
	}
	to, err := nv.dayIndex(added.To)
	if err != nil {
		return nil, fmt.Errorf("inserted appeal to: %w", err)
	}

	// 新世界的合法解释按 recipeHash 索引，旧解释据此判断存活/失效。
	live := map[string]*interpretation{}
	for i := range newE.results {
		live[newE.results[i].hash] = &newE.results[i]
	}

	rep := &RecomputeReport{
		InsertedAppeal:       added,
		OldInterpretations:   len(oldE.results),
		OldVerdict:           oldE.aggregate().Verdict,
		Invalidated:          []Invalidation{},
		Windows:              []RecomputeWindow{},
		ChangedEarliestDates: []DateCount{},
	}

	unionL, unionR := -1, -1
	totalScanned, totalFull := 0, 0
	hist := map[int]int{}
	var scanIncNanos, scanFullNanos int64

	for i := range oldE.results {
		old := &oldE.results[i]
		if _, ok := live[old.hash]; !ok {
			// 解释失效：必然有一次“迁入被冻结容器”的动作落在 [from,to] 内。
			day, found := pickIntoFrozenDay(old.timeline, added.Container, from, to)
			reason := fmt.Sprintf("move into container %q lands inside freeze %s..%s",
				added.Container, added.From, added.To)
			if found {
				reason = fmt.Sprintf("move day %s enters container %q during appeal %s (%s..%s)",
					ov.dateAt(day), added.Container, added.ID, added.From, added.To)
			}
			rep.Invalidated = append(rep.Invalidated, Invalidation{
				InterpretationIndex: old.index,
				MoveAssignments:     old.picks,
				RecipeHash:          old.hash,
				Reason:              reason,
			})
			continue
		}

		// 存活解释：新冻结可能改变从 from 起的阻塞状态（含冻结中移交带出的跨仓约束）。
		// L 取冻结起点；旧最早允许日早于 L 时结论不变，无需扫描。
		L := from
		if L < nv.archive.storedOn {
			L = nv.archive.storedOn
		}
		R := to
		fullDays := nv.horizon - nv.archive.storedOn + 1

		w := RecomputeWindow{
			InterpretationIndex: old.index,
			From:                nv.dateAt(L),
			To:                  nv.dateAt(R),
			FullDays:            fullDays,
		}
		if old.earliest >= 0 {
			w.OldEarliest = nv.dateAt(old.earliest)
		}

		newEarliest := old.earliest
		if old.earliest < 0 || old.earliest >= L {
			// 用新冻结表重建时间线后，从 L 起逐日扫描。
			tl, err := newE.rebuildTimeline(old.picks)
			if err != nil {
				return nil, err
			}

			// 同口径对照计时：同一条重建好的时间线，分别按增量段与全量段扫描。
			ts := time.Now()
			incDay, incScanned := scanEarliest(tl, L, nv.horizon)
			scanIncNanos += time.Since(ts).Nanoseconds()

			ts = time.Now()
			_, fullScanned := scanEarliest(tl, nv.archive.storedOn, nv.horizon)
			scanFullNanos += time.Since(ts).Nanoseconds()

			newEarliest = incDay
			w.ScannedDays = incScanned
			w.FullDays = fullScanned
			// 节省量只在真正扫描的解释上累计，口径保持一致。
			totalScanned += incScanned
			totalFull += fullScanned
		}
		if newEarliest >= 0 {
			w.NewEarliest = nv.dateAt(newEarliest)
			hist[newEarliest]++
		}
		w.Changed = !sameEarliest(old.earliest, newEarliest)
		rep.Windows = append(rep.Windows, w)

		if unionL < 0 || L < unionL {
			unionL = L
		}
		if R > unionR {
			unionR = R
		}
	}

	rep.ScanIncrementalMicros = scanIncNanos / 1000
	rep.ScanFullEquivalentMicros = scanFullNanos / 1000
	rep.Surviving = len(rep.Windows)
	rep.ScannedDaysSaved = totalFull - totalScanned
	if unionL >= 0 {
		rep.UnionRecomputeRange = &DateRange{From: nv.dateAt(unionL), To: nv.dateAt(unionR)}
	}
	days := make([]int, 0, len(hist))
	for d := range hist {
		days = append(days, d)
	}
	sort.Ints(days)
	for _, d := range days {
		rep.ChangedEarliestDates = append(rep.ChangedEarliestDates, DateCount{Date: nv.dateAt(d), Count: hist[d]})
	}
	rep.NewVerdict = newE.aggregate().Verdict
	return rep, nil
}

// rebuildTimeline 按一组迁移指派（新解释世界下仍合法）重建时间线。
func (e *engine) rebuildTimeline(picks []MovePick) (*timeline, error) {
	days := make([]int, len(e.chain))
	byID := map[string]int{}
	for i, m := range e.chain {
		byID[m.id] = i
	}
	for _, p := range picks {
		i, ok := byID[p.MoveID]
		if !ok {
			return nil, fmt.Errorf("pick references unknown move %q", p.MoveID)
		}
		d, err := e.v.dayIndex(p.Day)
		if err != nil {
			return nil, err
		}
		days[i] = d
	}
	return e.buildTimeline(days)
}

// pickIntoFrozenDay 返回该解释中迁入指定容器且落在冻结闭区间内的执行日。
func pickIntoFrozenDay(tl *timeline, container string, from, to int) (int, bool) {
	// 重建信息在段上：迁入日就是目标容器段的起点。
	for _, s := range tl.segs {
		if s.container == container && from <= s.from && s.from <= to {
			return s.from, true
		}
	}
	return 0, false
}

func sameEarliest(a, b int) bool { return a == b }

// scanEarliest 在闭区间 [start,end] 内找第一个无阻塞日；返回（日期, 实际扫描天数）。
// 无可行日时日期为 -1，扫描天数为区间全长。
func scanEarliest(tl *timeline, start, end int) (int, int) {
	scanned := 0
	for day := start; day <= end; day++ {
		scanned++
		if tl.blockerAt(day) == nil {
			return day, scanned
		}
	}
	return -1, scanned
}

// crossCheck 用插入后全量重算的结果核对增量结论：
// 存活集合一致、每条存活解释的新最早允许日一致、计数直方图一致。
func crossCheck(oldE, newE *engine, rep *RecomputeReport) bool {
	live := map[string]bool{}
	for i := range newE.results {
		live[newE.results[i].hash] = true
	}
	invalidSeen := map[string]bool{}
	for _, iv := range rep.Invalidated {
		if live[iv.RecipeHash] {
			return false
		}
		invalidSeen[iv.RecipeHash] = true
	}
	surviving := 0
	for i := range oldE.results {
		if !live[oldE.results[i].hash] {
			if !invalidSeen[oldE.results[i].hash] {
				return false
			}
			continue
		}
		surviving++
	}
	if surviving != rep.Surviving {
		return false
	}

	fullHist := map[int]int{}
	for i := range newE.results {
		if r := newE.results[i].earliest; r >= 0 {
			fullHist[r]++
		}
	}
	incHist := map[int]int{}
	for _, dc := range rep.ChangedEarliestDates {
		d, err := newE.v.dayIndex(dc.Date)
		if err != nil {
			return false
		}
		incHist[d] = dc.Count
	}
	if len(fullHist) != len(incHist) {
		return false
	}
	for d, c := range fullHist {
		if incHist[d] != c {
			return false
		}
	}

	// 每条窗口的 NewEarliest 必须与全量重算对应解释一致。
	byHash := map[string]int{}
	for i := range newE.results {
		byHash[newE.results[i].hash] = newE.results[i].earliest
	}
	for _, w := range rep.Windows {
		var h string
		for _, r := range oldE.results {
			if r.index == w.InterpretationIndex {
				h = r.hash
			}
		}
		want := byHash[h]
		got := -1
		if w.NewEarliest != "" {
			d, err := newE.v.dayIndex(w.NewEarliest)
			if err != nil {
				return false
			}
			got = d
		}
		if want != got {
			return false
		}
	}
	return true
}

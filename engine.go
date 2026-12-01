package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
)

// segment 是一条解释下档案在某容器内的连续在驻区间 [from,to]（含端点）。
type segment struct {
	container string
	from      int
	to        int
	retention int
	// attached 是“冻结中移交”带出的跨仓约束：档案即使离开被冻结容器，
	// 在 attachedEnd 之前仍被旧冻结约束（按档案跟随的个人冻结）。
	attached    bool
	attachedEnd int
}

// timeline 是一个合法物理迁移解释下，被查询档案的完整在驻历史。
type timeline struct {
	picks    []MovePick
	segs     []segment
	holds    []indexedHold
	appeals  map[string][]indexedAppeal
	horizon  int
	storedOn int
}

// blocker 描述某一天不可销毁的第一条命中的约束。
type blocker struct {
	kind  string
	ref   string
	until int
}

// blockerAt 返回第 day 日阻止销毁的约束；nil 表示该日销毁合法。
// 判定顺序（仅第一条用于报告，四类约束彼此独立取并集）：
//  1. 任一来源仍有效的持有令（两个来源独立，回执失效者已在校验期剔除）；
//  2. 当前所在容器正被上诉冻结（冻结粒度是物理容器）；
//  3. 冻结中移交带出的跨仓约束仍未到期；
//  4. 保留期继承后累计在驻时长仍不足当前容器要求。
func (t *timeline) blockerAt(day int) *blocker {
	for _, h := range t.holds {
		if h.from <= day && day <= h.to {
			return &blocker{kind: "hold", ref: h.id, until: h.to}
		}
	}
	seg := t.segAt(day)
	if seg == nil {
		return &blocker{kind: "retention", ref: "no-resident-segment", until: t.horizon}
	}
	for _, ap := range t.appeals[seg.container] {
		if ap.from <= day && day <= ap.to {
			return &blocker{kind: "container-freeze", ref: ap.id, until: ap.to}
		}
	}
	if seg.attached && day <= seg.attachedEnd {
		return &blocker{kind: "attached-freeze", ref: seg.container, until: seg.attachedEnd}
	}
	age := day - t.storedOn + 1
	if age < seg.retention {
		return &blocker{kind: "retention", ref: seg.container, until: day + (seg.retention - age)}
	}
	return nil
}

// segAt 用二分定位某一天所在的在驻段。
func (t *timeline) segAt(day int) *segment {
	i := sort.Search(len(t.segs), func(i int) bool { return t.segs[i].to >= day })
	if i < len(t.segs) && t.segs[i].from <= day {
		return &t.segs[i]
	}
	return nil
}

// earliestAllowed 返回从入仓日起第一个可合法销毁的日期；-1 表示 horizon 内无可行日。
func (t *timeline) earliestAllowed() int {
	for day := t.storedOn; day <= t.horizon; day++ {
		if t.blockerAt(day) == nil {
			return day
		}
	}
	return -1
}

type engine struct {
	v         *validated
	in        *Input
	chain     []indexedMove
	results   []interpretation
	truncated bool
}

type interpretation struct {
	index    int
	picks    []MovePick
	hash     string
	timeline *timeline
	earliest int
}

// Analyze 枚举所有合法物理迁移解释，汇总销毁裁决。
func Analyze(in *Input) (*Report, error) {
	e, err := analyzeEngine(in)
	if err != nil {
		return nil, err
	}
	return e.aggregate(), nil
}

func analyzeEngine(in *Input) (*engine, error) {
	v, err := in.validate()
	if err != nil {
		return nil, err
	}
	chain := v.moveByA[in.Query.Archive]

	e := &engine{v: v, in: in, chain: chain}

	chosen := make([]int, len(chain))
	if err := e.enumerate(0, chosen); err != nil {
		return nil, err
	}
	if len(e.results) == 0 {
		return nil, fmt.Errorf("no legal physical migration interpretation exists for archive %q", in.Query.Archive)
	}
	return e, nil
}

// enumerate 用递归 DFS 为每条不确定迁移指派严格递增的执行日。
// 进入冻结容器的候选日当场剪枝；固定迁移（from==to）只有一个候选日。
func (e *engine) enumerate(pos int, chosen []int) error {
	if len(e.results) >= e.v.cap {
		e.truncated = true
		return nil
	}
	if pos == len(e.chain) {
		tl, err := e.buildTimeline(chosen)
		if err != nil {
			return err
		}
		picks := append([]MovePick(nil), tl.picks...)
		e.results = append(e.results, interpretation{
			index:    len(e.results),
			picks:    picks,
			hash:     recipeHash(picks),
			timeline: tl,
			earliest: tl.earliestAllowed(),
		})
		return nil
	}
	m := e.chain[pos]
	prev := e.v.archive.storedOn
	if pos > 0 {
		prev = chosen[pos-1]
	}
	low := m.from
	if low <= prev {
		low = prev + 1 // 执行日必须严格递增，且不得早于入仓日
	}
	high := m.to
	// 给后续固定/不确定迁移留出严格递增的位置。
	if pos+1 < len(e.chain) && e.chain[pos+1].from-1 < high {
		high = e.chain[pos+1].from - 1
	}
	for day := low; day <= high; day++ {
		if e.v.frozen(m.target, day) {
			continue // 上诉冻结容器期间禁止迁入
		}
		chosen[pos] = day
		if err := e.enumerate(pos+1, chosen); err != nil {
			return err
		}
		if e.truncated {
			return nil
		}
	}
	return nil
}

// buildTimeline 把一组执行日展开成在驻段，并计算每段的保留期与跨仓约束。
func (e *engine) buildTimeline(days []int) (*timeline, error) {
	v := e.v
	tl := &timeline{
		holds:    v.holdByA[v.archive.id],
		appeals:  v.appealBy,
		horizon:  v.horizon,
		storedOn: v.archive.storedOn,
	}
	curContainer := v.archive.container
	segStart := v.archive.storedOn
	attached := false
	attachedEnd := 0

	flush := func(end int) {
		tl.segs = append(tl.segs, segment{
			container:   curContainer,
			from:        segStart,
			to:          end,
			retention:   v.retByID[curContainer],
			attached:    attached,
			attachedEnd: attachedEnd,
		})
	}

	for i, m := range e.chain {
		day := days[i]
		if m.source != curContainer {
			return nil, fmt.Errorf("move %q source %q does not match resident container %q",
				m.id, m.source, curContainer)
		}
		// 段区间含端点：迁移当天档案在目标容器，旧段止于前一天。
		flush(day - 1)
		tl.picks = append(tl.picks, MovePick{MoveID: m.id, Day: v.dateAt(day)})

		// 冻结中移交：源容器当天仍被冻结时，跨仓约束跟随档案带到新容器，
		// 直到该次上诉冻结自然结束（取当天命中的最晚上诉区间右端）。
		if v.frozen(m.source, day) {
			end := day
			for _, ap := range v.appealBy[m.source] {
				if ap.from <= day && day <= ap.to && ap.to > end {
					end = ap.to
				}
			}
			attached = true
			if end > attachedEnd {
				attachedEnd = end
			}
		}
		curContainer = m.target
		segStart = day
	}
	flush(v.horizon)
	return tl, nil
}

func (e *engine) aggregate() *Report {
	v, in := e.v, e.in
	rep := &Report{
		Archive:           in.Query.Archive,
		ProposedDate:      in.Query.ProposedDate,
		Interpretations:   len(e.results),
		Truncated:         e.truncated,
		InterpretationCap: v.cap,
	}

	hist := map[int]int{}
	noEarliest := 0
	allowedCount := 0
	var witness, counter *interpretation
	minEarliest, maxEarliest := -1, -1

	for i := range e.results {
		r := &e.results[i]
		if r.earliest >= 0 {
			hist[r.earliest]++
			if minEarliest < 0 || r.earliest < minEarliest {
				minEarliest = r.earliest
			}
			if r.earliest > maxEarliest {
				maxEarliest = r.earliest
			}
		} else {
			noEarliest++
		}
		ok := r.timeline.blockerAt(v.proposed) == nil
		if ok {
			allowedCount++
			if witness == nil {
				witness = r
			}
		} else if counter == nil {
			counter = r
		}
	}

	days := make([]int, 0, len(hist))
	for d := range hist {
		days = append(days, d)
	}
	sort.Ints(days)
	for _, d := range days {
		rep.EarliestAllowed = append(rep.EarliestAllowed, DateCount{Date: v.dateAt(d), Count: hist[d]})
	}
	if minEarliest >= 0 {
		rep.MinEarliest = v.dateAt(minEarliest)
		rep.MaxEarliest = v.dateAt(maxEarliest)
	}
	rep.NoEarliestCount = noEarliest

	switch {
	case allowedCount == len(e.results):
		rep.Verdict = VerdictAlways
	case allowedCount == 0:
		rep.Verdict = VerdictNever
	default:
		rep.Verdict = VerdictPartial
	}
	if witness != nil {
		rep.Witness = e.trace(witness)
	}
	if counter != nil {
		rep.Counterexample = e.trace(counter)
	}
	return rep
}

func (e *engine) trace(r *interpretation) *Trace {
	v := e.v
	tr := &Trace{
		InterpretationIndex: r.index,
		MoveAssignments:     r.picks,
		ProposedAllowed:     r.timeline.blockerAt(v.proposed) == nil,
		RecipeHash:          r.hash,
	}
	if r.earliest >= 0 {
		tr.EarliestAllowed = v.dateAt(r.earliest)
		if b := r.timeline.blockerAt(r.earliest - 1); b != nil && r.earliest > r.timeline.storedOn {
			tr.Blockers = append(tr.Blockers, Blocker{
				Day: v.dateAt(r.earliest - 1), Kind: b.kind, Ref: b.ref, Until: v.dateAt(b.until),
			})
		}
	} else {
		// 无可行日时给出 horizon 当天的阻塞原因，便于复算。
		if b := r.timeline.blockerAt(v.horizon); b != nil {
			tr.Blockers = append(tr.Blockers, Blocker{
				Day: v.dateAt(v.horizon), Kind: b.kind, Ref: b.ref, Until: v.dateAt(b.until),
			})
		}
	}
	// 提议日被阻塞时，必须在轨迹里直接给出可复算的阻塞原因（反例核心证据）。
	if !tr.ProposedAllowed {
		if b := r.timeline.blockerAt(v.proposed); b != nil {
			tr.Blockers = append(tr.Blockers, Blocker{
				Day: v.dateAt(v.proposed), Kind: b.kind, Ref: b.ref, Until: v.dateAt(b.until),
			})
		}
	}
	for _, s := range r.timeline.segs {
		tr.Segments = append(tr.Segments, SegTrace{
			Container:     s.container,
			From:          v.dateAt(s.from),
			To:            v.dateAt(s.to),
			RetentionDays: s.retention,
		})
	}
	// 最早日前一天可能恰好就是提议日，按（日期、类型、引用）去重。
	tr.Blockers = dedupeBlockers(tr.Blockers)
	return tr
}

func dedupeBlockers(in []Blocker) []Blocker {
	seen := map[Blocker]bool{}
	out := in[:0]
	for _, b := range in {
		if seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	return out
}

// recipeHash 对迁移指派做稳定哈希，使输出轨迹可被独立复算引用。
func recipeHash(picks []MovePick) string {
	h := sha256.New()
	for _, p := range picks {
		fmt.Fprintf(h, "%s=%s|", p.MoveID, p.Day)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

package fixture

import (
	"fmt"
	"sort"
)

// indexedHold 是校验后按整数日编码的持有令（无效回执的持有令已剔除）。
type indexedHold struct {
	id     string
	source string
	from   int
	to     int // 含端点；未解除时取 horizon
}

// indexedAppeal 是校验后的容器冻结区间。
type indexedAppeal struct {
	id        string
	container string
	from      int
	to        int
}

// indexedMove 是校验后的迁移窗口。
type indexedMove struct {
	id     string
	from   int
	to     int
	source string
	target string
}

// validated 是 Input 通过全部引用/日期校验后的内部形态。
type validated struct {
	epoch    Date
	horizon  int
	cap      int
	retByID  map[string]int
	holdByA  map[string][]indexedHold
	appealBy map[string][]indexedAppeal
	moveByA  map[string][]indexedMove
	archive  struct {
		id        string
		container string
		storedOn  int
	}
	proposed int
}

func (in *Input) validate() (*validated, error) {
	if !in.Synthetic {
		return nil, fmt.Errorf("refusing non-synthetic input: synthetic must be true")
	}
	if _, err := parseDay(in.Epoch); err != nil {
		return nil, err
	}
	horizon, err := in.dayIndex(in.Horizon)
	if err != nil {
		return nil, fmt.Errorf("horizon: %w", err)
	}
	if horizon < 0 {
		return nil, fmt.Errorf("horizon %q before epoch %q", in.Horizon, in.Epoch)
	}

	v := &validated{
		epoch:    in.Epoch,
		horizon:  horizon,
		cap:      in.MaxInterpretations,
		retByID:  map[string]int{},
		holdByA:  map[string][]indexedHold{},
		appealBy: map[string][]indexedAppeal{},
		moveByA:  map[string][]indexedMove{},
	}
	if v.cap <= 0 {
		v.cap = DefaultInterpretationCap
	}

	for _, c := range in.Containers {
		if c.ID == "" {
			return nil, fmt.Errorf("container with empty id")
		}
		if _, dup := v.retByID[c.ID]; dup {
			return nil, fmt.Errorf("duplicate container id %q", c.ID)
		}
		if c.Retention < 0 {
			return nil, fmt.Errorf("container %q has negative retention", c.ID)
		}
		v.retByID[c.ID] = c.Retention
	}

	archiveIDs := map[string]bool{}
	for _, a := range in.Archives {
		if a.ID == "" {
			return nil, fmt.Errorf("archive with empty id")
		}
		if archiveIDs[a.ID] {
			return nil, fmt.Errorf("duplicate archive id %q", a.ID)
		}
		archiveIDs[a.ID] = true
		if _, ok := v.retByID[a.Container]; !ok {
			return nil, fmt.Errorf("archive %q starts in unknown container %q", a.ID, a.Container)
		}
		stored, err := in.dayIndex(a.StoredOn)
		if err != nil {
			return nil, fmt.Errorf("archive %q storedOn: %w", a.ID, err)
		}
		if stored < 0 || stored > horizon {
			return nil, fmt.Errorf("archive %q storedOn outside [epoch,horizon]", a.ID)
		}
	}

	holdIDs := map[string]bool{}
	for _, h := range in.Holds {
		if h.ID == "" {
			return nil, fmt.Errorf("hold with empty id")
		}
		if holdIDs[h.ID] {
			return nil, fmt.Errorf("duplicate hold id %q", h.ID)
		}
		holdIDs[h.ID] = true
		if !archiveIDs[h.Archive] {
			return nil, fmt.Errorf("hold %q references unknown archive %q", h.ID, h.Archive)
		}
		if h.Source == "" {
			return nil, fmt.Errorf("hold %q has empty source", h.ID)
		}
		// 失效回执：持有令自始无效，直接剔除，不产生任何约束。
		if h.Receipt != nil && !h.Receipt.Valid {
			continue
		}
		from, err := in.dayIndex(h.IssuedOn)
		if err != nil {
			return nil, fmt.Errorf("hold %q issuedOn: %w", h.ID, err)
		}
		to := horizon
		if h.ReleasedOn != nil {
			to, err = in.dayIndex(*h.ReleasedOn)
			if err != nil {
				return nil, fmt.Errorf("hold %q releasedOn: %w", h.ID, err)
			}
			if to < from {
				return nil, fmt.Errorf("hold %q released before issued", h.ID)
			}
		}
		if from > horizon {
			continue
		}
		if from < 0 {
			from = 0
		}
		if to > horizon {
			to = horizon
		}
		v.holdByA[h.Archive] = append(v.holdByA[h.Archive], indexedHold{
			id: h.ID, source: h.Source, from: from, to: to,
		})
	}

	appealIDs := map[string]bool{}
	for _, ap := range in.Appeals {
		if ap.ID == "" {
			return nil, fmt.Errorf("appeal with empty id")
		}
		if appealIDs[ap.ID] {
			return nil, fmt.Errorf("duplicate appeal id %q", ap.ID)
		}
		appealIDs[ap.ID] = true
		if _, ok := v.retByID[ap.Container]; !ok {
			return nil, fmt.Errorf("appeal %q references unknown container %q", ap.ID, ap.Container)
		}
		from, err := in.dayIndex(ap.From)
		if err != nil {
			return nil, fmt.Errorf("appeal %q from: %w", ap.ID, err)
		}
		to, err := in.dayIndex(ap.To)
		if err != nil {
			return nil, fmt.Errorf("appeal %q to: %w", ap.ID, err)
		}
		if to < from {
			return nil, fmt.Errorf("appeal %q ends before it starts", ap.ID)
		}
		if from > horizon || to < 0 {
			continue
		}
		if from < 0 {
			from = 0
		}
		if to > horizon {
			to = horizon
		}
		v.appealBy[ap.Container] = append(v.appealBy[ap.Container], indexedAppeal{
			id: ap.ID, container: ap.Container, from: from, to: to,
		})
	}
	for c := range v.appealBy {
		sort.Slice(v.appealBy[c], func(i, j int) bool { return v.appealBy[c][i].from < v.appealBy[c][j].from })
	}

	moveIDs := map[string]bool{}
	for _, m := range in.Moves {
		if m.ID == "" {
			return nil, fmt.Errorf("move with empty id")
		}
		if moveIDs[m.ID] {
			return nil, fmt.Errorf("duplicate move id %q", m.ID)
		}
		moveIDs[m.ID] = true
		if !archiveIDs[m.Archive] {
			return nil, fmt.Errorf("move %q references unknown archive %q", m.ID, m.Archive)
		}
		if _, ok := v.retByID[m.Source]; !ok {
			return nil, fmt.Errorf("move %q references unknown source container %q", m.ID, m.Source)
		}
		if _, ok := v.retByID[m.Target]; !ok {
			return nil, fmt.Errorf("move %q references unknown target container %q", m.ID, m.Target)
		}
		if m.Source == m.Target {
			return nil, fmt.Errorf("move %q source and target are identical", m.ID)
		}
		from, err := in.dayIndex(m.From)
		if err != nil {
			return nil, fmt.Errorf("move %q from: %w", m.ID, err)
		}
		to, err := in.dayIndex(m.To)
		if err != nil {
			return nil, fmt.Errorf("move %q to: %w", m.ID, err)
		}
		if to < from {
			return nil, fmt.Errorf("move %q window ends before it starts", m.ID)
		}
		v.moveByA[m.Archive] = append(v.moveByA[m.Archive], indexedMove{
			id: m.ID, from: from, to: to, source: m.Source, target: m.Target,
		})
	}

	if !archiveIDs[in.Query.Archive] {
		return nil, fmt.Errorf("query references unknown archive %q", in.Query.Archive)
	}
	proposed, err := in.dayIndex(in.Query.ProposedDate)
	if err != nil {
		return nil, fmt.Errorf("query proposedDate: %w", err)
	}
	if proposed < 0 || proposed > horizon {
		return nil, fmt.Errorf("query proposedDate outside [epoch,horizon]")
	}
	v.proposed = proposed

	for _, a := range in.Archives {
		if a.ID != in.Query.Archive {
			continue
		}
		v.archive.id = a.ID
		v.archive.container = a.Container
		stored, _ := in.dayIndex(a.StoredOn)
		v.archive.storedOn = stored
	}

	// 只枚举被查询档案的迁移链：销毁判定只依赖该档案自身的在驻历史。
	chain := v.moveByA[in.Query.Archive]
	sort.SliceStable(chain, func(i, j int) bool {
		if chain[i].from != chain[j].from {
			return chain[i].from < chain[j].from
		}
		return chain[i].to < chain[j].to
	})
	// 窗口不得重叠，且必须能选出严格递增的执行日。
	for i := range chain {
		if chain[i].from < v.archive.storedOn {
			return nil, fmt.Errorf("move %q predates archive storage", chain[i].id)
		}
		if i > 0 && chain[i].from <= chain[i-1].to {
			return nil, fmt.Errorf("move windows %q and %q overlap; need strictly increasing execution days",
				chain[i-1].id, chain[i].id)
		}
	}
	v.moveByA[in.Query.Archive] = chain
	return v, nil
}

// frozen 报告容器 c 在第 day 日是否处于任一上诉冻结中。
func (v *validated) frozen(c string, day int) bool {
	for _, ap := range v.appealBy[c] {
		if ap.from <= day && day <= ap.to {
			return true
		}
		if ap.from > day {
			break
		}
	}
	return false
}

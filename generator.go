package fixture

import (
	"fmt"
)

// 本文件只生成确定性的合成输入，供规模实测与小例子复用；不读取任何外部数据。

// GeneratorTuning 控制合成时间线规模。
type GeneratorTuning struct {
	Epoch   Date
	Horizon Date
	// UncertainMoves 是不确定迁移条数；每条迁移窗口宽 WindowWidth 天。
	UncertainMoves int
	WindowWidth    int
	// Gap 是相邻迁移窗口之间的间隔天，保证窗口不重叠、执行日严格递增。
	Gap int
	// Cap 是解释枚举上限。
	Cap int
	// LongHoldUntilOffset 非零时，在基线末尾追加一条到该偏移日才解除的监管持有令，
	// 用于让最早允许日落入上诉重算时间段，确保规模实测真的触发逐日扫描。
	LongHoldUntilOffset int
}

// DefaultTuning 给出默认规模：10 条宽 3 天的不确定迁移 = 3^10 = 59049 个解释，
// 默认上限截断到 20000；实测时可调大上限或减少条数。
func DefaultTuning() GeneratorTuning {
	return GeneratorTuning{
		Epoch:          "2026-01-01",
		Horizon:        "2026-12-31",
		UncertainMoves: 10,
		WindowWidth:    3,
		Gap:            4,
		Cap:            DefaultInterpretationCap,
	}
}

// GenerateScaleInput 生成用于规模实测的合成输入：
// 档案 A1 在三个容器间做 UncertainMoves 次不确定往返迁移，
// 两个独立来源各发布一条已解除的持有令，不设上诉（上诉由测试插入）。
func GenerateScaleInput(t GeneratorTuning) (*Input, error) {
	if t.UncertainMoves <= 0 || t.WindowWidth <= 0 || t.Gap < 0 {
		return nil, fmt.Errorf("invalid generator tuning: %+v", t)
	}
	base, err := parseDay(t.Epoch)
	if err != nil {
		return nil, err
	}
	if _, err := parseDay(t.Horizon); err != nil {
		return nil, err
	}
	day := func(offset int) Date { return formatDay(base.AddDate(0, 0, offset)) }

	in := &Input{
		Synthetic:          true,
		Epoch:              t.Epoch,
		Horizon:            t.Horizon,
		MaxInterpretations: t.Cap,
		Containers: []Container{
			{ID: "C0", Retention: 7},
			{ID: "C1", Retention: 10},
			{ID: "C2", Retention: 5},
		},
		Archives: []Archive{{ID: "A1", Container: "C0", StoredOn: t.Epoch}},
		Holds: []Hold{
			{
				ID: "H-REG", Archive: "A1", Source: "regulator",
				IssuedOn: day(2), ReleasedOn: ptrDate(day(4)),
				Receipt: &Receipt{ID: "R-REG", Valid: true, RecordedOn: day(2)},
			},
			{
				ID: "H-COURT", Archive: "A1", Source: "court",
				IssuedOn: day(8), ReleasedOn: ptrDate(day(9)),
				Receipt: &Receipt{ID: "R-COURT", Valid: true, RecordedOn: day(8)},
			},
		},
		Query: Query{Archive: "A1", ProposedDate: day(60)},
	}
	if t.LongHoldUntilOffset > 0 {
		// 从入仓次日起持续覆盖，避免早期空窗让最早允许日落在上诉重算段之前。
		in.Holds = append(in.Holds, Hold{
			ID: "H-LONG", Archive: "A1", Source: "regulator",
			IssuedOn:   day(1),
			ReleasedOn: ptrDate(day(t.LongHoldUntilOffset)),
			Receipt:    &Receipt{ID: "R-LONG", Valid: true, RecordedOn: day(1)},
		})
	}

	cur := "C0"
	cursor := 12
	for i := 0; i < t.UncertainMoves; i++ {
		target := "C1"
		if i%2 == 1 {
			target = "C2"
		}
		in.Moves = append(in.Moves, Move{
			ID:      fmt.Sprintf("M%02d", i+1),
			Archive: "A1",
			From:    day(cursor),
			To:      day(cursor + t.WindowWidth - 1),
			Source:  cur,
			Target:  target,
		})
		cur = target
		cursor += t.WindowWidth + t.Gap
	}
	return in, nil
}

// AppealForScale 在第 n 条迁移（0 基）的窗口上插入一条针对其目标容器的临时上诉。
//
// coverDays<=0 时冻结整个迁移窗口（该迁移的全部候选日都不可迁入）；
// coverDays>0 时只冻结窗口前 coverDays 天，使部分解释失效、部分解释存活，
// 从而同时产生 invalidated 列表和实际需要重算的时间段。
func AppealForScale(in *Input, moveIndex int, coverDays int) (Appeal, error) {
	if moveIndex < 0 || moveIndex >= len(in.Moves) {
		return Appeal{}, fmt.Errorf("move index %d out of range", moveIndex)
	}
	m := in.Moves[moveIndex]
	from := m.From
	to := m.To
	if coverDays > 0 {
		base, err := parseDay(m.From)
		if err != nil {
			return Appeal{}, err
		}
		last := formatDay(base.AddDate(0, 0, coverDays-1))
		if d, err := parseDay(last); err == nil {
			if end, err2 := parseDay(m.To); err2 == nil && d.Before(end) {
				to = last
			}
		}
	}
	return Appeal{
		ID:        fmt.Sprintf("AP-INSERT-%d", moveIndex+1),
		Container: m.Target,
		From:      from,
		To:        to,
	}, nil
}

func ptrDate(d Date) *Date { return &d }

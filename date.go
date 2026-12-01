package fixture

import (
	"fmt"
	"time"
)

// dayIndex 把 ISO 日历日编码为相对输入 Epoch 的整数日。
// 统一转 UTC 后按 24h 整除，避免夏令时等时区偏移问题（合成时间线不涉及时区）。
func (in *Input) dayIndex(d Date) (int, error) {
	t, err := parseDay(d)
	if err != nil {
		return 0, err
	}
	base, err := parseDay(in.Epoch)
	if err != nil {
		return 0, fmt.Errorf("epoch: %w", err)
	}
	return int(t.Sub(base).Hours() / 24), nil
}

// dateAt 是 dayIndex 的逆运算。
func (in *Input) dateAt(idx int) Date {
	base, err := parseDay(in.Epoch)
	if err != nil {
		panic(err) // Epoch 已在 validate 阶段校验
	}
	return formatDay(base.AddDate(0, 0, idx))
}

// dateAt 的 validated 版本：校验通过后 Epoch 必然合法。
func (v *validated) dateAt(idx int) Date {
	base, err := parseDay(v.epoch)
	if err != nil {
		panic(err)
	}
	return formatDay(base.AddDate(0, 0, idx))
}

// dayIndex 的 validated 版本。
func (v *validated) dayIndex(d Date) (int, error) {
	t, err := parseDay(d)
	if err != nil {
		return 0, err
	}
	base, err := parseDay(v.epoch)
	if err != nil {
		return 0, fmt.Errorf("epoch: %w", err)
	}
	return int(t.Sub(base).Hours() / 24), nil
}

func parseDay(d Date) (time.Time, error) {
	if len(d) != 10 || d[4] != '-' || d[7] != '-' {
		return time.Time{}, fmt.Errorf("invalid date %q, want YYYY-MM-DD", string(d))
	}
	t, err := time.Parse("2006-01-02", string(d))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: %w", string(d), err)
	}
	return t.UTC(), nil
}

func formatDay(t time.Time) Date {
	return Date(t.UTC().Format("2006-01-02"))
}

// 命令行离线验证器：只读取本地合成 JSON，不发起任何网络请求。
//
// 用法：
//
//	validator check <input.json>
//	    枚举所有合法物理迁移解释，输出裁决报告（JSON）。
//	validator recompute <input.json> --container C --from YYYY-MM-DD --to YYYY-MM-DD [--id ID]
//	    在输入上插入一条临时上诉，输出失效解释、实际重算时间段与全量交叉核对结果。
//	validator gen --moves N [--width W] [--gap G] [--cap N] [--long-hold DAYS] [--out file]
//	    生成确定性合成输入。
//	validator bench [--moves N] [--cover DAYS]
//	    规模实测：生成合成时间线，插入一条上诉并对比全量/增量耗时。
//	validator demo [testdata 目录]
//	    依次跑内置小例子，打印每个例子的一行摘要。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	fixture "example.invalid/fixture46501"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "check":
		err = cmdCheck(os.Args[2:])
	case "recompute":
		err = cmdRecompute(os.Args[2:])
	case "gen":
		err = cmdGen(os.Args[2:])
	case "bench":
		err = cmdBench(os.Args[2:])
	case "demo":
		err = cmdDemo(os.Args[2:])
	case "-h", "--help", "help":
		usage()
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `offline synthetic timeline validator (stdlib only)

  check <input.json>
  recompute <input.json> --container C --from YYYY-MM-DD --to YYYY-MM-DD [--id ID]
  gen --moves N [--width W] [--gap G] [--cap N] [--long-hold DAYS] [--out file]
  bench [--moves N] [--cover DAYS]
  demo [testdata-dir]
`)
}

func readInput(path string) (*fixture.Input, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var in fixture.Input
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &in, nil
}

// reorderFlags 把位置参数移到所有标志之后，使文件路径与标志的书写顺序可互换。
// 标准库 flag 包遇到第一个非标志参数即停止解析，这里在解析前做一次重排。
func reorderFlags(fs *flag.FlagSet, args []string) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			positional = append(positional, a)
			continue
		}
		name := a
		eq := strings.IndexByte(a, '=')
		if eq >= 0 {
			name = a[:eq]
		}
		flags = append(flags, a)
		f := fs.Lookup(strings.TrimLeft(name, "-"))
		// 非布尔标志且不是 --name=value 形式时，下一个 token 是它的值。
		if f != nil && eq < 0 && !isBoolFlag(f) && i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	return append(flags, positional...)
}

func isBoolFlag(f *flag.Flag) bool {
	if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
		return bf.IsBoolFlag()
	}
	return false
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("check requires exactly one input file")
	}
	in, err := readInput(fs.Arg(0))
	if err != nil {
		return err
	}
	rep, err := fixture.Analyze(in)
	if err != nil {
		return err
	}
	return writeJSON(rep)
}

func cmdRecompute(args []string) error {
	fs := flag.NewFlagSet("recompute", flag.ContinueOnError)
	container := fs.String("container", "", "container frozen by the inserted appeal")
	from := fs.String("from", "", "freeze start YYYY-MM-DD (inclusive)")
	to := fs.String("to", "", "freeze end YYYY-MM-DD (inclusive)")
	id := fs.String("id", "AP-CLI-INSERT", "appeal id")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	if fs.NArg() != 1 || *container == "" || *from == "" || *to == "" {
		return fmt.Errorf("recompute requires an input file and --container/--from/--to")
	}
	in, err := readInput(fs.Arg(0))
	if err != nil {
		return err
	}
	rep, err := fixture.InsertAppealRecompute(in, fixture.Appeal{
		ID: *id, Container: *container,
		From: fixture.Date(*from), To: fixture.Date(*to),
	})
	if err != nil {
		return err
	}
	return writeJSON(rep)
}

func cmdGen(args []string) error {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	moves := fs.Int("moves", 8, "number of uncertain moves")
	width := fs.Int("width", 3, "uncertainty window width in days")
	gap := fs.Int("gap", 4, "gap between move windows")
	capN := fs.Int("cap", fixture.DefaultInterpretationCap, "interpretation cap")
	longHold := fs.Int("long-hold", 0, "if >0, add a regulator hold released at this day offset")
	out := fs.String("out", "", "output file (default stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	t := fixture.DefaultTuning()
	t.UncertainMoves = *moves
	t.WindowWidth = *width
	t.Gap = *gap
	t.Cap = *capN
	t.LongHoldUntilOffset = *longHold
	in, err := fixture.GenerateScaleInput(t)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = os.Stdout.Write(append(data, '\n'))
		return err
	}
	return os.WriteFile(*out, append(data, '\n'), 0o644)
}

func cmdBench(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	moves := fs.Int("moves", 8, "number of uncertain moves (3^N interpretations)")
	cover := fs.Int("cover", 2, "frozen days inside the probed move window")
	if err := fs.Parse(args); err != nil {
		return err
	}
	t := fixture.DefaultTuning()
	t.UncertainMoves = *moves
	t.Cap = 1000000
	t.LongHoldUntilOffset = 80
	in, err := fixture.GenerateScaleInput(t)
	if err != nil {
		return err
	}
	appeal, err := fixture.AppealForScale(in, (*moves)/2, *cover)
	if err != nil {
		return err
	}

	t0 := time.Now()
	base, err := fixture.Analyze(in)
	if err != nil {
		return err
	}
	fullAnalyze := time.Since(t0)

	rep, err := fixture.InsertAppealRecompute(in, appeal)
	if err != nil {
		return err
	}

	out := map[string]any{
		"moves":                    *moves,
		"totalInterpretations":     base.Interpretations,
		"insertedAppeal":           appeal,
		"invalidated":              len(rep.Invalidated),
		"surviving":                rep.Surviving,
		"unionRecomputeRange":      rep.UnionRecomputeRange,
		"fullRecomputeMicros":      rep.FullRecomputeMicros,
		"incrementalMicros":        rep.IncrementalMicros,
		"scanIncrementalMicros":    rep.ScanIncrementalMicros,
		"scanFullEquivalentMicros": rep.ScanFullEquivalentMicros,
		"baselineAnalyzeMicros":    fullAnalyze.Microseconds(),
		"scannedDaysSaved":         rep.ScannedDaysSaved,
		"crossCheckOK":             rep.CrossCheckOK,
		"oldVerdict":               rep.OldVerdict,
		"newVerdict":               rep.NewVerdict,
	}
	return writeJSON(out)
}

func cmdDemo(args []string) error {
	dir := "testdata"
	if len(args) == 1 {
		dir = args[0]
	}
	matches, err := filepath.Glob(filepath.Join(dir, "ex*.json"))
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		return fmt.Errorf("no example files under %s", dir)
	}
	for _, p := range matches {
		in, err := readInput(p)
		if err != nil {
			return err
		}
		rep, err := fixture.Analyze(in)
		if err != nil {
			fmt.Printf("%-28s ERROR %v\n", filepath.Base(p), err)
			continue
		}
		fmt.Printf("%-28s interp=%-5d verdict=%-15s earliest=%s..%s\n",
			filepath.Base(p), rep.Interpretations, rep.Verdict, rep.MinEarliest, rep.MaxEarliest)
	}
	return nil
}

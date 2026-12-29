package main

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

func findBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Errorf("no visible bounds for %q", label)
	}
	return r
}

func containsBounds(outer, inner ui.Rect) bool {
	return inner.W > 0 && inner.H > 0 && inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

func TestTradingDialogsScrollAtSmallHeight(t *testing.T) {
	for _, name := range []string{"strategy", "replay"} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			a.bars = readmeBars(400, 3_600_000)
			panelLabel, tradeLabel, footerLabel := "策略回测", "", "参数设置"
			if name == "strategy" {
				kind, _ := kindOf("strat_ma_cross")
				a.addIndicator(kind)
				a.stratOpen = true
			} else {
				a.cutAt(300)
				a.replay.sim.open("", 1, 1, 12345, 1000)
				a.replay.sim.closeAll("", 0, 13000, 2000, exitManual)
				a.replay.sim.ReportOpen = true
				panelLabel, tradeLabel, footerLabel = "回放交易统计", a.commaPrice(a.symbol, 12345), "重置模拟账户"
			}
			tt := newTester(a, true)
			tt.Resize(1320, 472) // 440, and the strip of tabs above
			tt.Frame()
			tt.Frame()
			if name == "strategy" { // the newest trade is the list's first
				trades := a.activeStrategyResult().res.Trades
				tradeLabel = lang.F("跳转到第 %d 笔交易", trades[len(trades)-1].ID)
			}
			panel := findBounds(t, tt, panelLabel)
			footer := findBounds(t, tt, footerLabel)
			if panel.H > 424 || !containsBounds(panel, footer) {
				t.Errorf("footer %v is outside the 440px window's capped panel %v", footer, panel)
			}
			// As far as the first trade is below the pointer: the fonts set
			// how far that is, a few DIPs more on Windows than on macOS.
			below := findBounds(t, tt, tradeLabel)
			tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+140), 0, below.Y-(panel.Y+140), false, 0)
			tt.Advance(time.Second)
			if trade, ok := tt.Find(tradeLabel); !ok || !containsBounds(panel, trade) || trade.Y+trade.H > footer.Y {
				t.Errorf("wheel did not reveal the first trade above the footer: %v", trade)
			}
			if got, _ := tt.Find(footerLabel); got != footer {
				t.Errorf("footer moved from %v to %v while scrolling", footer, got)
			}
		})
	}
}

func TestStrategyTesterUI(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Alt+B with no strategies opens clean empty state with one-click strategy buttons.
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen || !a.modalOpen() {
		t.Fatalf("Alt+B did not open Strategy Tester: stratOpen=%v modalOpen=%v", a.stratOpen, a.modalOpen())
	}
	for _, want := range []string{"策略回测", "当前图表还没有回测策略", "添加双均线交叉策略", "添加超级趋势策略"} {
		if !tt.HasText(want) {
			t.Errorf("empty Strategy Tester missing %q in %v", want, tt.Texts())
		}
	}
	// One-click add from empty state immediately adds the strategy and shows the report.
	click(t, tt, "添加双均线交叉策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("empty state add failed: %+v", a.indicators)
	}
	if !tt.HasText("净利润") || !tt.HasText("成交明细") {
		t.Fatalf("Strategy Tester did not transition to report after one-click add: %v", tt.Texts())
	}
	click(t, tt, "关闭")
	if a.stratOpen || a.modalOpen() {
		t.Fatal("Strategy Tester stayed open after 关闭")
	}
	a.deleteIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()

	// 2. Add "双均线交叉策略" via the "指标" dialog under the new "策略" category.
	click(t, tt, "指标")
	for _, want := range []string{"策略", "双均线交叉策略", "超级趋势策略"} {
		if !tt.HasText(want) {
			t.Errorf("Indicators dialog missing %q in %v", want, tt.Texts())
		}
	}
	click(t, tt, "添加 EMA Cross")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("expected strat_ma_cross on chart, got %+v", a.indicators)
	}
	ind := &a.indicators[0]
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil || s.vm.Strategy == nil {
		t.Fatalf("strategy did not execute cleanly: series=%+v", s)
	}
	res := s.vm.Strategy
	if res.TotalTrades < 2 || len(res.EquityCurve) != len(a.bars) {
		t.Fatalf("unexpected backtest output: trades=%d curve=%d bars=%d", res.TotalTrades, len(res.EquityCurve), len(a.bars))
	}

	// Verify chart canvas renders execution markers (green/red triangles & trade connectors) in the visible range.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	from, to := a.view.span(a.plotW, len(a.bars))
	visibleEntries := 0
	markerInk := 0
	for _, tr := range res.Trades {
		if tr.EntryBar >= from && tr.EntryBar <= to {
			visibleEntries++
			x := chartLeft(a) + a.view.x(tr.EntryBar, a.plotW, len(a.bars))
			var box ui.Rect
			var col mygostyle.Color
			if tr.Side > 0 {
				y := chartTop(a) + a.shown.y(a.bars[tr.EntryBar].L, a.axis)
				box = ui.Rect{X: x - 10, Y: y, W: 20, H: 20}
				col = k.up
			} else {
				y := chartTop(a) + a.shown.y(a.bars[tr.EntryBar].H, a.axis)
				box = ui.Rect{X: x - 10, Y: y - 20, W: 20, H: 20}
				col = k.down
			}
			markerInk += inkIn(tt, box, col)
		}
	}
	if visibleEntries == 0 {
		t.Fatalf("expected visible strategy entries in [%d..%d], trades=%+v", from, to, res.Trades)
	}
	if markerInk < 25 {
		t.Fatalf("expected visible strategy execution triangle pixels, found only %d across %d entries", markerInk, visibleEntries)
	}
	shot(t, tt, "strategy-chart-dark")

	// 3. Verify legend shows clickable backtest return pill and clicking it opens Strategy Tester modal.
	wantPill := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	if !tt.HasText(wantPill) {
		t.Fatalf("legend missing backtest return pill %q in %v", wantPill, tt.Texts())
	}
	click(t, tt, "EMA Cross 策略回测")
	if !a.stratOpen || !a.modalOpen() {
		t.Fatal("clicking legend return pill did not open Strategy Tester")
	}

	// Verify all 8 KPI cards, equity curve canvas pixels, and trade rows, newest first.
	newest := res.Trades[len(res.Trades)-1]
	for _, want := range []string{"策略回测", "净利润", "胜率", "盈亏比", "最大回撤", "夏普比率", "总成交", "平均盈利", "平均亏损", "资金曲线与回撤", "成交明细", "回测区间", "最近30天", "最近60天", "最近180天", "最近1年", "开始日期", "结束日期", "时间", "方向", "信号", "开仓价", "平仓价", "收益率", "净盈亏", strategyTradeTime(newest, time.Local), a.commaPrice(a.symbol, newest.Entry)} {
		if !tt.HasText(want) {
			t.Errorf("Strategy Tester modal missing %q in %v", want, tt.Texts())
		}
	}
	panelR, ok := tt.Find("策略回测")
	if !ok {
		t.Fatal("could not find Strategy Tester panel")
	}
	curveCol := k.up
	if res.NetProfit < 0 {
		curveCol = k.down
	}
	curveArea := ui.Rect{X: panelR.X + 20, Y: panelR.Y + 230, W: panelR.W - 40, H: 185}
	curvePx := countPixels(tt.Image(), curveArea, func(p color.RGBA) bool { return near8(p, curveCol, 70) })
	if curvePx < 200 {
		t.Fatalf("expected colored equity curve in Strategy Tester, found only %d pixels in %+v", curvePx, curveArea)
	}
	// Presets resolve to dates from the newest loaded bar and can be switched.
	click(t, tt, "最近30天")
	tt.Frame()
	tt.Frame()
	if a.stratRange.Preset != "30d" || a.stratRange.From == "" || a.stratRange.To == "" {
		t.Fatalf("30-day preset not applied: %+v", a.stratRange)
	}
	click(t, tt, "最近1年")
	tt.Frame()
	tt.Frame()
	if a.stratRange.Preset != "1y" || a.stratRange.From == "" {
		t.Fatalf("1-year preset not applied: %+v", a.stratRange)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "strategy-tester-dark")

	// 4. Clicking a trade row jumps the chart view to that trade's EntryBar and closes the dialog.
	click(t, tt, lang.F("跳转到第 %d 笔交易", newest.ID))
	if a.stratOpen {
		t.Fatal("clicking trade row did not close Strategy Tester")
	}
	centerBar := a.view.index(a.plotW/2, a.plotW, len(a.bars))
	if math.Abs(float64(centerBar)-float64(newest.EntryBar)) > 2.5 {
		t.Fatalf("chart did not jump to the newest trade's entry bar %d: centerBar=%.1f", newest.EntryBar, centerBar)
	}

	// 5. Verify multi-strategy tab switching works.
	stKind, _ := kindOf("strat_supertrend")
	a.addIndicator(stKind)
	tt.Frame()
	tt.Frame()
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen {
		t.Fatal("Alt+B failed with multiple strategies")
	}
	click(t, tt, "超级趋势策略")
	if a.stratID != a.indicators[1].ID {
		t.Fatalf("tab click did not switch to SuperTrend strategy: stratID=%d want=%d", a.stratID, a.indicators[1].ID)
	}
	click(t, tt, "关闭")

	// 6. Verify English mode renders zero Chinese across empty state, chart pill, and Strategy Tester modal.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := testApp()
	aEn.bars = readmeBars(400, 3_600_000)
	aEn.set.DrawTools = false
	ttEn := newTester(aEn, false)
	noChinese := func(where string) {
		t.Helper()
		ttEn.Frame()
		ttEn.Frame()
		for _, txt := range ttEn.Texts() {
			if han(txt) {
				t.Errorf("English %s showed Chinese: %q", where, txt)
			}
		}
	}
	press(ttEn, ui.Alt, ui.KeyB)
	noChinese("empty strategy tester")
	click(t, ttEn, "Add EMA Cross strategy")
	noChinese("populated strategy tester")
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "strategy-tester-light-en")
	click(t, ttEn, "Close")
	noChinese("chart with strategy legend pill")
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "strategy-chart-light-en")
}

func TestStrategySuperTrendEndToEnd(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Add "超级趋势策略" from the empty Strategy Tester modal.
	press(tt, ui.Alt, ui.KeyB)
	if !a.stratOpen {
		t.Fatal("Alt+B did not open Strategy Tester")
	}
	click(t, tt, "添加超级趋势策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_supertrend" {
		t.Fatalf("expected strat_supertrend on chart, got %+v", a.indicators)
	}
	ind := &a.indicators[0]
	s := a.seriesFor(ind)
	if s == nil || s.vm == nil || s.vm.Err != nil || s.vm.Strategy == nil {
		t.Fatalf("SuperTrend strategy did not execute cleanly: series=%+v", s)
	}
	res := s.vm.Strategy
	if res.TotalTrades < 2 || len(res.EquityCurve) != len(a.bars) {
		t.Fatalf("expected non-zero SuperTrend trades across reversals: trades=%d curve=%d bars=%d", res.TotalTrades, len(res.EquityCurve), len(a.bars))
	}

	// 2. Verify Strategy Tester modal renders KPI cards, equity curve pixels, and SuperTrend trade rows.
	newest := res.Trades[len(res.Trades)-1]
	for _, want := range []string{
		"策略回测", "净利润", "胜率", "盈亏比", "最大回撤", "夏普比率", "总成交", "平均盈利", "平均亏损",
		"资金曲线与回撤", "成交明细",
		strategySignalText(newest),
		a.commaPrice(a.symbol, newest.Entry),
		a.commaPrice(a.symbol, newest.Exit),
	} {
		if !tt.HasText(want) {
			t.Errorf("SuperTrend Strategy Tester missing %q in %v", want, tt.Texts())
		}
	}
	panelR, ok := tt.Find("策略回测")
	if !ok {
		t.Fatal("could not find Strategy Tester panel")
	}
	curveCol := k.up
	if res.NetProfit < 0 {
		curveCol = k.down
	}
	curveArea := ui.Rect{X: panelR.X + 20, Y: panelR.Y + 230, W: panelR.W - 40, H: 185}
	if px := countPixels(tt.Image(), curveArea, func(p color.RGBA) bool { return near8(p, curveCol, 70) }); px < 200 {
		t.Fatalf("expected colored equity curve for SuperTrend, found only %d pixels", px)
	}

	// 3. Click the newest trade's row to jump the chart to its EntryBar and close the modal.
	click(t, tt, lang.F("跳转到第 %d 笔交易", newest.ID))
	if a.stratOpen {
		t.Fatal("clicking SuperTrend trade row did not close Strategy Tester")
	}
	centerBar := a.view.index(a.plotW/2, a.plotW, len(a.bars))
	if math.Abs(float64(centerBar)-float64(newest.EntryBar)) > 2.5 {
		t.Fatalf("chart did not jump to the newest SuperTrend trade's entry bar %d: centerBar=%.1f", newest.EntryBar, centerBar)
	}

	// 4. Verify chart legend displays the SuperTrend backtest return pill.
	wantPill := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	if !tt.HasText(wantPill) {
		t.Fatalf("legend missing SuperTrend backtest pill %q in %v", wantPill, tt.Texts())
	}
}

// The report's date filter reruns the strategy on a subset of bars instead of
// merely hiding rows, so KPIs, the equity curve and the trade list agree.
func TestStrategyRangeRerunsBacktest(t *testing.T) {
	a := testApp()
	a.bars = fakeBars(500, 86_400_000) // 500 daily bars
	a.interval = "1d"
	kind, _ := kindOf("strat_ma_cross")
	a.addIndicator(kind)
	entries := a.strategyEntries()
	if len(entries) == 0 {
		t.Fatal("no strategy entry")
	}
	e := entries[0]
	a.stratRange = strategyRangeState{}

	from, to, ok := a.strategyRangeBounds(a.bars)
	if !ok || a.stratRange.Preset != "1y" {
		t.Fatalf("default range = %+v ok=%v", a.stratRange, ok)
	}
	year := a.strategyRangedResult(e, from, to)

	a.stratRange.Preset = "30d"
	a.stratRange.From, a.stratRange.To = "", ""
	a.stratRange.seenFrom, a.stratRange.seenTo = "", ""
	from, to, ok = a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatal("30-day range did not resolve")
	}
	month := a.strategyRangedResult(e, from, to)
	if year == nil || month == nil {
		t.Fatalf("missing ranged results: year=%+v month=%+v", year, month)
	}
	if month.TotalTrades >= year.TotalTrades || len(month.EquityCurve) >= len(year.EquityCurve) {
		t.Fatalf("30-day range did not narrow the backtest: month=%d/%d year=%d/%d",
			month.TotalTrades, len(month.EquityCurve), year.TotalTrades, len(year.EquityCurve))
	}

	a.stratRange.Preset, a.stratRange.From, a.stratRange.To = "custom", "bad-date", "2026-01-01"
	if _, _, ok := a.strategyRangeBounds(a.bars); ok {
		t.Fatal("invalid custom dates were accepted")
	}
}

// A typed date means the local day the trade table shows, not the UTC one:
// in UTC+8, 2026-12-01 starts at 16:00 UTC the day before.
func TestStrategyRangeUsesLocalDays(t *testing.T) {
	a := testApp()
	a.stratRange = strategyRangeState{Preset: "custom", From: "2026-12-01", To: "2026-12-01"}
	from, to, ok := a.strategyRangeIn(a.bars, time.FixedZone("UTC+8", 8*3600))
	if !ok {
		t.Fatalf("custom range refused: %q", a.stratRange.invalid)
	}
	start := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	if !from.Equal(start) || !to.Equal(start.Add(24*time.Hour-time.Millisecond)) {
		t.Fatalf("range = %v .. %v, want the local day from %v", from.UTC(), to.UTC(), start)
	}
}

// The report's trades, its dates and its workbook tell time in the chart's
// zone, whatever the machine's is, and follow it when it changes.
func TestStrategyReportUsesChartZone(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.stratID, a.stratOpen = a.indicators[0].ID, true
	a.stratRange.Preset = "30d"
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) { saved = data; return name, nil }
	tt := newTester(a, true)
	for _, zone := range []string{"Asia/Tokyo", "America/New_York", "UTC"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		a.set.Chart.Zone = zone
		a.publishUI()
		tt.Frame()
		res := a.activeStrategyResult().res
		if len(res.Trades) == 0 {
			t.Fatal("no trades to tell the time of")
		}
		at := func(ms int64, layout string) string { return time.UnixMilli(ms).In(loc).Format(layout) }
		tr, newest := res.Trades[0], res.Trades[len(res.Trades)-1] // the workbook goes from the oldest, the list from the newest
		if want := at(newest.EntryTime, "2006-01-02 15:04"); !tt.HasExactText(want) {
			t.Errorf("%s: the trade list has no %q in %q", zone, want, tt.Texts())
		}
		if want := at(a.bars[len(a.bars)-1].T, strategyDateLayout); a.stratRange.To != want {
			t.Errorf("%s: the range ends %s, want %s", zone, a.stratRange.To, want)
		}

		click(t, tt, "导出 Excel")
		trades, signals, inputs := readXLSXSheet(t, saved, 2), readXLSXSheet(t, saved, 3), readXLSXSheet(t, saved, 5)
		const second = "2006-01-02 15:04:05"
		for _, c := range []struct{ name, got, want string }{
			{"entry", trades["D2"].text, at(tr.EntryTime, second)},
			{"exit", trades["E2"].text, at(tr.ExitTime, second)},
			{"signal", signals["B2"].text, at(res.Signals[0].Time, second)},
			{"dates", inputs["B5"].text, at(a.bars[0].T, strategyDateLayout) + " ~ " + at(a.bars[len(a.bars)-1].T, strategyDateLayout)},
		} {
			if c.got != c.want {
				t.Errorf("%s: the workbook's %s is %q, want %q", zone, c.name, c.got, c.want)
			}
		}
	}
}

// The backtest window's picker lists every strategy even when the chart is
// empty; choosing one adds it, reruns the report and can apply it to live.
func TestStrategyPickerBacktestAndApply(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.stratOpen = true
	tt := newTester(a, true)
	if !tt.HasText("选择策略回测") {
		t.Fatalf("backtest picker missing: %v", tt.Texts())
	}
	click(t, tt, "选择策略回测")
	for _, want := range []string{"添加 · 双均线交叉策略", "添加 · 超级趋势策略", "添加 · 趋势跟踪策略"} {
		if !tt.HasText(want) {
			t.Fatalf("strategy menu missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "backtest-strategy-picker")
	click(t, tt, "添加 · 趋势跟踪策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_trend" {
		t.Fatalf("picked strategy not added: %+v", a.indicators)
	}
	if a.stratID != a.indicators[0].ID {
		t.Fatalf("report bound ind=%d, want %d", a.stratID, a.indicators[0].ID)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("净利润") || !tt.HasText("成交明细") {
		t.Fatalf("new strategy did not rerun the backtest: %v", tt.Texts())
	}
	click(t, tt, "应用到实盘")
	if !a.autoState().Dialog || a.set.AutoTrade.IndID != a.indicators[0].ID {
		t.Fatalf("apply to live bound ind=%d dialog=%v", a.set.AutoTrade.IndID, a.autoState().Dialog)
	}
}

// Switching strategies from the report reruns with the new script.
func TestStrategyPickerSwitchBacktest(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.addIndicator(kindOfMust(t, "strat_supertrend"))
	a.stratID, a.stratOpen = a.indicators[1].ID, true
	tt := newTester(a, true)
	click(t, tt, "选择策略回测")
	// Already added strategies are listed by name, not as "添加 · …".
	for _, want := range []string{"双均线交叉策略", "超级趋势策略"} {
		if !tt.HasText(want) {
			t.Fatalf("menu missing chart strategy %q: %v", want, tt.Texts())
		}
	}
	click(t, tt, "双均线交叉策略")
	if a.stratID != a.indicators[0].ID {
		t.Fatalf("report did not switch: ind=%d, want %d", a.stratID, a.indicators[0].ID)
	}
	if len(a.indicators) != 2 {
		t.Fatalf("switching added a duplicate: %+v", a.indicators)
	}
}

// A capital typed in the strategy's settings is what its report starts from:
// the head, the result and the exported inputs, before its first trade too.
func TestStrategyReportCapitalInput(t *testing.T) {
	a := savedApp(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cap.pine"), `//@version=6
strategy("Cap", initial_capital = input.float(1000, "Capital"), default_qty_type = strategy.fixed)
if bar_index == 5
    strategy.entry("L", strategy.long)
if bar_index == 9
    strategy.close_all()
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.bars = readmeBars(40, 3_600_000)
	a.addIndicator(customs["pine:cap"])
	ind := findInd(a, "pine:cap")
	tt := newTester(a, true)
	for _, c := range []struct {
		capital float64
		text    string
	}{{1000, "$1,000"}, {250, "$250"}} {
		a.stratOpen = false // as the settings close it
		a.publishUI()
		tt.Frame()
		ind.Params[0] = c.capital
		a.stratID, a.stratOpen = ind.ID, true
		a.refreshIndicator()
		a.publishUI()
		tt.Frame()
		tt.Frame()
		if want := lang.F("初始资金 %s · 手续费 %s", c.text, "0%"); !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
		r := a.activeStrategyResult()
		if r.res.InitialCapital != c.capital || len(r.res.Trades) != 1 || math.Abs(r.res.NetProfitPct-r.res.NetProfit/c.capital*100) > 1e-9 {
			t.Errorf("capital %v: %+v", c.capital, r.res)
		}
	}
}

// A value a script works out from its inputs is a row of their group in the
// settings, after them, with one the script adds last too: it follows them and
// has no control of its own. A fixed text stays out.
func TestSettingsShowLiveInput(t *testing.T) {
	a := savedApp(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "size.pine"), `//@version=6
strategy("Size", initial_capital = input.float(1000, "Capital", group = "Money"), default_qty_type = strategy.fixed)
risk = input.float(10, "Risk", group = "Money")
other = input.int(3, "Other", group = "Rest")
input.text_area("only a note", "Note", group = "Money")
input.text_area(str.tostring(strategy.initial_capital * risk / 100) + " lots", "Volume", group = "Money")
late = input.bool(true, "Late", group = "Money")
plot(close)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.bars = readmeBars(40, 3_600_000)
	a.addIndicator(customs["pine:size"])
	ind := findInd(a, "pine:size")
	tt := newTester(a, true)
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("100 lots") || tt.HasText("only a note") {
		t.Fatalf("texts %q", tt.Texts())
	}
	risk, late, volume, other := findBounds(t, tt, "Risk"), findBounds(t, tt, "Late"), findBounds(t, tt, "Volume"), findBounds(t, tt, "Other")
	if risk.Y >= late.Y || late.Y >= volume.Y || volume.Y >= other.Y {
		t.Errorf("want Risk %v, Late %v, Volume %v and Other %v down the page", risk.Y, late.Y, volume.Y, other.Y)
	}
	for _, e := range tt.AccessAll() {
		if e.Focusable && strings.Contains(e.Name, "Volume") {
			t.Errorf("Volume can be set: %+v", e)
		}
	}
	ind.Params[0], ind.Params[1] = 500, 20
	a.refreshIndicator()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("100 lots") {
		t.Errorf("500 at 20%%: texts %q", tt.Texts())
	}
	ind.Params[1] = 4
	a.refreshIndicator()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("20 lots") || tt.HasText("100 lots") {
		t.Errorf("500 at 4%%: texts %q", tt.Texts())
	}
}

// Over the report's equity curve the pointer reads the account on the bar
// under it, which a curve of more bars than pixels still finds.
func TestStrategyCurveHover(t *testing.T) {
	for _, c := range []struct{ i, points, n, want int }{{0, 5, 5, 0}, {4, 5, 5, 4}, {0, 4, 10, 1}, {3, 4, 10, 9}, {699, 700, 1000, 999}} {
		if got := strategyCurveBar(c.i, c.points, c.n); got != c.want {
			t.Errorf("point %d of %d over %d bars is bar %d, want %d", c.i, c.points, c.n, got, c.want)
		}
	}
	bars := readmeBars(6, 3_600_000)
	res := &pine.StrategyResult{InitialCapital: 100, FirstBar: 2, EquityCurve: []float64{100, 150.5, 120.4, 90}}
	when, equity, under := strategyCurveTip(res, bars, 2, 20, time.UTC)
	if when != time.UnixMilli(bars[4].T).UTC().Format("2006-01-02 15:04") || equity != lang.F("账户权益 %s", "$120.40")+" (+20.4%)" || under != lang.F("回撤 %s", "-20.0%") {
		t.Errorf("read %q, %q, %q", when, equity, under)
	}

	t.Cleanup(func() { lang.Set("") })
	lang.Set("vi")
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.stratID, a.stratOpen = a.indicators[0].ID, true
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	var box ui.Rect
	for _, e := range tt.AccessAll() { // the curve, not the title over it
		if e.Name == "Đường vốn và drawdown" && e.Bounds.H > 100 {
			box = e.Bounds
		}
	}
	if box.H == 0 {
		t.Fatal("no equity curve")
	}
	label := func(p color.RGBA) bool { return near8(p, chartPalette(true, &a.set.Chart).label, 1) }
	count := func() int { return countPixels(tt.Image(), box, label) }
	before := count()
	for _, at := range []float32{0.3, 0.88} { // the second has no room at its right
		tt.MoveTo(ui.Point{X: box.X + box.W*at, Y: box.Y + box.H/2})
		tt.Frame()
		if shown := count(); shown < before+2000 {
			t.Errorf("at %v of the curve %d pixels of its label, %d without", at, shown, before)
		}
		shot(t, tt, fmt.Sprintf("strategy-curve-hover-%v", at))
	}
	tt.MoveTo(ui.Point{X: box.X + 40, Y: box.Y - 60})
	tt.Frame()
	if after := count(); after != before {
		t.Errorf("the label stays once the pointer leaves: %d pixels, %d before", after, before)
	}
}

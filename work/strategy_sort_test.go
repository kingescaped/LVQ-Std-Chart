package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// The report lists the newest trade first, and a click on a column's name
// sorts by it, another the other way round.
func TestStrategyTradeSort(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	tt := newTester(a, true)
	press(tt, ui.Alt, ui.KeyB)
	click(t, tt, "添加双均线交叉策略")
	tt.Frame()
	tt.Frame()
	res := a.activeStrategyResult().res
	if len(res.Trades) < 3 {
		t.Fatalf("%d trades, want some to sort", len(res.Trades))
	}
	ran := slices.Clone(res.Trades)

	shown := func(tr pine.StrategyTrade) (ui.Rect, bool) {
		return tt.Find(lang.F("跳转到第 %d 笔交易", tr.ID))
	}
	top := func(when string, want pine.StrategyTrade) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		r, ok := shown(want)
		if !ok {
			t.Fatalf("%s: trade %d is not on screen", when, want.ID)
		}
		for _, tr := range res.Trades {
			if o, ok := shown(tr); ok && o.Y < r.Y {
				t.Fatalf("%s: trade %d is above trade %d", when, tr.ID, want.ID)
			}
		}
	}
	top("as opened", ran[len(ran)-1])
	click(t, tt, lang.F("按%s排序", "时间"))
	top("time, oldest first", ran[0])
	click(t, tt, lang.F("按%s排序", "时间"))
	top("time, newest first", ran[len(ran)-1])

	pnl := func(a, b pine.StrategyTrade) int { return cmp.Compare(a.PnL, b.PnL) }
	click(t, tt, lang.F("按%s排序", "净盈亏"))
	top("best first", slices.MaxFunc(ran, pnl))
	shot(t, tt, "strategy-trade-sort")
	click(t, tt, lang.F("按%s排序", "净盈亏"))
	top("worst first", slices.MinFunc(ran, pnl))
	if !slices.Equal(res.Trades, ran) {
		t.Fatal("sorting the list reordered the backtest's own trades")
	}
}

func TestSortedStrategyTrades(t *testing.T) {
	trades := []pine.StrategyTrade{
		{ID: 1, EntryID: "Buy", Side: 1, Qty: 1, EntryTime: 10, Entry: 5, Exit: 9, ReturnPct: 4, PnL: 1},
		{ID: 2, EntryID: "Sell", Side: -1, Qty: 3, EntryTime: 20, Entry: 7, Exit: 6, ReturnPct: 1, PnL: 8},
		{ID: 3, EntryID: "Buy", Side: 1, Qty: 2, EntryTime: 20, Entry: 6, Exit: 5, ReturnPct: -2, PnL: -3},
	}
	for _, c := range []struct {
		by   sortBy
		want string
	}{
		{(&application{}).strategyTradeSort(), "[3 2 1]"},
		{sortBy{"time", false}, "[1 3 2]"}, {sortBy{"id", false}, "[1 2 3]"},
		{sortBy{"side", true}, "[3 1 2]"}, {sortBy{"signal", false}, "[3 1 2]"},
		{sortBy{"qty", true}, "[2 3 1]"}, {sortBy{"entry", true}, "[2 3 1]"}, {sortBy{"exit", true}, "[1 2 3]"},
		{sortBy{"return", true}, "[1 2 3]"}, {sortBy{"pnl", true}, "[2 1 3]"},
	} {
		var got []int
		for _, tr := range sortedStrategyTrades(trades, c.by) {
			got = append(got, tr.ID)
		}
		if fmt.Sprint(got) != c.want {
			t.Errorf("%+v gives %v, want %s", c.by, got, c.want)
		}
	}
	if len(strategyTradeCols) != 9 {
		t.Errorf("%d columns, 9 are tested", len(strategyTradeCols))
	}
}

// Trades one order closed together are one row of the report, with what they
// add up to; its button shows them under it.
func TestStrategyTradeGroups(t *testing.T) {
	leg := func(id int, qty, entry, pnl float64, exit int) pine.StrategyTrade {
		return pine.StrategyTrade{ID: id, EntryID: fmt.Sprint("in", id), ExitID: "out", Side: -1, Qty: qty, EntryBar: id, EntryTime: int64(id),
			ExitBar: exit, ExitTime: int64(exit), Entry: entry, Exit: 80, PnL: pnl, CumEquity: 1000 + pnl}
	}
	trades := []pine.StrategyTrade{leg(1, 1, 100, 20, 9), leg(2, 3, 120, 120, 9), leg(3, 2, 90, -5, 12)}
	rows := strategyTradeRows(trades, sortBy{"time", true}, nil, false)
	if len(rows) != 2 || rows[0].tr != trades[2] || rows[0].n != 1 {
		t.Fatalf("rows %+v, want trade 3 and then the group of 1 and 2", rows)
	}
	if g := rows[1]; g.n != 2 || g.tr.ID != 1 || g.tr.Qty != 4 || g.tr.Entry != 115 || g.tr.PnL != 140 || math.Abs(g.tr.ReturnPct-140.0/460*100) > 1e-9 {
		t.Errorf("the group adds up to %+v", g)
	}
	rows = strategyTradeRows(trades, sortBy{"pnl", true}, []strategyGroupKey{rows[1].key}, false)
	var ids []int
	for _, r := range rows {
		ids = append(ids, r.listID())
	}
	if fmt.Sprint(ids) != "[1 -1 -2 3]" {
		t.Errorf("open, the rows are %v", ids)
	}
	other := leg(4, 1, 100, 1, 12)
	other.Side = 1
	if n := len(strategyTradeGroups(append(trades, other), false)); n != 3 {
		t.Errorf("%d groups, want a long and a short closed on one bar apart", n)
	}
}

// addsApp has a strategy on its chart that closes three orders together.
func addsApp(t *testing.T) *application {
	t.Helper()
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	sc, err := pine.Compile(`//@version=6
strategy("Adds", overlay = true, pyramiding = 3, initial_capital = 1000)
n = bar_index % 40
if n == 5 or n == 10 or n == 15
    strategy.entry("in", strategy.long, qty = n / 100, comment = n == 5 ? "first" : "add")
if n == 30
    strategy.close_all(comment = "out")
`)
	if err != nil {
		t.Fatal(err)
	}
	original := indKinds
	indKinds = append(indKinds, scriptKind("adds", sc, "", ""))
	t.Cleanup(func() { indKinds = original })
	a.addIndicator(kindOfMust(t, "adds"))
	return a
}

// The column on the right opens a group too: each of its orders by its name
// and price, and the picked one goes to the chart.
func TestBotPanelGroupOpens(t *testing.T) {
	a := addsApp(t)
	a.set.Chart.BotPanel, a.set.Chart.WatchW = true, watchMinW
	tt := newTester(a, true)
	tt.Resize(1320, 1000)
	tt.Frame()
	tt.Frame()
	trades := a.activeStrategyResult().res.Trades
	legs := trades[len(trades)-3:]
	detail, button := lang.F("明细：第 %d 笔交易", legs[2].ID), lang.F("第 %d 笔起的 %d 笔明细", legs[0].ID, 3)
	if _, ok := tt.Find(detail); ok {
		t.Fatal("the group is open before its button is clicked")
	}
	click(t, tt, button)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "bot-panel-group")
	row := findBounds(t, tt, detail)
	for _, want := range []string{"first", "add", "@ " + a.commaPrice(a.symbol, legs[2].Entry), formatSignedUSD(legs[2].PnL), formatSignedUSD(strategyGroupSum(legs).PnL)} {
		if !tt.HasText(want) {
			t.Errorf("the open group has no %q", want)
		}
	}
	for _, pnl := range []float64{legs[2].PnL, strategyGroupSum(legs).PnL} {
		if text := findBounds(t, tt, formatSignedUSD(pnl)); text.X+text.W > row.X+row.W-12+.5 {
			t.Errorf("the profit %v ends at %v, past the row's %v", pnl, text.X+text.W, row.X+row.W-12)
		}
	}
	if !tt.HasText("×3") {
		t.Error("the group does not tell how many trades it is")
	}
	click(t, tt, detail)
	if !a.strategyTradePicked(&a.indicators[0], legs[2]) {
		t.Fatal("clicking one of the trades did not pick it on the chart")
	}
	click(t, tt, button)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(detail); ok {
		t.Fatal("a second click did not put the trades away")
	}
}

func TestStrategyTradeGroupOpens(t *testing.T) {
	a := addsApp(t)
	a.stratID, a.stratOpen = a.indicators[0].ID, true
	tt := newTester(a, true)
	tt.Resize(1320, 1000)
	tt.Frame()
	tt.Frame()
	trades := a.activeStrategyResult().res.Trades
	if len(trades) < 6 || len(trades)%3 != 0 {
		t.Fatalf("%d trades, want them in threes", len(trades))
	}
	legs := trades[len(trades)-3:]
	sum := strategyGroupSum(legs)
	for _, want := range []string{strategyTradeCount(trades, false), "0.3", formatSignedUSD(sum.PnL)} {
		if !tt.HasText(want) {
			t.Errorf("the group has no %q in %q", want, tt.Texts())
		}
	}
	detail := lang.F("明细：第 %d 笔交易", legs[2].ID)
	if _, ok := tt.Find(detail); ok {
		t.Fatal("the group is open before its button is clicked")
	}
	button := lang.F("第 %d 笔起的 %d 笔明细", legs[0].ID, 3)
	click(t, tt, button)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(detail); !ok || !a.stratOpen {
		t.Fatalf("the button did not show the group's trades (report open: %v)", a.stratOpen)
	}
	if got := strategySignalText(legs[1]); got != "add → out" || strategySignalText(sum) != "first → out" {
		t.Errorf("a trade added reads %q, its group %q", got, strategySignalText(sum))
	}
	shot(t, tt, "strategy-trade-group")
	click(t, tt, button)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(detail); ok {
		t.Fatal("a second click did not put the trades away")
	}
	click(t, tt, button)
	tt.Frame()
	tt.Frame()
	panel := findBounds(t, tt, "策略回测")
	tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+300), 0, 200, false, 0)
	tt.Advance(time.Second)
	tt.Frame()
	shot(t, tt, "strategy-trade-branch")
	rows := strategyTradeRows(trades, a.strategyTradeSort(), a.stratLegs, false)
	if !rows[0].open || rows[1].last || rows[2].last || !rows[3].last || rows[4].open || rows[4].n != 3 {
		t.Errorf("the branch does not end at the group's last trade: %+v", rows[:5])
	}
	click(t, tt, detail)
	if a.stratOpen || !a.strategyTradePicked(&a.indicators[0], legs[2]) {
		t.Fatal("clicking one of the trades did not pick it on the chart")
	}
}

// Gold on Exness is held in ounces and shows in lots of a hundred, where 0.01
// lot makes $1 of a $1 move; the rest shows as it is.
func TestStrategyQtyLots(t *testing.T) {
	for _, c := range []struct {
		symbol string
		qty    float64
		label  string
		want   string
	}{{"EXNESS:XAUUSD", 1, "手数", "0.01"}, {"EXNESS:XAUUSD", 130, "手数", "1.30"}, {"BTCUSDT", 1.5, "数量", "1.5"}} {
		if got := strategyQtyText(c.symbol, c.qty); got != c.want || strategyQtyLabel(c.symbol) != c.label {
			t.Errorf("%v of %s is %s %s, want %s %s", c.qty, c.symbol, strategyQtyLabel(c.symbol), got, c.label, c.want)
		}
	}
}

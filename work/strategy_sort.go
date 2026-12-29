package main

import (
	"cmp"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// strategyTradeCol is a column of the report's trade list. A width of 0 shares
// what the others leave.
type strategyTradeCol struct {
	key, label string
	width      float32
	end        bool // the numbers are right-aligned
	compare    func(a, b pine.StrategyTrade) int
}

var strategyTradeCols = []strategyTradeCol{
	{"time", "时间", 116, false, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.EntryTime, b.EntryTime) }},
	{"id", "#", 32, false, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.ID, b.ID) }},
	{"side", "方向", 48, false, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.Side, b.Side) }},
	{"signal", "信号", 232, false, func(a, b pine.StrategyTrade) int {
		return cmp.Compare(strategySignalText(a), strategySignalText(b))
	}},
	{"qty", "数量", 52, true, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.Qty, b.Qty) }},
	{"entry", "开仓价", 0, true, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.Entry, b.Entry) }},
	{"exit", "平仓价", 0, true, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.Exit, b.Exit) }},
	{"return", "收益率", 78, true, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.ReturnPct, b.ReturnPct) }},
	{"pnl", "净盈亏", 98, true, func(a, b pine.StrategyTrade) int { return cmp.Compare(a.PnL, b.PnL) }},
}

// strategyTradeSort is the trade list's sort: newest first until one is picked.
func (a *application) strategyTradeSort() sortBy {
	if a.stratSort.Col == "" {
		return sortBy{"time", true}
	}
	return a.stratSort
}

// sortedStrategyTrades is a copy of trades in by's order; equal ones are newest
// first.
func sortedStrategyTrades(trades []pine.StrategyTrade, by sortBy) []pine.StrategyTrade {
	out := slices.Clone(trades)
	i := slices.IndexFunc(strategyTradeCols, func(c strategyTradeCol) bool { return c.key == by.Col })
	slices.SortFunc(out, func(a, b pine.StrategyTrade) int {
		order := strategyTradeCols[i].compare(a, b)
		if by.Desc {
			order = -order
		}
		return cmp.Or(order, cmp.Compare(b.ID, a.ID))
	})
	return out
}

// strategySortButton is col's name over the trade list. A click sorts by it,
// high to low, and another the other way round.
func (a *application) strategySortButton(t *ui.Theme, col strategyTradeCol, sort *ui.Signal[sortBy]) {
	label := lang.T(col.label)
	if col.key == "qty" {
		label = lang.T(strategyQtyLabel(a.symbol))
	}
	b := ui.Row().Key("strat-sort-"+col.key).Style(s.Height(s.Fill), s.Gap(3), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(lang.F("按%s排序", label))
	if col.width > 0 {
		b.Style(s.Width(col.width), s.NoShrink(true))
	} else {
		b.Style(s.Grow(1), s.MinWidth(0))
	}
	if col.end {
		b.Style(s.Justify(s.End))
	}
	hover := ui.NewSignal(false)
	on := func() bool { return sort.Get().Col == col.key }
	b.OnHover(hover.Set).OnClick(func() {
		now := a.strategyTradeSort()
		a.stratSort = sortBy{col.key, now.Col != col.key || !now.Desc}
		a.publishUI()
	})
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(11.5), s.SingleLine(true), s.TextColor(func() s.Color {
			if on() || hover.Get() {
				return t.Text
			}
			return t.TextMuted
		}))
		ui.Show(on, func() {
			ui.Icon(chevronIcon).Style(s.Width(9), s.Height(9), s.NoShrink(true), s.TextColor(t.Text), s.Rotate(func() float32 {
				if sort.Get().Desc {
					return 90
				}
				return -90
			}))
		})
	})
}

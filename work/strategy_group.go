package main

import (
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// A strategyTradeRow is a row of the report's trade list: trades that one
// order closed together, as an entry and what was added to it, or one of them.
type strategyTradeRow struct {
	tr   pine.StrategyTrade // what legs add up to
	n    int                // how many legs, 0 for a leg's own row
	key  strategyGroupKey
	open bool // its legs are shown under it
	last bool // the last of its group's legs
}

// A strategyGroupKey tells groups apart by what they did: older bars loaded
// renumber the trades.
type strategyGroupKey struct{ entry, exit int64 }

// liveGroupGap is how far apart an account closes the positions of one exit,
// which it does one by one, each at its own price.
const liveGroupGap = 2 * 60_000

// strategyTradeGroups splits trades, in the order they closed, into those that
// closed together.
func strategyTradeGroups(trades []pine.StrategyTrade, live bool) [][]pine.StrategyTrade {
	var out [][]pine.StrategyTrade
	for i, tr := range trades {
		if i > 0 {
			if p := trades[i-1]; p.ExitBar == tr.ExitBar && p.Side == tr.Side && p.ExitID == tr.ExitID && (p.ExitTime == tr.ExitTime && p.Exit == tr.Exit || live && tr.ExitTime-p.ExitTime < liveGroupGap) {
				out[len(out)-1] = append(out[len(out)-1], tr)
				continue
			}
		}
		out = append(out, []pine.StrategyTrade{tr})
	}
	return out
}

// strategyGroupSum is legs as one trade: from the first one's entry, at the
// average prices.
func strategyGroupSum(legs []pine.StrategyTrade) pine.StrategyTrade {
	sum := legs[0]
	if len(legs) == 1 {
		return sum
	}
	cost, back, same := sum.Entry*sum.Qty, sum.Exit*sum.Qty, true
	for _, tr := range legs[1:] {
		sum.Qty += tr.Qty
		sum.Fee += tr.Fee
		sum.PnL += tr.PnL
		sum.CumEquity = tr.CumEquity
		cost += tr.Entry * tr.Qty
		back += tr.Exit * tr.Qty
		same = same && tr.Exit == sum.Exit
	}
	sum.ReturnPct = 0
	if sum.Qty > 0 && cost > 0 {
		sum.Entry, sum.ReturnPct = cost/sum.Qty, sum.PnL/cost*100
	}
	if !same && sum.Qty > 0 {
		sum.Exit = back / sum.Qty
	}
	return sum
}

// strategyTradeRows is the trade list: its groups in by's order, and under each
// one that is open its trades, oldest first.
func strategyTradeRows(trades []pine.StrategyTrade, by sortBy, open []strategyGroupKey, live bool) []strategyTradeRow {
	groups := map[int][]pine.StrategyTrade{}
	var sums []pine.StrategyTrade
	for _, legs := range strategyTradeGroups(trades, live) {
		groups[legs[0].ID] = legs
		sums = append(sums, strategyGroupSum(legs))
	}
	out := make([]strategyTradeRow, 0, len(sums))
	for _, sum := range sortedStrategyTrades(sums, by) {
		legs := groups[sum.ID]
		key := strategyGroupKey{sum.EntryTime, sum.ExitTime}
		shown := len(legs) > 1 && slices.Contains(open, key)
		out = append(out, strategyTradeRow{tr: sum, n: len(legs), key: key, open: shown})
		if shown {
			for i, tr := range legs {
				out = append(out, strategyTradeRow{tr: tr, key: key, last: i == len(legs)-1})
			}
		}
	}
	return out
}

// listID is the row's key in the list: a group's is its first trade's number,
// which that trade's own row has too.
func (r strategyTradeRow) listID() int {
	if r.n == 0 {
		return -r.tr.ID
	}
	return r.tr.ID
}

const (
	strategyRowH      = 32
	strategyLegIndent = 20 // how far a group's trades stand under it
)

// strategyBranch draws the line that ties a group's trades to it: down from
// the group's date, which starts at left, past each of its trades, and round
// into the last one.
func strategyBranch(k palette, r strategyTradeRow, left float32) {
	if !r.open && r.n > 0 {
		return
	}
	ui.Box().Style(s.Position(s.Absolute), s.Left(left), s.Top(0), s.Width(strategyLegIndent), s.Height(strategyRowH)).Draw(func(p *ui.Painter, b ui.Rect) {
		const radius, steps = 8, 8
		x, mid := b.X+6.5, b.Y+strategyRowH/2
		switch {
		case r.open:
			p.Line(x, mid+10, x, b.Y+b.H, 1, k.muted)
		case !r.last:
			p.Line(x, b.Y, x, b.Y+b.H, 1, k.muted)
		default:
			points := [][2]float32{{x, b.Y}}
			for i := range steps + 1 {
				sin, cos := math.Sincos(float64(i) / steps * math.Pi / 2)
				points = append(points, [2]float32{x + radius*float32(1-cos), mid - radius*float32(1-sin)})
			}
			p.StrokePolyline(append(points, [2]float32{b.X + b.W - 3, mid}), 1, k.muted)
		}
	})
}

// strategyTradeCount is how many trades the list holds, in how many groups.
func strategyTradeCount(trades []pine.StrategyTrade, live bool) string {
	if n := len(strategyTradeGroups(trades, live)); n < len(trades) {
		return lang.F("%d 组 · %d 笔", n, len(trades))
	}
	return strconv.Itoa(len(trades))
}

// toggleStrategyGroup shows the trades of a group under it, or puts them away.
func (a *application) toggleStrategyGroup(key strategyGroupKey) {
	if i := slices.Index(a.stratLegs, key); i >= 0 {
		a.stratLegs = slices.Delete(slices.Clone(a.stratLegs), i, i+1)
	} else {
		a.stratLegs = append(slices.Clone(a.stratLegs), key)
	}
	a.publishUI()
}

// openGroups is the groups of trades that are open, for a list to follow.
func (a *application) openGroups() *ui.Signal[[]strategyGroupKey] {
	open := ui.NewSignalFunc(a.stratLegs, slices.Equal[[]strategyGroupKey])
	a.uiReaders[open] = uiReader{a.readerWindow(), func() { open.Set(a.stratLegs) }}
	return open
}

// strategyGroupButton opens a group: count, how many trades it is, and a chevron.
func (a *application) strategyGroupButton(t *ui.Theme, k palette, r strategyTradeRow, count string) {
	open := modelValue(a, func() bool { return slices.Contains(a.stratLegs, r.key) })
	ui.Row().Key("strat-group").Label(lang.F("第 %d 笔起的 %d 笔明细", r.tr.ID, r.n)).
		Style(s.Height(20), s.NoShrink(true), s.Padding(0, 6), s.Gap(3), s.Radius(4), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(k.field), s.Hover(s.Background(k.chosen))).
		OnClick(func() { a.toggleStrategyGroup(r.key) }).
		Children(func() {
			ui.Text(count).Style(s.FontSize(11), s.TextColor(t.Text), s.SingleLine(true))
			ui.Icon(chevronIcon).Style(s.Width(9), s.Height(9), s.NoShrink(true), s.TextColor(t.TextMuted), s.Rotate(func() float32 {
				if open.Get() {
					return -90
				}
				return 90
			}))
		})
}

// goldLot is how many ounces a lot of gold is, so that at 0.01 lot a move of
// $1 is $1.
const goldLot = 100

// tradesInLots reports whether quantities of symbol, in ounces to a strategy,
// show in lots.
func tradesInLots(symbol string) bool { return strings.HasPrefix(symbol, "EXNESS:XAU") }

func strategyQty(symbol string, qty float64) float64 {
	if tradesInLots(symbol) {
		return qty / goldLot
	}
	return qty
}

func strategyQtyLabel(symbol string) string {
	if tradesInLots(symbol) {
		return "手数"
	}
	return "数量"
}

func strategyQtyText(symbol string, qty float64) string {
	if tradesInLots(symbol) {
		return strconv.FormatFloat(strategyQty(symbol, qty), 'f', 2, 64)
	}
	text := qtyText(qty)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

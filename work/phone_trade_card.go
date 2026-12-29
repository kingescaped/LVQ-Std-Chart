package main

import (
	"cmp"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// phoneTradeCard is a trade as a picture for a phone: its candles with the
// prices that matter, its figures, and whose it was.
type phoneTradeCard struct {
	opened      bool
	side        string
	symbol, bot string  // bot is "" for the user's own
	result      float64 // of a closed one
	known       bool    // the exchange told the result
	currency    string
	legs        []phoneLeg
	account     string
	equity      float64
}

// phoneLeg is a position opened, or what closed of one: a price is 0 where
// there is none.
type phoneLeg struct {
	lots, entry, exit, sl, tp, pnl float64
}

const (
	phoneChartH    = 190
	phoneChartBars = 60
	phoneLegsMax   = 8
)

// phoneBars are the newest candles of symbol's chart, of the strategy's own
// interval where one is open, and what that is.
func (a *application) phoneBars(symbol, bot string) (bars []market.Bar, interval string) {
	want := bot[strings.LastIndex(bot, " ")+1:]
	for _, cl := range a.allCells() {
		live := cl.live()
		if cl.symbol != "EXNESS:"+symbol || cl.loading || len(live) == 0 || bars != nil && cl.interval != want {
			continue
		}
		bars, interval = live[max(len(live)-phoneChartBars, 0):], cl.interval
		if interval == want {
			break
		}
	}
	return slices.Clone(bars), interval
}

func (a *application) phoneTradePicture(c phoneTradeCard) []byte {
	bars, interval := a.phoneBars(c.symbol, c.bot)
	return a.phoneRender(func(t *ui.Theme, k palette) { a.phoneTradeView(t, k, c, bars, interval) })
}

func (a *application) phoneTradeView(t *ui.Theme, k palette, c phoneTradeCard, bars []market.Bar, interval string) {
	const pad = 14
	text := func(text string, size float64, weight int, col s.Color) ui.Element {
		return ui.Text(text).Style(s.FontSize(size), s.FontWeight(weight), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
	}
	what, ink := lang.T("平仓成交"), k.move(c.result)
	if c.opened {
		what, ink = lang.T("开仓"), k.move(float64(followSideOf(c.side)))
	} else if !c.known {
		ink = t.Text
	}
	where := c.symbol
	if interval != "" {
		where += " · " + interval
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(12, pad, 6, pad), s.Gap(8), s.Align(s.Center)).Children(func() {
		text(what+" "+phoneSide(c.side), 18, 700, ink)
		ui.Box().Style(s.Grow(1))
		text(where, 12.5, 500, t.TextMuted)
	})
	if !c.opened && c.known {
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, pad, 8, pad), s.Gap(6), s.Align(s.End)).Children(func() {
			text(sideMoney(true, formatSignedUSD(c.result)), 30, 700, ink)
			text(c.currency, 13, 500, t.TextMuted).Style(s.Padding(0, 0, 5, 0))
		})
	}
	if len(bars) > 1 {
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, pad, 8, pad)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(phoneChartH), s.Radius(8), s.Background(k.field), s.BorderWidth(1), s.BorderColor(k.line)).
				Draw(func(p *ui.Painter, r ui.Rect) { drawPhoneCandles(p, r, k, bars, c.lines(k)) })
		})
	}

	lots, risk, guarded := 0.0, 0.0, true
	units := a.lotUnits("EXNESS:" + c.symbol)
	for _, l := range c.legs {
		lots += l.lots
		risk += (l.sl - l.entry) * l.lots * units * float64(followSideOf(c.side))
		guarded = guarded && l.sl > 0
	}
	equity := strategyFigure{title: lang.T("账户权益"), value: formatUSD(c.equity), note: c.currency, ink: t.Text, noteInk: t.TextMuted}
	figures := []strategyFigure{{title: "Volume", value: phoneLots(lots) + " lot", ink: t.Text}}
	if first := c.legs[0]; c.opened && len(c.legs) == 1 {
		sl := strategyFigure{title: "SL", value: lang.T("无止损"), ink: k.down}
		if guarded {
			sl.value, sl.ink = commas(phonePriceText(first.sl)), t.Text
		}
		figures = append(figures, strategyFigure{title: lang.T("进场价"), value: commas(phonePriceText(first.entry)), ink: t.Text}, sl)
		if first.tp > 0 {
			figures = append(figures, strategyFigure{title: "TP", value: commas(phonePriceText(first.tp)), ink: t.Text})
		}
	}
	if c.opened && guarded && units > 0 {
		f := strategyFigure{title: lang.T("到止损的盈亏"), value: formatSignedUSD(risk), ink: k.move(risk), noteInk: t.TextMuted}
		if c.equity > 0 {
			f.note = pctText(risk/c.equity*100, 1)
		}
		figures = append(figures, f)
	}
	figureBoxes(t, k, append(figures, equity), true, pad)

	if !c.opened || len(c.legs) > 1 {
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, pad, 6, pad), s.Gap(4)).Children(func() {
			for i, l := range c.legs {
				if i == phoneLegsMax {
					text("… +"+phoneLots(float64(len(c.legs)-i)), 12, 400, t.TextMuted)
					break
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(6, 9), s.Gap(8), s.Radius(6), s.Align(s.Center), s.Background(k.field)).Children(func() {
					text(phoneLots(l.lots), 12.5, 600, t.Text)
					way := commas(phonePriceText(l.entry))
					switch {
					case !c.opened && l.exit > 0:
						way += " → " + commas(phonePriceText(l.exit))
					case !c.opened:
						way += " → ?"
					case l.sl > 0:
						way += " · SL " + commas(phonePriceText(l.sl))
					default:
						way += " · " + lang.T("无止损")
					}
					text(way, 12.5, 400, t.TextMuted)
					ui.Box().Style(s.Grow(1))
					if l.exit > 0 {
						text(sideMoney(true, formatSignedUSD(l.pnl)), 12.5, 600, k.move(l.pnl))
					}
				})
			}
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(4, pad), s.Gap(8), s.Align(s.Center)).Children(func() {
		text(cmp.Or(c.bot, lang.T("手动交易")), 12.5, 600, t.Text)
		ui.Box().Style(s.Grow(1))
		text(c.account, 12, 400, t.TextMuted)
	})
}

// phoneLine is a price marked across the candles.
type phoneLine struct {
	price float64
	name  string
	col   s.Color
}

// lines are the prices to mark: one entry and exit, the average of several.
func (c phoneTradeCard) lines(k palette) []phoneLine {
	mean := func(of func(phoneLeg) float64) float64 {
		sum, lots := 0.0, 0.0
		for _, l := range c.legs {
			if v := of(l); v > 0 {
				sum, lots = sum+v*l.lots, lots+l.lots
			}
		}
		return math.Round(sum/max(lots, 1e-9)*1e3) / 1e3
	}
	out := []phoneLine{{mean(func(l phoneLeg) float64 { return l.entry }), phoneSide(c.side), k.accent}}
	if c.opened {
		out = append(out, phoneLine{mean(func(l phoneLeg) float64 { return l.sl }), "SL", k.down}, phoneLine{mean(func(l phoneLeg) float64 { return l.tp }), "TP", k.up})
	} else {
		out = append(out, phoneLine{mean(func(l phoneLeg) float64 { return l.exit }), lang.T("平仓价"), k.move(c.result)})
	}
	return slices.DeleteFunc(out, func(l phoneLine) bool { return l.price <= 0 })
}

// drawPhoneCandles draws bars with lines over them. A line far from all the
// candles is left out, not to press them flat.
func drawPhoneCandles(p *ui.Painter, r ui.Rect, k palette, bars []market.Bar, lines []phoneLine) {
	const padX, padY, axis = float32(10), float32(12), float32(82)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, b := range bars {
		lo, hi = min(lo, b.L), max(hi, b.H)
	}
	reach := 1.5 * max(hi-lo, 1e-9)
	lines = slices.DeleteFunc(slices.Clone(lines), func(l phoneLine) bool { return l.price < lo-reach || l.price > hi+reach })
	for _, l := range lines {
		lo, hi = min(lo, l.price), max(hi, l.price)
	}
	y := func(v float64) float32 {
		return r.Y + padY + float32((hi-v)/max(hi-lo, 1e-9))*(r.H-2*padY)
	}
	w := r.W - padX - axis
	step := w / float32(len(bars))
	body := max(step*0.66, 1)
	for i, b := range bars {
		col := k.bodyUp
		if b.C < b.O {
			col = k.bodyDown
		}
		x := r.X + padX + (float32(i)+0.5)*step
		p.Line(x, y(b.H), x, y(b.L), 1, col)
		top := y(max(b.O, b.C))
		p.Fill(ui.Rect{X: x - body/2, Y: top, W: body, H: max(y(min(b.O, b.C))-top, 1)}, col, 0)
	}
	slices.SortFunc(lines, func(m, n phoneLine) int { return cmp.Compare(n.price, m.price) })
	const tagH = float32(26)
	at := make([]float32, len(lines)) // the tags' middles, kept off each other and inside
	for i, l := range lines {
		at[i] = max(y(l.price), r.Y+2+tagH/2)
		if i > 0 {
			at[i] = max(at[i], at[i-1]+tagH+2)
		}
	}
	for i, floor := len(at)-1, r.Y+r.H-2-tagH/2; i >= 0; i, floor = i-1, at[i]-tagH-2 {
		at[i] = min(at[i], floor)
	}
	for i, l := range lines {
		dash(p, r.X+padX, y(l.price), r.X+padX+w, y(l.price), 1.2, l.col, "")
		tag := ui.Rect{X: r.X + r.W - axis + 6, Y: at[i] - tagH/2, W: axis - 12, H: tagH}
		p.Fill(tag, l.col, 4)
		ink := s.Hex("#ffffff")
		if luma(l.col) > 0.6 {
			ink = s.Hex("#131722")
		}
		label(p, tag.X+tag.W/2, at[i]-6, span(l.name, 9.5, ink, 600), alignCenter)
		label(p, tag.X+tag.W/2, at[i]+6, span(commas(phonePriceText(l.price)), 10.5, ink, 600), alignCenter)
	}
}

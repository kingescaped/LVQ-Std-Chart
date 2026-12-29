package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
	"candle/trading"
)

// phoneCard is the live side of the column on the right as a picture, for a
// phone: the same head, figures and curve, what is held, and the trades that
// closed last.
type phoneCard struct {
	title, market string
	head          liveState
	res           *pine.StrategyResult
	snap          phoneSnap
	positions     []trading.Position
	bot           func(trading.Position) string // whose one is, "" for the user's own
	trades        []liveTrade
	loc           *time.Location
}

const (
	phoneCardW     = 400
	phoneCardMaxH  = 1400 // cut to what is drawn
	phoneCardScale = 2
	phoneCardHeld  = 10 // positions listed
)

func (a *application) phonePicture(c phoneCard) []byte {
	return a.phoneRender(func(t *ui.Theme, k palette) { a.phoneCardView(t, k, c) })
}

// phoneRender draws view as a PNG in the window's colors, nil if it can't.
func (a *application) phoneRender(view func(*ui.Theme, palette)) []byte {
	k := a.pal
	if k == (palette{}) { // no window drew yet
		k = chartPalette(true, &a.set.Chart)
	}
	img := ui.Render(func() {
		t := ui.LightTheme()
		if luma(k.bg) < 0.5 {
			t = ui.DarkTheme()
		}
		k.apply(t)
		ui.Current().SetTheme(t)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.bg), s.TextColor(k.text)).Children(func() { view(t, k) })
	}, phoneCardW, phoneCardMaxH, phoneCardScale)
	var buf bytes.Buffer
	if err := png.Encode(&buf, cutBelow(img, 14*phoneCardScale)); err != nil {
		return nil
	}
	return buf.Bytes()
}

// cutBelow is img down to margin under the last row that is not all of the
// color of its last pixel.
func cutBelow(img *image.RGBA, margin int) image.Image {
	b := img.Bounds()
	if b.Empty() {
		return img
	}
	last := img.Pix[len(img.Pix)-4:]
	i := len(img.Pix) - 4
	for i >= 0 && bytes.Equal(img.Pix[i:i+4], last) {
		i -= 4
	}
	b.Max.Y = min(b.Max.Y, max(i, 0)/img.Stride+1+margin)
	return img.SubImage(b)
}

func (a *application) phoneCardView(t *ui.Theme, k palette, c phoneCard) {
	const pad = 14
	small := func(text string, col s.Color) ui.Element {
		return ui.Text(text).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
	}
	heading := func(text string, n int, note string, ink s.Color) {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(600), s.SingleLine(true))
			small(fmt.Sprint(n), t.TextMuted)
			ui.Box().Style(s.Grow(1))
			small(note, ink)
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(12, pad, 8, pad), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(c.title).Style(s.FontSize(15), s.FontWeight(700), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
		small(c.market, t.TextMuted).Style(s.NoShrink(true))
	})
	a.liveHead(t, k, c.head, pad)
	a.botFigures(t, k, c.res, true, pad)

	total, priced := 0.0, len(c.positions) > 0
	for _, p := range c.positions {
		pnl, ok := a.phonePnL(c.snap.cfg, p)
		total, priced = total+pnl, priced && ok
	}
	note := ""
	if priced {
		note = sideMoney(true, formatSignedUSD(total))
	}
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(2, pad, 8, pad), s.Gap(4)).Children(func() {
		heading(lang.T("持仓中的订单"), len(c.positions), note, k.move(total))
		if len(c.positions) == 0 {
			small(lang.T("没有持仓"), t.TextMuted)
		}
		for i, p := range c.positions {
			if i == phoneCardHeld {
				small(fmt.Sprintf("… +%d", len(c.positions)-i), t.TextMuted)
				break
			}
			ui.Row().Style(s.Width(s.Fill), s.Padding(5, 8), s.Gap(8), s.Radius(6), s.Align(s.Center), s.Background(k.field)).Children(func() {
				strategySideTag(k, followSideOf(p.Side))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					small(phoneNumber(p.Amount)+" @ "+commas(phoneNumber(p.EntryPrice)), t.Text).Style(s.FontWeight(600))
					sl, tp := c.snap.guards(p.ID)
					under := lang.T("无止损")
					if sl != "" {
						under = "SL " + commas(phoneNumber(sl))
					}
					if tp != "" {
						under += " · TP " + commas(phoneNumber(tp))
					}
					if c.bot(p) == "" {
						under += " · " + p.Symbol + " · " + lang.T("手动交易")
					}
					small(under, t.TextMuted).Style(s.FontSize(11))
				})
				if pnl, ok := a.phonePnL(c.snap.cfg, p); ok {
					small(sideMoney(true, formatSignedUSD(pnl)), k.move(pnl)).Style(s.FontWeight(600), s.NoShrink(true))
				}
			})
		}
	})

	a.strategyCurve(t, k, c.res, true, 100, pad)

	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(2, pad)).Children(func() {
		note := ""
		if len(c.trades) > phoneLastMax {
			note = lang.F("最近 %d 笔", phoneLastMax)
		}
		heading(lang.T("已平仓的订单"), len(c.trades), note, t.TextMuted)
		if len(c.trades) == 0 {
			small(strategyNoTrades(true), t.TextMuted).Style(s.Padding(4, 0, 0, 0))
		}
		for _, tr := range slices.Backward(c.trades[max(len(c.trades)-phoneLastMax, 0):]) {
			ui.Row().Style(s.Width(s.Fill), s.Height(strategyRowH), s.NoShrink(true), s.Gap(8), s.Align(s.Center), s.BorderColor(k.line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				small(time.UnixMilli(tr.Out).In(c.loc).Format("02/01 15:04"), t.TextMuted).Style(s.Width(78), s.NoShrink(true))
				strategySideTag(k, tr.Side)
				small(phoneLots(tr.Lots), t.Text)
				ui.Box().Style(s.Grow(1))
				small(sideMoney(true, formatSignedUSD(tr.PnL)), k.move(tr.PnL)).Style(s.FontWeight(600))
			})
		}
	})
}

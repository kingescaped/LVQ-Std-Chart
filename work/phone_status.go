package main

import (
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// The answer to /status: what the live side of the column on the right says
// of each strategy, as a table a phone shows. Every message is Telegram's
// HTML, so whatever comes from elsewhere goes through html.EscapeString.

const (
	phoneWidth     = 30 // characters of a table's line that a phone does not wrap
	phoneStatusMax = 20 // positions listed
	phoneLastMax   = 4  // closed trades listed
	// phoneOld is how old the account may be to pass for the one now.
	phoneOld = 30 * time.Second
)

func phoneBold(text string) string { return "<b>" + html.EscapeString(text) + "</b>" }

func phoneTable(rows ...string) string {
	return "<pre>" + html.EscapeString(strings.Join(rows, "\n")) + "</pre>"
}

// phoneRow has label at the left of a table and value at its right.
func phoneRow(label, value string) string {
	width := 0
	for _, r := range label + value {
		if width++; r >= 0x2E80 { // Chinese takes two
			width++
		}
	}
	return label + strings.Repeat(" ", max(phoneWidth-width, 1)) + value
}

// phoneNoted is a row whose value has note after it, where that fits.
func phoneNoted(label, value, note string) string {
	if row := phoneRow(label, value+" ("+note+")"); utf8.RuneCountInString(row) <= phoneWidth {
		return row
	}
	return phoneRow(label, value)
}

func phoneMoney(v float64) string { return sideMoney(true, formatUSD(v)) }

// phoneStatus is a message for each strategy set up to trade, and one for
// each account being read that none of them is on.
func (a *application) phoneStatus() (out []phoneNote) {
	snaps := a.phoneSnaps()
	told := map[string]bool{}
	runs := slices.DeleteFunc(a.allAutoRuns(), func(run *autoTradeRuntime) bool { return run.Strategy == "" })
	slices.SortStableFunc(runs, func(x, y *autoTradeRuntime) int {
		if x.On != y.On && x.On {
			return -1
		} else if x.On != y.On {
			return 1
		}
		return 0
	})
	for _, run := range runs {
		profile := a.autoRunAccountID(run)
		if run.On {
			profile = trading.ProfileID(run.Cfg.Account)
		}
		snap := phoneSnap{}
		for _, n := range snaps {
			if trading.ProfileID(n.cfg) == profile {
				snap = n
			}
		}
		note, card := a.phoneRunStatus(run, profile, snap, !told[profile])
		if card != nil {
			note.picture = a.phonePicture(*card)
		}
		out = append(out, note)
		told[profile] = true
	}
	for _, n := range snaps {
		if profile := trading.ProfileID(n.cfg); !told[profile] {
			blocks := append([]string{"💼 " + phoneBold(tradingProfileLabel(n.cfg)), phoneTable(n.phoneFunds()...)}, a.phonePositions(n, n.positions)...)
			out = append(out, phoneNote{text: strings.Join(append(blocks, a.phoneAsOf(n)), "\n")})
		}
	}
	if len(out) == 0 {
		out = []phoneNote{{text: "⚠️ " + lang.T("真实交易未开启，策略不会下单") + "\n" + lang.T("没有策略在运行")}}
	}
	return out
}

// phoneRunStatus is run and what it did on the account profile, of which n is
// what was read; others has the account's other positions in it too. The card
// is nil with nothing read to draw.
func (a *application) phoneRunStatus(run *autoTradeRuntime, profile string, n phoneSnap, others bool) (phoneNote, *phoneCard) {
	icon, title, state := "⏸", lang.T("实盘未运行"), ""
	switch {
	case !a.realTrade.On:
		state = "⚠️ " + lang.T("真实交易未开启，策略不会下单")
	case run.On && run.Error != "":
		icon, title, state = "⚠️", lang.T("正在实盘运行"), "⚠️ "+run.Error
	case run.On:
		icon, title, state = "🟢", lang.T("正在实盘运行"), a.autoRunStatus(run)
	}
	blocks := []string{icon + " " + phoneBold(title),
		phoneBold(lang.T(run.Strategy)) + html.EscapeString(" · "+strings.TrimPrefix(run.Symbol, "EXNESS:")+" · "+run.Interval),
		html.EscapeString(a.autoAccountLabelForID(profile))}

	var book *liveBook
	for _, b := range a.set.AutoTrade.Books {
		if b.Profile == profile && b.Symbol == run.Symbol && b.Interval == run.Interval && b.Strategy == run.Strategy {
			book = b
		}
	}
	if cfg, err := a.autoAccountByID(profile); book == nil && err == nil && cfg.Exchange == trading.Exness {
		equity, _, _ := n.money()
		book = &liveBook{Start: equity, Since: math.MaxInt64 - 1, Units: 1} // nothing yet, as liveResult has it
	}
	rows := n.phoneFunds()
	var res *pine.StrategyResult
	if book != nil {
		var bars []market.Bar
		if cl := a.autoRunCell(run); cl != nil {
			bars = a.autoRunBars(cl)
		}
		iv, _ := market.ParseInterval(run.Interval)
		res = book.result(bars, iv.Ms())
		rows = append(rows, strings.Repeat("─", phoneWidth))
		rows = append(rows, phoneFigures(res)...)
	}
	blocks = append(blocks, phoneTable(rows...))
	if state != "" {
		blocks = append(blocks, "<i>"+html.EscapeString(state)+"</i>")
	}

	positions := slices.DeleteFunc(slices.Clone(n.positions), func(p trading.Position) bool {
		f := a.set.AutoTrade.Follow[profile+"|"+p.Symbol]
		mine := f != nil && f.Strategy == run.Strategy && f.Interval == run.Interval
		return !mine && !(others && a.phoneBot(profile, p) == "")
	})
	if len(n.balances) > 0 {
		blocks = append(blocks, a.phonePositions(n, positions)...)
	}
	if res != nil {
		if line := phoneSpark(res.EquityCurve, 16); line != "" && res.TotalTrades+len(res.Open) > 0 {
			blocks = append(blocks, "\n📈 "+phoneBold(lang.T("资金曲线")), "<code>"+line+"</code>")
		}
		blocks = append(blocks, phoneClosed(book.Trades, a.phone.now().Location())...)
	}
	asOf := a.phoneAsOf(n)
	note := phoneNote{text: strings.Join(append(blocks, asOf), "\n")}
	if res == nil || len(n.balances) == 0 {
		return note, nil
	}
	equity, balance, _ := n.money()
	head := liveState{on: run.On && a.realTrade.On, bad: run.Error != "" || !a.realTrade.On, status: strings.TrimPrefix(state, "⚠️ "),
		account: a.autoAccountLabelForID(profile), equity: phoneMoney(equity), balance: phoneMoney(balance)}
	if book.Since > 0 && book.Since < math.MaxInt64-1 {
		head.since = time.UnixMilli(book.Since).In(a.phone.now().Location()).Format("2006-01-02 15:04")
	}
	note.caption = blocks[0] + "\n" + blocks[1] + asOf
	return note, &phoneCard{title: lang.T(run.Strategy), market: strings.TrimPrefix(run.Symbol, "EXNESS:") + " · " + run.Interval, head: head,
		res: res, snap: n, positions: positions, bot: func(p trading.Position) string { return a.phoneBot(profile, p) }, trades: book.Trades, loc: a.phone.now().Location()}
}

// phoneFunds are the account's rows of a table.
func (n phoneSnap) phoneFunds() []string {
	if len(n.balances) == 0 {
		return []string{phoneRow(lang.T("账户权益"), "—"), phoneRow(lang.T("账户余额"), "—")}
	}
	equity, balance, currency := n.money()
	return []string{phoneRow(lang.T("账户权益"), phoneMoney(equity)+" "+currency), phoneRow(lang.T("账户余额"), phoneMoney(balance)+" "+currency)}
}

// phoneFigures are the report's figures as rows of a table.
func phoneFigures(res *pine.StrategyResult) []string {
	pf, dd := "—", phoneRow(lang.T("最大回撤"), "0.00%")
	switch {
	case res.TotalTrades == 0:
	case math.IsInf(res.ProfitFactor, 1):
		pf = "∞"
	default:
		pf = strconv.FormatFloat(res.ProfitFactor, 'f', 2, 64)
	}
	win := "—"
	if res.TotalTrades > 0 {
		win = fmt.Sprintf("%.1f%%", res.WinRate)
	}
	if res.MaxDrawdownPct >= 0.005 {
		dd = phoneNoted(lang.T("最大回撤"), fmt.Sprintf("-%.2f%%", res.MaxDrawdownPct), "-"+phoneMoney(res.MaxDrawdown))
	}
	return []string{
		phoneNoted(lang.T("净利润"), sideMoney(true, formatSignedUSD(res.NetProfit)), pctText(res.NetProfitPct, 2)),
		phoneRow(lang.T("胜率"), win),
		phoneRow(lang.T("胜 / 负"), fmt.Sprintf("%d / %d", res.WinningTrades, res.LosingTrades)),
		phoneRow(lang.T("盈亏比"), pf),
		dd,
		phoneRow(lang.T("总成交"), strconv.Itoa(res.TotalTrades)),
		phoneRow(lang.T("初始资金"), sideMoney(true, formatWholeUSD(res.InitialCapital))),
	}
}

// phonePositions lists positions of the account n.
func (a *application) phonePositions(n phoneSnap, positions []trading.Position) []string {
	out := []string{"\n📂 " + phoneBold(lang.T("持仓中的订单")) + fmt.Sprintf(" (%d)", len(positions))}
	if len(positions) == 0 {
		return append(out, lang.T("没有持仓"))
	}
	for i, p := range positions {
		if i == phoneStatusMax {
			return append(out, fmt.Sprintf("… +%d", len(positions)-i))
		}
		head := phoneIcon(p.Side) + " " + phoneBold(phoneSide(p.Side)+" "+phoneNumber(p.Amount)+" lot")
		if pnl, ok := a.phonePnL(n.cfg, p); ok {
			head += " · " + phoneBold(sideMoney(true, formatSignedUSD(pnl)))
		}
		if a.phoneBot(trading.ProfileID(n.cfg), p) == "" {
			head += " · " + html.EscapeString(p.Symbol+" · "+lang.T("手动交易"))
		}
		out = append(out, head, phoneTable(n.phoneLevels(p)...))
	}
	return out
}

// phoneLevels are a position's prices as rows of a table.
func (n phoneSnap) phoneLevels(p trading.Position) []string {
	rows := []string{phoneRow(lang.T("进场价"), phoneNumber(p.EntryPrice))}
	sl, tp := n.guards(p.ID)
	if sl == "" {
		sl = lang.T("无止损")
	} else {
		sl = phoneNumber(sl)
	}
	if rows = append(rows, phoneRow("SL", sl)); tp != "" {
		rows = append(rows, phoneRow("TP", phoneNumber(tp)))
	}
	return rows
}

// phoneClosed lists the newest of trades, which are in the order they closed.
func phoneClosed(trades []liveTrade, loc *time.Location) []string {
	out := []string{"\n🧾 " + phoneBold(lang.T("已平仓的订单")) + fmt.Sprintf(" (%d)", len(trades))}
	if len(trades) == 0 {
		return append(out, lang.T("还没有真实平仓的订单"))
	}
	var rows []string
	for _, tr := range slices.Backward(trades[max(len(trades)-phoneLastMax, 0):]) {
		side := "BUY "
		if tr.Side < 0 {
			side = "SELL"
		}
		what, made := time.UnixMilli(tr.Out).In(loc).Format("02/01 15:04")+" "+side+" "+phoneLots(tr.Lots), sideMoney(true, formatSignedUSD(tr.PnL))
		if len(what)+len(made) >= phoneWidth {
			made = made[:len(made)-3] // no cents in a sum this long
		}
		rows = append(rows, phoneRow(what, made))
	}
	if len(trades) > phoneLastMax {
		out[0] += " · " + lang.F("最近 %d 笔", phoneLastMax)
	}
	return append(out, phoneTable(rows...))
}

// phoneSpark draws curve in at most width characters, "" with nothing to see.
func phoneSpark(curve []float64, width int) string {
	if len(curve) < 2 {
		return ""
	}
	n := min(len(curve), width)
	low, high := slices.Min(curve), slices.Max(curve)
	if high-low < 0.005 {
		return ""
	}
	levels := []rune("▁▂▃▄▅▆▇█")
	line := make([]rune, n)
	for i := range line {
		v := curve[i*(len(curve)-1)/(n-1)]
		line[i] = levels[int((v-low)/(high-low)*float64(len(levels)-1)+0.5)]
	}
	return string(line)
}

// phoneAsOf is the last line: the time, and what is wrong with the account.
func (a *application) phoneAsOf(n phoneSnap) string {
	now := a.phone.now()
	line := "\n🕐 " + now.Format("15:04:05 02/01")
	if n.err != "" {
		line += "\n⚠️ " + html.EscapeString(n.err)
	} else if !n.updated.IsZero() && now.Sub(n.updated) > phoneOld {
		line += "\n⚠️ " + lang.F("数据是 %s 的", n.updated.In(now.Location()).Format("15:04:05 02/01"))
	}
	return line
}

// phonePnL is about what p has made so far; ok is false without a price.
func (a *application) phonePnL(cfg trading.Config, p trading.Position) (pnl float64, ok bool) {
	if p.UnrealizedPnL != "" {
		return realValue(p.UnrealizedPnL), true
	}
	chart := "EXNESS:" + p.Symbol
	price, units := a.phonePrice(chart), a.lotUnits(chart)
	if cfg.Exchange != trading.Exness || price <= 0 || units <= 0 {
		return 0, false
	}
	return (price - realValue(p.EntryPrice)) * realValue(p.Amount) * units * float64(followSideOf(p.Side)), true
}

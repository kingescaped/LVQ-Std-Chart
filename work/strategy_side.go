package main

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// A strategy on the chart has two sides: its backtest, and what it did for
// real on an account. The chart, the report and the column on the right show
// one of them, and nothing of the other.
const (
	sideBacktest = "backtest"
	sideLive     = "live"
)

// liveShown is whether ind shows its live side: the one picked, else live
// while it runs on an account.
func (a *application) liveShown(ind *indicator) bool {
	if side := a.stratSides[ind.ID]; side != "" {
		return side == sideLive
	}
	run := a.liveRunOf(ind)
	return run != nil && run.On
}

func (a *application) showSide(id int64, side string) {
	if a.stratSides == nil {
		a.stratSides = map[int64]string{}
	}
	a.stratSides[id] = side
	a.stratPick = nil
	a.repaintData()
	a.publishUI()
}

// strategySideName is a side's name.
func strategySideName(side string) string {
	if side == sideLive {
		return lang.T("实盘")
	}
	return lang.T("回测")
}

// sideMoney is an amount written in dollars as its side has it: an account's
// number counts in its own currency.
func sideMoney(live bool, dollars string) string {
	if live {
		return strings.Replace(dollars, "$", "", 1)
	}
	return dollars
}

// hasLiveSide is whether ind is worth a live side: there is an account it
// could trade on.
func (a *application) hasLiveSide(ind *indicator) bool {
	return len(a.trading.Profiles) > 0 || a.liveRunOf(ind) != nil || a.liveBookOf(ind) != nil
}

// strategyPill is what the strategy's button in the legend says of the side
// shown.
type strategyPill struct {
	side, text string
	move       int // whether the side is up, down or did nothing
	running    bool
}

func (a *application) strategyPillOf(ind *indicator) strategyPill {
	sr := a.seriesFor(ind)
	if sr == nil || sr.vm == nil || sr.vm.Strategy == nil {
		return strategyPill{}
	}
	res := a.strategyShown(ind, sr.vm.Strategy)
	traded := res.TotalTrades > 0 || res.PosSide != 0
	p := strategyPill{side: sideBacktest, text: lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)}
	if a.liveShown(ind) {
		run := a.liveRunOf(ind)
		p.side, p.running = sideLive, run != nil && run.On
		p.text = lang.F("实盘 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
		if !p.running && !traded {
			p.text = lang.T("实盘：未运行")
		}
	}
	switch {
	case res.NetProfit < 0:
		p.move = -1
	case traded:
		p.move = 1
	}
	return p
}

// strategyPills is the legend's button of the side shown, which opens its
// report.
func (a *application) strategyPills(t *ui.Theme, k palette, ind *indicator, kind *indKind) {
	owner := a.cell
	id := ind.ID
	read := func() (p strategyPill) { a.on(owner, func() { p = a.strategyPillOf(ind) }); return }
	picked := modelValue(a, read)
	ui.DynamicOn(func() strategyPill {
		picked.Get()
		owner.dataRevision.Get()
		return read()
	}, func(p strategyPill) {
		if p.side != "" {
			a.on(owner, func() { a.strategyLegendPill(t, k, id, kind, p) })
		}
	})
}

func (a *application) strategyLegendPill(t *ui.Theme, k palette, id int64, kind *indKind, p strategyPill) {
	tint, ink := k.muted, t.TextMuted
	switch p.move {
	case 1:
		tint, ink = k.up, k.up
	case -1:
		tint, ink = k.down, k.down
	}
	name, tip := lang.F("%s 策略回测", kind.short), lang.T("打开策略回测报告")
	if p.side == sideLive {
		name, tip = lang.F("%s 实盘", kind.short), lang.T("打开策略实盘报告：只有真实成交")
	}
	b := ui.ButtonBase().Key(fmt.Sprintf("strat-pill-%d", id)).Style(s.Height(19), s.Padding(0, 6), s.Gap(4), s.Margin(0, 4, 0, 0), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer), s.BorderWidth(1), s.BorderColor(tint.Alpha(0.45))).
		Label(name).Tooltip(a.tip(tip, cmdStrategy))
	b.Style(s.Background(tint.Alpha(0.14)), s.Hover(s.Background(tint.Alpha(0.24))))
	b.Children(func() {
		if p.running {
			liveDot(k, 6)
		}
		fixedText(ui.Span{Text: p.text, Style: s.Of(s.FontSize(11), s.FontWeight(600), s.TextColor(ink), s.FontFeatures("tnum"))})
	}).OnClick(func() { a.openStrategyTester(id) })
}

// liveDot marks what trades for real right now.
func liveDot(k palette, size float32) {
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Background(k.up))
}

// strategySideSwitch picks the side shown.
func (a *application) strategySideSwitch(t *ui.Theme, k palette, key string, id int64, live bool) {
	side := sideBacktest
	if live {
		side = sideLive
	}
	tradeSegments(t, k, key, []tradeOption{{sideBacktest, strategySideName(sideBacktest)}, {sideLive, strategySideName(sideLive)}}, side, false, func(to string) { a.showSide(id, to) })
}

// liveState is what the head of the live side says about the run and its
// account.
type liveState struct {
	on, bad                          bool
	status, account, equity, balance string
	since                            string
}

func (a *application) liveStateOf(ind *indicator) liveState {
	out := liveState{equity: "—", balance: "—"}
	if run := a.liveRunOf(ind); run != nil && run.On {
		out.on, out.bad, out.status = true, run.Error != "", a.autoRunStatus(run)
		if !followsPosition(run) {
			out.status += " · " + lang.T("此账户的成交请看自动交易记录")
		} else if run.follow != nil && run.follow.dealsErr != "" && !out.bad {
			out.bad, out.status = true, lang.F("成交记录没读到：%s", run.follow.dealsErr)
		}
	}
	if label, equity, balance, ok := a.liveAccount(ind); ok {
		out.account, out.equity, out.balance = label, sideMoney(true, formatUSD(equity)), sideMoney(true, formatUSD(balance))
	} else if !out.on {
		out.status = lang.T("打开真实交易后显示账户余额")
	}
	if b := a.liveBookOf(ind); b != nil && b.Since > 0 {
		out.since = time.UnixMilli(b.Since).In(a.set.Chart.loc()).Format("2006-01-02 15:04")
	}
	return out
}

// liveHead says whether the strategy trades for real, on which account, and
// what that has.
func (a *application) liveHead(t *ui.Theme, k palette, st liveState, pad float32) {
	edge, ink := k.line, t.TextMuted
	if st.on {
		edge, ink = k.up.Alpha(0.6), k.up
	}
	ui.Column().Key("live-head").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(2, pad, 8, pad)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(9, 12), s.Gap(6), s.Radius(8), s.Background(k.field), s.BorderWidth(1), s.BorderColor(edge)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				title := lang.T("实盘未运行")
				if st.on {
					title = lang.T("正在实盘运行")
					liveDot(k, 8)
				}
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(700), s.TextColor(ink), s.NoShrink(true), s.SingleLine(true))
				ui.Text(st.account).Style(s.FontSize(11.5), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0), s.TextAlign(s.End), s.SingleLine(true))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				for _, f := range [][2]string{{lang.T("账户权益"), st.equity}, {lang.T("账户余额"), st.balance}} {
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(f[0]).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.SingleLine(true))
						ui.Text(f[1]).Style(s.FontSize(16), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(t.Text), s.SingleLine(true))
					})
				}
			})
			note := t.TextMuted
			if st.bad {
				note = k.down
			}
			if st.status != "" {
				ui.Text(st.status).Style(s.FontSize(11.5), s.TextColor(note))
			}
			if st.since != "" {
				ui.Text(lang.F("从 %s 起的真实成交", st.since)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
			}
		})
	})
}

// strategyOpenLots lists what the strategy holds now, and what that made at
// price.
func (a *application) strategyOpenLots(t *ui.Theme, k palette, res *pine.StrategyResult, price float64, live bool, pad float32) {
	total, lots := 0.0, 0.0
	gain := func(l pine.StrategyLot) float64 { return (price - l.Price) * l.Qty * float64(l.Side) }
	for _, l := range res.Open {
		total, lots = total+gain(l), lots+l.Qty
	}
	ui.Column().Key("strat-open").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(2, pad, 8, pad), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(lang.T("持仓中的订单")).Style(s.FontSize(12.5), s.FontWeight(600), s.SingleLine(true))
			ui.Text(strconv.Itoa(len(res.Open))).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			if len(res.Open) > 0 {
				ui.Text(strategyQtyText(a.symbol, lots)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
				ui.Text(sideMoney(live, formatSignedUSD(total))).Style(s.FontSize(12.5), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(k.move(total)), s.SingleLine(true))
			}
		})
		if len(res.Open) == 0 {
			ui.Text(lang.T("没有持仓")).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.SingleLine(true))
		}
		for i, l := range res.Open {
			ui.Row().Key(fmt.Sprintf("strat-lot-%d", i)).Style(s.Width(s.Fill), s.Padding(5, 8), s.Gap(8), s.Radius(6), s.Align(s.Center), s.Background(k.field)).Children(func() {
				strategySideTag(k, l.Side)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					what := strategyQtyText(a.symbol, l.Qty) + " @ " + a.commaPrice(a.symbol, l.Price)
					if l.Comment != "" {
						what += " · " + lang.T(l.Comment)
					}
					ui.Text(what).Style(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))
					stop := "—"
					if validPrice(l.SL) {
						stop = a.commaPrice(a.symbol, l.SL)
					}
					ui.Text(lang.F("止损 %s", stop)+" · "+time.UnixMilli(l.Time).In(a.set.Chart.loc()).Format("01-02 15:04")).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
				})
				ui.Text(sideMoney(live, formatSignedUSD(gain(l)))).Style(s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(k.move(gain(l))), s.NoShrink(true), s.SingleLine(true))
			})
		}
	})
}

func strategySideTag(k palette, side int) {
	text, col := lang.T("多"), k.up
	if side < 0 {
		text, col = lang.T("空"), k.down
	}
	ui.Box().Style(s.Padding(2, 7), s.Radius(4), s.NoShrink(true), s.Background(col.Alpha(0.16))).Children(func() {
		ui.Text(text).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(col), s.SingleLine(true))
	})
}

// realLocked is whether a strategy trades on the account of the live trading
// bar: orders by hand are put away then, for none to be sent by a slip.
func (a *application) realLocked() bool {
	for _, run := range a.runningAutoRuns() {
		if sameTradingAccount(run.Cfg.Account, a.realTrade.Config) {
			return true
		}
	}
	return false
}

// openBotPanel shows the running strategy in the column on the right.
func (a *application) openBotPanel() {
	a.set.Chart.BotPanel, a.set.Chart.WatchFolded = true, false
	a.save()
	a.publishUI()
}

// hasBotTab is whether the column on the right offers the strategy beside
// the watchlist.
func (a *application) hasBotTab() bool {
	return a.set.Chart.BotPanel || len(a.strategyEntries()) > 0
}

// sideTabs switches the column on the right between the watchlist and the
// strategy.
func (a *application) sideTabs(t *ui.Theme, k palette) {
	bot, watch := a.set.Chart.BotPanel, a.set.Chart.Watchlist == ""
	ui.Row().Key("side-tabs").Style(s.Width(s.Fill), s.Height(36), s.NoShrink(true), s.Padding(0, 8), s.Gap(4), s.Align(s.Center)).Children(func() {
		running := modelValue(a, func() bool { return len(a.runningAutoRuns()) > 0 })
		tab := func(key, name string, on bool, icon *ui.SVG, show func()) {
			ink := t.TextMuted
			b := ui.Row().Key(key).Label(name).Style(s.Height(28), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(6), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer))
			if on {
				ink = t.Text
				b.Style(s.Background(k.chosen))
			} else {
				b.Style(s.Hover(s.Background(k.hover)))
			}
			b.Children(func() {
				ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(ink))
				ui.Text(name).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(ink), s.SingleLine(true))
				if key == "side-bot" {
					ui.Show(running.Get, func() { liveDot(k, 7) })
				}
			}).OnClick(show)
		}
		show := func(bot bool) func() {
			return func() {
				a.set.Chart.BotPanel = bot
				a.save()
				a.publishUI()
			}
		}
		if watch {
			tab("side-watch", lang.T("自选"), !bot, watchRightIcon, show(false))
		}
		tab("side-bot", lang.T("策略机器人"), bot, strategyIcon, show(true))
		if bot {
			label := lang.T("折叠策略栏")
			x := ui.ButtonBase().Key("side-fold").Label(label).Tooltip(label).Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover)))
			x.Children(func() { ui.Icon(chevronIcon).Style(s.Width(15), s.Height(15), s.TextColor(t.TextMuted)) })
			x.OnClick(func() {
				if watch {
					a.foldWatch(true)
					return
				}
				show(false)()
			})
		}
	})
}

// botEntry is the strategy the column on the right shows: the one running on
// the chart, else the report's, else the first.
func (a *application) botEntry() (strategyEntry, bool) {
	entries := a.strategyEntries()
	for _, e := range entries {
		if run := a.liveRunOf(e.ind); run != nil && run.On {
			return e, true
		}
	}
	if e, ok := a.strategyEntryByID(a.stratID); ok {
		return e, true
	}
	if len(entries) == 0 {
		return strategyEntry{}, false
	}
	return entries[0], true
}

// botPanel is the strategy in the column on the right: whether it trades for
// real, the account, its figures, what it holds and what it closed.
func (a *application) botPanel(t *ui.Theme, k palette) {
	type what struct {
		id       int64
		live, on bool
		symbol   string
		interval string
	}
	tradeRegion(a, func() what {
		e, ok := a.botEntry()
		if !ok {
			return what{}
		}
		run := a.liveRunOf(e.ind)
		return what{e.ind.ID, a.liveShown(e.ind), run != nil && run.On, a.symbol, a.interval}
	}, func() {
		const pad = 12
		e, ok := a.botEntry()
		if !ok {
			ui.Column().Key("bot-panel").Style(s.Width(s.Fill), s.Grow(1), s.Padding(24, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(lang.T("当前图表还没有回测策略")).Style(s.FontSize(13), s.TextColor(t.TextMuted), s.TextAlign(s.Center))
				ui.Button(lang.T("打开策略回测")).Key("bot-open").OnClick(func() { a.openStrategyTester(0) })
			})
			return
		}
		live := a.liveShown(e.ind)
		run := a.liveRunOf(e.ind)
		id := e.ind.ID
		state := modelValue(a, func() strategyReportRange { return a.strategyReportState(e, live) })
		open := a.openGroups()
		rows := func() []strategyTradeRow {
			res, _ := a.strategyReportResult(e, state.Get())
			return strategyTradeRows(res.Trades, sortBy{"time", true}, open.Get(), live)
		}
		ui.Column().Key("bot-panel").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(4, pad, 8, pad), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					base, _ := a.names(a.symbol)
					iv, _ := intervalOf(a.interval)
					ui.Text(lang.T(e.kind.name)).Style(s.FontSize(14), s.FontWeight(700), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
					ui.Text(base+a.after(a.symbol)+" · "+iv.name()).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.NoShrink(true), s.SingleLine(true))
				})
				if a.hasLiveSide(e.ind) {
					a.strategySideSwitch(t, k, "bot-side", id, live)
				}
			})
			tradeReport(rows, strategyTradeRow.listID, func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.DynamicOn(state.Get, func(state strategyReportRange) {
						res, _ := a.strategyReportResult(e, state)
						if live {
							a.liveHead(t, k, state.live, pad)
						}
						a.botFigures(t, k, res, live, pad)
						a.strategyOpenLots(t, k, res, state.price, live, pad)
						a.strategyCurve(t, k, res, live, 96, pad)
						ui.Row().Style(s.Width(s.Fill), s.Padding(2, pad, 4, pad), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(lang.T("已平仓的订单")).Style(s.FontSize(12.5), s.FontWeight(600), s.SingleLine(true))
							ui.Text(strategyTradeCount(res.Trades, live)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
						})
						if len(res.Trades) == 0 {
							ui.Text(strategyNoTrades(live)).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Padding(0, pad, 8, pad))
						}
					})
				})
			}, func(item strategyTradeRow) { a.botTradeRow(t, k, e.ind, item, live, pad) })
			ui.Row().Style(s.Width(s.Fill), s.Height(48), s.NoShrink(true), s.Padding(0, pad), s.Gap(8), s.Align(s.Center), s.BorderColor(k.line), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				if run != nil && run.On {
					ui.Button(lang.T("停止实盘")).Key("bot-stop").Style(s.TextColor(k.down)).OnClick(func() { a.stopLive(id) })
				} else if a.hasLiveSide(e.ind) {
					ui.PrimaryButton(lang.T("应用到实盘")).Key("bot-start").OnClick(func() { a.askLive(id) })
				}
				ui.Box().Style(s.Grow(1))
				ui.Button(lang.T("完整报告")).Key("bot-report").OnClick(func() { a.openStrategyTester(id) })
			})
		})
	})
}

func strategyNoTrades(live bool) string {
	if live {
		return lang.T("还没有真实平仓的订单")
	}
	return lang.T("当前 K 线范围内还没有产生完整平仓交易")
}

// botFigures are the report's figures in two columns.
func (a *application) botFigures(t *ui.Theme, k palette, res *pine.StrategyResult, live bool, pad float32) {
	capital := "—"
	if res.InitialCapital > 0 {
		capital = formatWholeUSD(res.InitialCapital)
	}
	figures := append(strategyFigures(t, k, res), strategyFigure{title: lang.T("总成交"), value: strconv.Itoa(res.TotalTrades), ink: t.Text},
		strategyFigure{title: lang.T("初始资金"), value: capital, ink: t.Text})
	figureBoxes(t, k, figures, live, pad)
}

// figureBoxes has each of figures in a box, two to a row.
func figureBoxes(t *ui.Theme, k palette, figures []strategyFigure, live bool, pad float32) {
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, pad, 8, pad), s.Gap(6)).Children(func() {
		for i := 0; i < len(figures); i += 2 {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, f := range figures[i:min(i+2, len(figures))] {
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(6, 9), s.Gap(1), s.Radius(7), s.Background(k.field)).Children(func() {
						ui.Text(f.title).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.SingleLine(true))
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(sideMoney(live, f.value)).Style(s.FontSize(13), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(f.ink), s.NoShrink(true), s.SingleLine(true))
							ui.Text(sideMoney(live, f.note)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(f.noteInk), s.MinWidth(0), s.SingleLine(true))
						})
					})
				}
			})
		}
	})
}

// botTradeRow is a group of trades, by when it closed, or one of a group's: what
// the order was and where it filled.
func (a *application) botTradeRow(t *ui.Theme, k palette, ind *indicator, item strategyTradeRow, live bool, pad float32) {
	tr, leg := item.tr, item.n == 0
	picked := modelValue(a, func() bool { return a.strategyTradePicked(ind, tr) })
	row := ui.Row().Key(fmt.Sprintf("bot-trade-%d", item.listID())).Label(lang.F("跳转到第 %d 笔交易", tr.ID)).
		Style(s.Width(s.Fill), s.Height(strategyRowH), s.NoShrink(true), s.Padding(0, pad), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer))
	if leg {
		row.Style(s.Background(k.field.Alpha(0.6))).Label(lang.F("明细：第 %d 笔交易", tr.ID))
	}
	if !item.open && (!leg || item.last) { // an open group is one block
		row.Style(s.BorderColor(k.line.Alpha(0.5)), s.BorderWidth(0, 0, 1, 0))
	}
	row.Style(s.Dynamic(func() s.Attr {
		if picked.Get() {
			return s.Background(k.chosen)
		}
		return s.Hover(s.Background(k.hover))
	}))
	row.Children(func() {
		strategyBranch(k, item, pad)
		if leg {
			ui.Text(lang.T(cmp.Or(tr.EntryNote, tr.EntryID))).Style(s.FontSize(12), s.Margin(0, 0, 0, strategyLegIndent), s.MinWidth(0), s.SingleLine(true))
			ui.Text("@ "+a.commaPrice(a.symbol, tr.Entry)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.NoShrink(true), s.SingleLine(true))
		} else {
			ui.Text(time.UnixMilli(tr.ExitTime).In(a.set.Chart.loc()).Format("01-02 15:04")).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.Width(68), s.NoShrink(true), s.SingleLine(true))
			strategySideTag(k, tr.Side)
		}
		ui.Text(strategyQtyText(a.symbol, tr.Qty)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.NoShrink(true), s.SingleLine(true))
		if item.n > 1 {
			a.strategyGroupButton(t, k, item, fmt.Sprintf("×%d", item.n))
		}
		ui.Text(sideMoney(live, formatSignedUSD(tr.PnL))).Style(s.Grow(1), s.TextAlign(s.End), s.FontSize(12), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(k.move(tr.PnL)), s.NoShrink(true), s.SingleLine(true))
	}).OnClick(func() { a.pickReportTrade(ind, tr) })
}

// askLive opens the dialog that sets the strategy trading for real.
func (a *application) askLive(id int64) {
	// Go through the same binding path as the dialog's picker: changing a
	// live strategy must stop an armed run instead of swapping signals under
	// a still-running instance.
	a.chooseStrategy(strategyChoice{indID: id}, true)
	a.autoState().Dialog = true
	a.stratOpen = false
	a.publishUI()
}

// stopLive stops the run of the strategy id on the chart. What it holds stays
// on the account, with its stops.
func (a *application) stopLive(id int64) {
	defer a.publishUI()
	if e, ok := a.strategyEntryByID(id); ok {
		if run := a.liveRunOf(e.ind); run != nil && run.On {
			a.showSide(id, sideLive)
			a.stopRun(run)
		}
	}
}

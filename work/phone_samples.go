package main

import (
	"errors"
	"fmt"
	"html"
	"strconv"
	"time"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

// sendPhoneSamples sends one of every kind of message, made by what makes the
// real ones from trades that never were, each marked as a sample.
func (a *application) sendPhoneSamples() {
	for _, n := range a.phoneSamples() {
		mark := "🧪 <i>" + lang.T("示例消息，不是真实交易") + "</i>\n"
		n.text = mark + n.text
		if n.caption != "" {
			n.caption = mark + n.caption
		}
		a.sendNote(n)
	}
}

func (a *application) phoneSamples() (out []phoneNote) {
	strategy, interval, symbol := "超级趋势策略", "4h", "XAUUSD"
	for _, run := range a.allAutoRuns() {
		if run.Strategy != "" {
			strategy, interval = run.Strategy, run.Interval
			break
		}
	}
	bot, now := lang.T(strategy)+" · "+interval, a.phone.now()
	price, reach := 4000.0, 20.0
	bars, _ := a.phoneBars(symbol, bot)
	if len(bars) > 0 {
		sum := 0.0
		for _, b := range bars {
			sum += b.H - b.L
		}
		price, reach = bars[len(bars)-1].C, max(sum/float64(len(bars)), 0.01)
	}
	const units = goldLot
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
	cents := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	const balance = 1000.0
	position := func(id int, side string, lots, entry, sl, last float64) (trading.Position, trading.Order) {
		p := trading.Position{ID: fmt.Sprint("sample-", id), Symbol: symbol, Side: side, Amount: strconv.FormatFloat(lots, 'f', -1, 64), EntryPrice: num(entry)}
		p.UnrealizedPnL = cents((last - entry) * lots * units * float64(followSideOf(side)))
		stop := trading.Order{PositionID: p.ID, Type: "tpsl"}
		if sl > 0 {
			stop.StopLoss = num(sl)
		}
		return p, stop
	}
	account := func(balance float64) phoneSnap {
		total := trading.Balance{Asset: "USC", Total: cents(balance)}
		return phoneSnap{cfg: trading.Config{Exchange: trading.Exness, Name: lang.T("示例账户")}, balances: []trading.Balance{total, total}, updated: now}
	}
	opened := func(bot, side string, lots, entry, sl float64) {
		n := account(balance)
		p, stop := position(1, side, lots, entry, sl, entry)
		n.orders = append(n.orders, stop)
		out = append(out, a.phoneOpened(n, bot, []trading.Position{p}))
	}
	// legs are lots and entry of what closed at exit, 0 for no price told.
	closed := func(side string, exit float64, legs ...[2]float64) {
		acct, made := &phoneAccount{}, 0.0
		var deals []trading.Deal
		for i, l := range legs {
			p, _ := position(i, side, l[0], l[1], 0, exit)
			acct.Open = append(acct.Open, phoneTrade{ID: p.ID, Symbol: symbol, Side: side, Volume: p.Amount, Entry: p.EntryPrice, Bot: bot})
			if exit > 0 {
				d := trading.Deal{ID: p.ID, PositionID: p.ID, Type: "close", Volume: p.Amount, Price: num(exit), Time: now.Format(time.RFC3339)}
				d.Profit.Amount = p.UnrealizedPnL
				deals, made = append(deals, d), made+realValue(p.UnrealizedPnL)
			}
		}
		text, card := acct.close(account(balance+made), symbol, deals, true, now)
		out = append(out, a.phoneClosedNote(text, card))
	}

	opened(bot, "long", 0.04, price, price-2*reach)
	opened(bot, "long", 0.02, price+reach, price-reach)
	closed("long", price+3*reach, [2]float64{0.04, price}, [2]float64{0.02, price + reach})
	opened(bot, "short", 0.03, price, price+2*reach)
	closed("short", price+2*reach, [2]float64{0.03, price})
	opened("", "long", 0.01, price, 0)
	closed("long", 0, [2]float64{0.02, price})
	out = append(out, phoneNote{text: phoneOrderText(realAction{Kind: "entry", Identity: realIdentity{Config: account(balance).cfg, Symbol: symbol},
		Request: trading.OrderRequest{Symbol: symbol, Side: "buy", Amount: "0.04"}, Strategy: strategy, Interval: interval}, lang.T("保证金不足"), errors.New("sample"))})

	// The answer to /status, a few trades on.
	iv, _ := market.ParseInterval(interval)
	at := func(back int) int64 { return now.UnixMilli() - int64(back)*iv.Ms() }
	book := &liveBook{Start: balance, Units: units, Since: at(50)}
	worth := balance
	for i, tr := range []struct {
		side       int
		lots, move float64 // in reaches, its way
		in, out    int
	}{{1, 0.04, 2.5, 48, 42}, {-1, 0.03, -2, 40, 36}, {-1, 0.03, 1.5, 33, 29}, {1, 0.04, -1, 26, 22}, {1, 0.02, 3, 19, 12}, {-1, 0.02, 1, 9, 5}} {
		pnl := tr.move * reach * tr.lots * units
		worth += pnl
		book.Trades = append(book.Trades, liveTrade{Deal: fmt.Sprint("sample-", i), Side: tr.side, Lots: tr.lots, Entry: price, Exit: price + tr.move*reach*float64(tr.side), PnL: pnl, In: at(tr.in), Out: at(tr.out)})
	}
	n := account(worth)
	p, stop := position(9, "long", 0.03, price-reach/2, price-2*reach, price)
	n.positions, n.orders = []trading.Position{p}, []trading.Order{stop}
	equity := phoneMoney(worth + realValue(p.UnrealizedPnL))
	text := "🟢 " + phoneBold(lang.T("正在实盘运行")) + "\n" + phoneBold(lang.T(strategy)) + html.EscapeString(" · "+symbol+" · "+interval) + a.phoneAsOf(n)
	return append(out, phoneNote{text: text, caption: text, picture: a.phonePicture(phoneCard{title: lang.T(strategy), market: symbol + " · " + interval, res: book.result(bars, iv.Ms()), snap: n,
		positions: n.positions, bot: func(trading.Position) string { return bot }, trades: book.Trades, loc: now.Location(),
		head: liveState{on: true, account: n.cfg.Name, equity: equity, balance: phoneMoney(worth), since: time.UnixMilli(book.Since).In(now.Location()).Format("2006-01-02 15:04")}})})
}

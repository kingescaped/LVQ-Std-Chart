package main

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"candle/lang"
	"candle/trading"
)

// Every trade of an Exness account is told on Telegram, whoever made it: a
// strategy, the user here or in Exness's own app, a stop the exchange
// filled. The account's positions are compared with those told of before,
// and what closed one is read from its deals. What was told of is saved, so
// a stop hit while the program was closed is told at the next start. The
// other exchanges' positions have no IDs: there the orders sent from here
// are told.

type phoneAccount struct {
	Read int64 // when it was as Open has it, Unix ms
	Open []phoneTrade
}

// phoneTrade is a position told of; Told are the deals that closed parts.
type phoneTrade struct {
	ID, Symbol, Side, Volume, Entry string
	Bot                             string   `json:",omitempty"`
	Told                            []string `json:",omitempty"`
}

// phoneAsk is the deals of an account being waited for.
type phoneAsk struct {
	busy  bool
	at    time.Time // not before
	wait  time.Duration
	tries int
}

// phoneAskTries is how often the deals behind a closed position are asked
// for before it is told of without them, about five minutes in all.
const phoneAskTries = 8

// phoneCaptionMax is less than the 1024 characters Telegram takes.
const phoneCaptionMax = 1000

func (a *application) watchPhoneTrades() {
	if p := a.phoneNow(); !p.telegramReady() {
		a.set.Phone.Accounts = nil
		return
	}
	for _, n := range a.phoneSnaps() {
		if n.cfg.Exchange == trading.Exness && !n.updated.IsZero() && n.err == "" {
			a.watchPhoneAccount(n)
		}
	}
}

func (a *application) watchPhoneAccount(n phoneSnap) {
	ph, profile := &a.phone, trading.ProfileID(n.cfg)
	acct := a.set.Phone.Accounts[profile]
	if acct == nil { // what is open already is no news
		acct = &phoneAccount{Read: ph.now().UnixMilli()}
		for _, p := range n.positions {
			acct.Open = append(acct.Open, a.phoneTradeOf(profile, p))
		}
		if a.set.Phone.Accounts == nil {
			a.set.Phone.Accounts = map[string]*phoneAccount{}
		}
		a.set.Phone.Accounts[profile] = acct
		ph.seen[profile] = n.updated
		a.save()
		return
	}
	if n.updated.After(ph.seen[profile]) {
		var fresh []trading.Position
		for _, p := range n.positions {
			if slices.ContainsFunc(acct.Open, func(o phoneTrade) bool { return o.ID == p.ID }) {
				continue
			}
			if a.phoneUnclaimed(profile, p) {
				return // the strategy that sent it takes it at its next poll
			}
			fresh = append(fresh, p)
		}
		ph.seen[profile] = n.updated
		if len(fresh) > 0 {
			for _, p := range fresh {
				acct.Open = append(acct.Open, a.phoneTradeOf(profile, p))
			}
			bot := ""
			for _, p := range fresh {
				bot = cmp.Or(bot, a.phoneBot(profile, p))
			}
			a.sendNote(a.phoneOpened(n, bot, fresh))
			a.save()
		}
	}
	// What closed, or got smaller, since: its deals tell the price and profit.
	symbol := ""
	for _, o := range acct.Open {
		if left := phoneLeft(n.positions, o.ID); left < realValue(o.Volume)-1e-9 {
			symbol = o.Symbol
			break
		}
	}
	if symbol == "" {
		delete(ph.asks, profile)
		acct.Read = ph.now().UnixMilli()
		return
	}
	a.askPhoneDeals(n, acct, symbol)
}

func phoneLeft(positions []trading.Position, id string) float64 {
	for _, p := range positions {
		if p.ID == id {
			return realValue(p.Amount)
		}
	}
	return 0
}

func (a *application) phoneTradeOf(profile string, p trading.Position) phoneTrade {
	return phoneTrade{ID: p.ID, Symbol: p.Symbol, Side: p.Side, Volume: p.Amount, Entry: p.EntryPrice, Bot: a.phoneBot(profile, p)}
}

// phoneBot is the strategy that holds p, "" for a position of the user's own.
func (a *application) phoneBot(profile string, p trading.Position) string {
	f := a.set.AutoTrade.Follow[profile+"|"+p.Symbol]
	if f == nil || p.ID == "" || !slices.ContainsFunc(f.Held, func(h followHeld) bool { return h.ID == p.ID }) {
		return ""
	}
	return lang.T(f.Strategy) + " · " + f.Interval
}

// phoneUnclaimed is whether p may be the entry a running strategy just sent.
func (a *application) phoneUnclaimed(profile string, p trading.Position) bool {
	f := a.set.AutoTrade.Follow[profile+"|"+p.Symbol]
	return f != nil && f.Sent != nil && f.Sent.Side == followSideOf(p.Side) && !slices.Contains(f.Sent.Known, p.ID) &&
		a.phone.now().Sub(f.Sent.At) < 2*followAppear &&
		slices.ContainsFunc(a.runningAutoRuns(), func(run *autoTradeRuntime) bool {
			id, err := a.autoIdentityFor(run)
			return err == nil && trading.ProfileID(id.Config) == profile && id.Symbol == p.Symbol
		})
}

// askPhoneDeals reads symbol's deals since the account was last as told, and
// tells of the positions they closed. A deal can take a moment to be there.
func (a *application) askPhoneDeals(n phoneSnap, acct *phoneAccount, symbol string) {
	ph, profile := &a.phone, trading.ProfileID(n.cfg)
	ask := ph.asks[profile]
	if ask == nil {
		ask = &phoneAsk{}
		ph.asks[profile] = ask
	}
	now := ph.now()
	if ask.busy || now.Before(ask.at) {
		return
	}
	client, err := a.tradingClient(n.cfg)
	if err != nil {
		return
	}
	api, ok := client.(interface {
		ExnessDeals(context.Context, string, time.Time, time.Time) ([]trading.Deal, error)
	})
	if !ok {
		return
	}
	ask.busy = true
	from := time.UnixMilli(acct.Read - exnessClockSlack)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.spawn(func() {
		defer cancel()
		deals, err := api.ExnessDeals(ctx, symbol, from, now)
		a.post(func() {
			ask.busy = false
			ask.wait = min(max(2*ask.wait, 3*time.Second), time.Minute)
			ask.at = ph.now().Add(ask.wait)
			if a.set.Phone.Accounts[profile] != acct {
				return
			}
			if err == nil { // without an answer there is nothing to give up on
				ask.tries++
			}
			if text, card := acct.close(n, symbol, deals, ask.tries >= phoneAskTries, ph.now()); text != "" {
				ask.tries, ask.wait, ask.at = 0, 0, time.Time{}
				a.sendNote(a.phoneClosedNote(text, card))
				a.save()
			}
		})
	})
}

// close takes out what deals closed of symbol's positions of one side, those
// with none too when givenUp, and returns the message that says so.
func (acct *phoneAccount) close(n phoneSnap, symbol string, deals []trading.Deal, givenUp bool, now time.Time) (string, phoneTradeCard) {
	var lines []string
	total, known, count := 0.0, true, 0
	var last time.Time
	bot, side := "", ""
	var legs []phoneLeg
	equity, _, currency := n.money()
	for i := range acct.Open {
		o := &acct.Open[i]
		left, had := phoneLeft(n.positions, o.ID), realValue(o.Volume)
		if o.Symbol != symbol || side != "" && o.Side != side || left >= had-1e-9 {
			continue
		}
		lots, pnl, cost := 0.0, 0.0, 0.0
		for _, d := range deals {
			if d.PositionID != o.ID || d.Type != "close" || slices.Contains(o.Told, d.ID) {
				continue
			}
			o.Told = append(o.Told, d.ID)
			lots += realValue(d.Volume)
			cost += realValue(d.Volume) * realValue(d.Price)
			pnl += realValue(d.Profit.Amount) - math.Abs(realValue(d.Commission))
			if at, err := time.Parse(time.RFC3339, d.Time); err == nil && at.After(last) {
				last = at
			}
		}
		switch {
		case lots > 0:
			total += pnl
			lines = append(lines, fmt.Sprintf("%s lot · %s → %s · %s %s", phoneLots(lots), phoneNumber(o.Entry), phonePriceText(cost/lots), phoneSigned(pnl), currency))
			legs = append(legs, phoneLeg{lots: lots, entry: realValue(o.Entry), exit: cost / lots, pnl: pnl})
			had -= lots
		case givenUp:
			known = false
			lines = append(lines, fmt.Sprintf("%s lot · %s → ?", phoneLots(had-left), phoneNumber(o.Entry)))
			legs = append(legs, phoneLeg{lots: had - left, entry: realValue(o.Entry)})
			had = left
		default:
			continue
		}
		o.Volume = strconv.FormatFloat(max(had, 0), 'f', 8, 64)
		bot, side = cmp.Or(bot, o.Bot), o.Side
		count++
	}
	acct.Open = slices.DeleteFunc(acct.Open, func(o phoneTrade) bool { return realValue(o.Volume) <= 1e-9 })
	if count == 0 {
		return "", phoneTradeCard{}
	}
	icon := "✅"
	if !known {
		icon = "☑️"
	} else if total < 0 {
		icon = "🔻"
	}
	head := lang.F("%s 平仓 %s %s", icon, phoneSide(side), symbol)
	if known {
		head += ": " + sideMoney(true, formatSignedUSD(total)) + " " + currency
	} else {
		lines = append(lines, lang.T("交易所还没有给出成交价，请在交易所核对"))
	}
	if !last.IsZero() && now.Sub(last) > 5*time.Minute {
		lines = append(lines, lang.F("成交于 %s", last.In(now.Location()).Format("02/01 15:04")))
	}
	return strings.Join(append(append([]string{phoneBold(head)}, lines...), n.phoneFoot(bot)...), "\n"),
		phoneTradeCard{side: side, symbol: symbol, bot: bot, result: total, known: known, currency: currency, legs: legs, account: tradingAccountName(n.cfg), equity: equity}
}

func (a *application) phoneClosedNote(text string, card phoneTradeCard) phoneNote {
	note := phoneNote{text: text, caption: text, picture: a.phoneTradePicture(card)}
	if utf8.RuneCountInString(text) > phoneCaptionMax {
		note.caption, _, _ = strings.Cut(text, "\n")
	}
	return note
}

// phoneOpened is the message that says the positions fresh of bot are new.
func (a *application) phoneOpened(n phoneSnap, bot string, fresh []trading.Position) phoneNote {
	var blocks, short []string
	var legs []phoneLeg
	for _, p := range fresh {
		sl, tp := n.guards(p.ID)
		legs = append(legs, phoneLeg{lots: realValue(p.Amount), entry: realValue(p.EntryPrice), sl: realValue(sl), tp: realValue(tp)})
		head := phoneBold(lang.F("%s 开仓 %s %s", phoneIcon(p.Side), phoneSide(p.Side), p.Symbol))
		stop := lang.T("无止损")
		if sl != "" {
			stop = "SL " + phoneNumber(sl)
		}
		short = append(short, head, phoneNumber(p.Amount)+" lot @ "+phoneNumber(p.EntryPrice)+" · "+stop)
		text := head + "\n" +
			phoneTable(append([]string{phoneRow("Volume", phoneNumber(p.Amount)+" lot")}, n.phoneLevels(p)...)...)
		blocks = append(blocks, text)
	}
	foot := n.phoneFoot(bot)
	note := phoneNote{text: strings.Join(append(blocks, foot...), "\n")}
	for _, p := range fresh {
		if p.Side != fresh[0].Side || p.Symbol != fresh[0].Symbol || len(fresh) > phoneLegsMax {
			return note // no one trade to draw
		}
	}
	equity, _, currency := n.money()
	note.caption = strings.Join(append(short, foot...), "\n")
	note.picture = a.phoneTradePicture(phoneTradeCard{opened: true, side: fresh[0].Side, symbol: fresh[0].Symbol, bot: bot, currency: currency, legs: legs, account: tradingAccountName(n.cfg), equity: equity})
	return note
}

// phoneFoot is whose the trade was and what the account has now.
func (n phoneSnap) phoneFoot(bot string) []string {
	equity, _, currency := n.money()
	return []string{"", html.EscapeString(cmp.Or(bot, lang.T("手动交易"))), html.EscapeString(tradingAccountName(n.cfg)) + " · Equity " + phoneBold(phoneMoney(equity)+" "+currency)}
}

func phoneIcon(side string) string {
	if phoneSide(side) == "SELL" {
		return "🔴"
	}
	return "🟢"
}

func phoneSide(side string) string {
	if side == "short" || side == "sell" {
		return "SELL"
	}
	return "BUY"
}

func phoneSigned(v float64) string {
	if v > 0 {
		return "+" + strconv.FormatFloat(v, 'f', 2, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func phoneLots(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

func phonePriceText(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e5)/1e5, 'f', -1, 64)
}

// phoneFailEvery is how long the same failure is not told again: a strategy
// tries an order again every few seconds.
const phoneFailEvery = 30 * time.Minute

// phoneOrder tells of an order sent from here: one that failed, and on an
// exchange whose positions are not watched one that went through.
func (a *application) phoneOrder(action realAction, message string, err error) {
	if !slices.Contains([]string{"entry", "close", "protect"}, action.Kind) || err == nil && (action.Kind == "protect" || action.Identity.Config.Exchange == trading.Exness) {
		return
	}
	if err != nil {
		now, key := a.phone.now(), strings.Join([]string{trading.ProfileID(action.Identity.Config), action.Kind, action.symbol(), action.side(), err.Error()}, "|")
		if at, ok := a.phone.told[key]; ok && now.Sub(at) < phoneFailEvery {
			return
		}
		a.phone.told[key] = now
	}
	a.tellPhone(phoneOrderText(action, message, err))
}

func (r realAction) symbol() string {
	return cmp.Or(r.Request.Symbol, r.Position.Symbol, r.Identity.Symbol)
}

func (r realAction) side() string { return cmp.Or(r.Request.Side, r.Position.Side) }

func phoneOrderText(action realAction, message string, err error) string {
	what := map[string]string{"entry": lang.T("开仓"), "close": lang.T("平仓"), "protect": lang.T("止盈止损")}[action.Kind]
	order := phoneSide(action.side()) + " " + action.symbol() + " · " + cmp.Or(action.Request.Amount, action.Position.Amount)
	lines := []string{"☑️ " + phoneBold(what+" "+order)}
	if err != nil {
		lines = []string{"⚠️ " + phoneBold(lang.F("%s 失败：%s", what, order)), html.EscapeString(message), ""}
	}
	if action.Strategy != "" {
		lines = append(lines, html.EscapeString(lang.T(action.Strategy)+" · "+action.Interval))
	}
	return strings.Join(append(lines, html.EscapeString(tradingAccountName(action.Identity.Config))), "\n")
}

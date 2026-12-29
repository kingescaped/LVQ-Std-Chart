package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"candle/trading"

	"github.com/egoist/mygo/ui"
)

// fakeTelegram is Telegram with one bot, @lvq_test_bot.
type fakeTelegram struct {
	sent    []string
	chats   []int64
	updates []map[string]any
	down    bool
	calls   int
	menus   int

	pictures   [][]byte
	noPictures bool // refuses them
}

const fakeTelegramToken = "123:good-token"

func newFakeTelegram(t *testing.T) (*fakeTelegram, *http.Client) {
	f := &fakeTelegram{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, ok := strings.CutPrefix(r.URL.Path, "/bot"+fakeTelegramToken+"/")
		answer := func(status int, v map[string]any) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(v)
		}
		var body struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
			Offset int64  `json:"offset"`
			Mode   string `json:"parse_mode"`
		}
		var picture []byte
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			body.Text, body.Mode = r.FormValue("caption"), r.FormValue("parse_mode")
			body.ChatID, _ = strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
			if file, _, err := r.FormFile("photo"); err == nil {
				picture, _ = io.ReadAll(file)
			}
		} else {
			json.NewDecoder(r.Body).Decode(&body)
		}
		f.calls++
		switch {
		case f.down:
			answer(502, map[string]any{"ok": false, "description": "Bad Gateway"})
		case !ok:
			answer(401, map[string]any{"ok": false, "description": "Unauthorized"})
		case method == "getMe":
			answer(200, map[string]any{"ok": true, "result": map[string]any{"username": "lvq_test_bot"}})
		case method == "getUpdates":
			out := []map[string]any{}
			for _, u := range f.updates {
				if int64(u["update_id"].(int)) >= body.Offset {
					out = append(out, u)
				}
			}
			f.updates = out
			answer(200, map[string]any{"ok": true, "result": out})
		case method == "setMyCommands":
			f.menus++
			answer(200, map[string]any{"ok": true, "result": true})
		case method == "sendPhoto" && (f.noPictures || len(picture) == 0 || !phoneMarkup(body.Text)):
			answer(400, map[string]any{"ok": false, "description": "Bad Request: IMAGE_PROCESS_FAILED"})
		case method == "sendPhoto":
			f.pictures = append(f.pictures, picture)
			f.sent, f.chats = append(f.sent, body.Text), append(f.chats, body.ChatID)
			answer(200, map[string]any{"ok": true, "result": map[string]any{}})
		case method == "sendMessage" && body.Mode == "HTML" && !phoneMarkup(body.Text):
			answer(400, map[string]any{"ok": false, "description": "Bad Request: can't parse entities"})
		case method == "sendMessage":
			f.sent, f.chats = append(f.sent, body.Text), append(f.chats, body.ChatID)
			answer(200, map[string]any{"ok": true, "result": map[string]any{}})
		}
	}))
	t.Cleanup(srv.Close)
	was := telegramAPI
	telegramAPI = srv.URL
	t.Cleanup(func() { telegramAPI = was })
	return f, srv.Client()
}

// phoneMarkup is whether Telegram takes text as HTML: tags it knows, closed
// in turn, and every other < and & escaped.
func phoneMarkup(text string) bool {
	var open []string
	for _, m := range regexp.MustCompile(`<(/?)([^<>]*)>|<|>|&(?:lt|gt|amp|quot|#\d+);|&`).FindAllStringSubmatch(text, -1) {
		switch {
		case m[0] == "<" || m[0] == ">" || m[0] == "&":
			return false
		case m[2] == "":
		case !slices.Contains([]string{"b", "i", "pre", "code"}, m[2]):
			return false
		case m[1] == "":
			open = append(open, m[2])
		case len(open) == 0 || open[len(open)-1] != m[2]:
			return false
		default:
			open = open[:len(open)-1]
		}
	}
	return len(open) == 0
}

// phoneRows are the rows of the tables in text, their spaces as one.
func phoneRows(text string) string {
	return regexp.MustCompile(` +`).ReplaceAllString(html.UnescapeString(text), " ")
}

// postsAfter has a's background work done at once, and what it posts run only
// once it has returned, as the main thread may well do.
func postsAfter(a *application) {
	post := a.post
	a.spawn = func(fn func()) {
		var posted []func()
		was := a.post
		a.post = func(fn func()) { posted = append(posted, fn) }
		fn()
		a.post = was
		for _, fn := range posted {
			post(fn)
		}
	}
}

// phoneRig is a followRig whose trades go to a fake Telegram.
func phoneRig(t *testing.T) (*followRig, *fakeTelegram) {
	r := planRig(t, 1000)
	f, client := newFakeTelegram(t)
	r.a.webhookHTTP = client
	f.noPictures = true // what most tests read is the text
	r.a.phone.now = func() time.Time { return r.now }
	r.a.set.Phone = phoneSettings{Telegram: true, Token: fakeTelegramToken, Chat: 77}
	r.polled = r.a.servePhone
	postsAfter(r.a)
	return r, f
}

func (f *fakeTelegram) take() []string {
	out := f.sent
	f.sent = nil
	return out
}

// Each entry is told with its lots, price, stop and strategy, and the
// positions a signal closes together in one message with what they made.
func TestPhoneTellsTrades(t *testing.T) {
	r, f := phoneRig(t)
	r.plan(0, 4)
	got := f.take()
	if len(got) != 1 {
		t.Fatalf("after one entry: %q", got)
	}
	d := r.b.open[0]
	for _, want := range []string{"🟢", "BUY XAUUSDc</b>", "Volume 0.1 lot\n", "进场价 " + fmtFloat(d.entry) + "\nSL 3", "Plan · 4h", "USC"} {
		if !strings.Contains(phoneRows(got[0]), want) {
			t.Errorf("no %q in %q", want, got[0])
		}
	}
	if f.chats[0] != 77 {
		t.Errorf("sent to chat %d", f.chats[0])
	}
	r.plan(5, 6)
	if got = f.take(); len(got) != 1 || !strings.Contains(got[0], "0.06 lot") {
		t.Fatalf("after the add: %q", got)
	}
	r.b.mute = true // the deals come later
	for n := 7; len(r.b.open) > 0; n++ {
		r.plan(n, n)
	}
	if got = f.take(); len(got) != 0 {
		t.Fatalf("closed, untold: %q", got)
	}
	r.b.mute = false
	r.now = r.now.Add(time.Minute)
	r.poll(1, true)
	got = f.take()
	if len(got) != 1 {
		t.Fatalf("after the close: %q", got)
	}
	total := 0.0
	for _, d := range r.b.closed {
		total += d.pnl(d.exit) - r.b.fee*d.exit*d.lots*100
	}
	for _, want := range []string{"BUY XAUUSDc: " + sideMoney(true, formatSignedUSD(total)) + " USC", "0.1 lot · ", "0.06 lot · ", " → " + phonePriceText(r.b.closed[0].exit), "Plan · 4h"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("no %q in %q", want, got[0])
		}
	}
	r.poll(3, true)
	if got = f.take(); len(got) != 0 {
		t.Fatalf("told again: %q", got)
	}
}

// What was open when the messages were turned on is no news; a stop filled
// and a position opened by hand are, also while the program was closed.
func TestPhoneTellsWhatHappenedMeanwhile(t *testing.T) {
	r, f := phoneRig(t)
	r.a.set.Phone.Telegram = false
	r.plan(0, 4)
	r.a.set.Phone.Telegram = true
	r.poll(2, true)
	if got := f.take(); len(got) != 0 {
		t.Fatalf("turned on over an open position: %q", got)
	}
	raw, _ := json.Marshal(r.a.set.Phone)
	r.a.set.Phone = phoneSettings{}
	json.Unmarshal(raw, &r.a.set.Phone)
	r.a.phone = newPhoneState()
	r.a.phone.now = func() time.Time { return r.now }
	r.now = r.now.Add(20 * 24 * time.Hour)
	d := r.b.open[0]
	r.b.price = d.sl
	r.b.drop(d, d.sl)
	r.now = r.now.Add(time.Hour)
	r.b.add("sell", 0.03, 0)
	r.poll(2, false)
	got := f.take()
	if len(got) != 2 || !strings.Contains(got[0], "🔴") || !strings.Contains(got[0], "手动交易") || !strings.Contains(got[0], "无止损") {
		t.Fatalf("after the restart: %q", got)
	}
	if !strings.Contains(got[1], phonePriceText(d.sl)) || !strings.Contains(got[1], "成交于") || !strings.Contains(got[1], "Plan") {
		t.Fatalf("the stop: %q", got[1])
	}
	// A part, then the rest.
	hand := r.b.open[0]
	part := *hand
	part.lots, hand.lots = 0.01, 0.02
	r.b.settle(part, r.b.price)
	r.poll(1, false)
	if got = f.take(); len(got) != 1 || !strings.Contains(got[0], "0.01 lot") {
		t.Fatalf("the part: %q", got)
	}
	r.b.drop(hand, r.b.price)
	r.poll(1, false)
	if got = f.take(); len(got) != 1 || !strings.Contains(got[0], "0.02 lot") || len(r.a.set.Phone.Accounts["ex"].Open) != 0 {
		t.Fatalf("the rest: %q", got)
	}
}

// A close the exchange never tells the deals of is told without them.
func TestPhoneGivesUpOnDeals(t *testing.T) {
	r, f := phoneRig(t)
	r.plan(0, 4)
	f.take()
	r.b.mute = true
	r.b.drop(r.b.open[0], r.b.price)
	for range phoneAskTries {
		r.now = r.now.Add(time.Minute)
		r.poll(1, false)
	}
	if got := f.take(); len(got) != 1 || !strings.Contains(got[0], "→ ?") {
		t.Fatalf("%q", got)
	}
}

// A refused order is told once however often the strategy tries it, and
// messages wait for Telegram to come back.
func TestPhoneTellsFailuresOnce(t *testing.T) {
	r, f := phoneRig(t)
	f.down = true
	id, _ := r.a.autoIdentityFor(r.run)
	action := realAction{Kind: "entry", Identity: id, Auto: true, Strategy: "Follow", Interval: "4h", Request: trading.OrderRequest{Symbol: "XAUUSDc", Side: "buy", Amount: "0.10"}}
	for range 3 {
		r.a.notifyRealTrade(action, "refused", errors.New("no money"))
	}
	r.a.notifyRealTrade(action, "done", nil) // told from the position
	if len(r.a.phone.out) != 1 || r.a.phone.sendErr == "" {
		t.Fatalf("waiting %q, error %q", r.a.phone.out, r.a.phone.sendErr)
	}
	f.down = false
	r.a.sendPhone()
	if got := f.take(); len(got) != 0 {
		t.Fatal("tried again at once")
	}
	r.now = r.now.Add(phoneRetryMx)
	r.a.sendPhone()
	if got := f.take(); len(got) != 1 || !strings.Contains(got[0], "⚠️") || !strings.Contains(got[0], "refused") || r.a.phone.sendErr != "" {
		t.Fatalf("%q, error %q", got, r.a.phone.sendErr)
	}
}

// Only the person who says the code the settings show is connected, and
// stays so when the settings are closed without 确认.
func TestPhonePairing(t *testing.T) {
	a := testApp()
	f, client := newFakeTelegram(t)
	a.webhookHTTP = client
	postsAfter(a)
	a.openSettings()
	a.set.Phone.Token = "999:other-token"
	a.pairTelegram()
	if a.phone.pair != nil || !strings.Contains(a.phone.pairText, "Bot Token") || strings.Contains(a.phone.pairText, "other-token") {
		t.Fatalf("a wrong token: %q", a.phone.pairText)
	}
	a.set.Phone.Token = fakeTelegramToken
	message := func(id int, chat int64, text string) map[string]any {
		return map[string]any{"update_id": id, "message": map[string]any{"text": text, "chat": map[string]any{"id": chat, "first_name": fmt.Sprint("User", chat)}}}
	}
	f.updates = []map[string]any{message(5, 1, "/start"), message(6, 2, "/start 00")}
	a.spawn = func(fn func()) { fn() }
	post := a.post
	a.post = func(fn func()) { // the code is known once the bot is
		post(fn)
		if p := a.phone.pair; p != nil && p.bot == "lvq_test_bot" && len(f.updates) < 3 {
			f.updates = append(f.updates, message(7, 3, "/start "+p.code))
		}
	}
	a.pairTelegram()
	if p := a.set.Phone; p.Chat != 3 || p.ChatName != "User3" || !p.telegramReady() {
		t.Fatalf("connected %+v, %q", p, a.phone.pairText)
	}
	if len(f.updates) != 0 {
		t.Errorf("the bot still holds %v", f.updates)
	}
	a.closeSettings(false)
	if got := f.take(); !a.set.Phone.telegramReady() || len(got) != 1 {
		t.Fatalf("after 取消: %+v, %q", a.set.Phone, got)
	}
}

// The user's chat is answered with what the account and the strategy are now,
// once however often it asked; no other chat, and nothing asked long ago.
func TestPhoneStatus(t *testing.T) {
	r, f := phoneRig(t)
	r.plan(0, 6)
	f.take()
	ask := func(id int, chat, ago int64, text string) {
		f.updates = append(f.updates, map[string]any{"update_id": id, "message": map[string]any{"text": text, "date": r.now.Unix() - ago, "chat": map[string]any{"id": chat}}})
	}
	ask(1, 5, 1, "/status")
	ask(2, 77, 3600, "/status")
	r.a.listenPhone()
	if got := f.take(); len(got) != 0 {
		t.Fatalf("answered a stranger or an old question: %q", got)
	}
	ask(3, 77, 2, "/status@lvq_test_bot")
	ask(4, 77, 1, "Status")
	r.a.listenPhone()
	got := f.take()
	if len(got) != 1 || f.chats[len(f.chats)-1] != 77 {
		t.Fatalf("answers: %q", got)
	}
	floating := 0.0
	for _, d := range r.b.open {
		floating += d.pnl(r.a.bars[len(r.a.bars)-1].C)
		if want := fmt.Sprintf("🟢 <b>BUY %s lot</b> · <b>%s</b>\n<pre>进场价 %s\nSL 3100.123</pre>", fmtFloat(d.lots), sideMoney(true, formatSignedUSD(d.pnl(r.a.bars[len(r.a.bars)-1].C))), fmtFloat(d.entry)); !strings.Contains(phoneRows(got[0]), want) {
			t.Errorf("no %q in\n%s", want, got[0])
		}
	}
	for _, want := range []string{"账户权益 " + phoneMoney(r.b.balance+floating) + " USC\n账户余额 " + phoneMoney(r.b.balance) + " USC\n", "🟢 <b>正在实盘运行</b>\n<b>Plan</b> · XAUUSDc · 4h\n", "总成交 0\n初始资金 1,000</pre>", "</b> (2)", "还没有真实平仓的订单"} {
		if !strings.Contains(phoneRows(got[0]), want) {
			t.Errorf("no %q in\n%s", want, got[0])
		}
	}
	if strings.Contains(got[0], "123456") {
		t.Error("the account's number is in it")
	}
	r.a.listenPhone()
	ask(5, 77, 0, "hello")
	r.a.listenPhone()
	if got = f.take(); len(got) != 1 || !strings.Contains(got[0], "发送 /status") || f.menus != 1 {
		t.Fatalf("%q, commands set %d times", got, f.menus)
	}

	r.plan(7, 16)
	f.take()
	book := r.a.liveBookOf(&r.a.indicators[0])
	res := r.a.liveResult(&r.a.indicators[0])
	texts := func() (out []string) {
		for _, n := range r.a.phoneStatus() {
			out = append(out, n.text)
		}
		return out
	}
	status := func() string { return phoneRows(strings.Join(texts(), "\n")) }
	for _, want := range []string{"净利润 " + sideMoney(true, formatSignedUSD(res.NetProfit)), "胜 / 负 " + fmt.Sprintf("%d / %d", res.WinningTrades, res.LosingTrades),
		"盈亏比 ", "最大回撤 -", "总成交 " + fmt.Sprint(len(book.Trades)), "资金曲线"} {
		if got := status(); res.TotalTrades == 0 || !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	// The newest four of more, the last one first.
	for i := range 6 {
		tr := book.Trades[len(book.Trades)-1]
		tr.Deal, tr.PnL, tr.Out = fmt.Sprint("x/", i), float64(1000+i), tr.Out+3_600_000
		book.Trades = append(book.Trades, tr)
	}
	got = texts()
	if !strings.Contains(got[0], "+1,005\n") || !strings.Contains(got[0], "+1,002") || strings.Contains(got[0], "+1,001") || strings.Index(got[0], "+1,005") > strings.Index(got[0], "+1,002") {
		t.Errorf("the newest trades:\n%s", got[0])
	}
	for _, line := range strings.Split(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(strings.Join(regexp.MustCompile(`(?s)<pre>.*?</pre>`).FindAllString(got[0], -1), "\n"), ""), "\n") {
		if n := utf8.RuneCountInString(line); n > phoneWidth {
			t.Errorf("%d characters: %q", n, line)
		}
	}
	t.Log("\n" + got[0])
	r.a.stopRun(r.run)
	if got := status(); strings.Contains(got, "🟢 <b>正在") || !strings.Contains(got, "⏸ <b>实盘未运行</b>") {
		t.Errorf("a stopped strategy runs:\n%s", got)
	}
	r.a.realTrade.On = false
	if got := status(); !strings.Contains(got, "真实交易未开启") || !strings.Contains(got, "账户权益 —") {
		t.Errorf("with live trading off:\n%s", got)
	}
	r.a.autoTrade.Interval = "1w" // on no chart
	status()
	r.a.autoTrade = autoTradeRuntime{}
	if got := texts(); len(got) != 1 || !strings.Contains(got[0], "没有策略在运行") {
		t.Errorf("with no strategy: %q", got)
	}
}

// The strategy is answered with a picture of the live column: its boxes, the
// curve, what is held and the four trades that closed last.
func TestPhonePicture(t *testing.T) {
	r, f := phoneRig(t)
	f.noPictures = false
	r.plan(0, 4)
	r.plan(5, 16)
	f.take()
	f.pictures = nil
	book := r.a.liveBookOf(&r.a.indicators[0])
	for i := range 6 {
		tr := book.Trades[len(book.Trades)-1]
		tr.Deal, tr.PnL, tr.Out = fmt.Sprint("x/", i), float64(1000+i), tr.Out+3_600_000
		book.Trades = append(book.Trades, tr)
	}
	for _, n := range r.a.phoneStatus() {
		r.a.sendNote(n)
	}
	got := f.take()
	if len(got) != 1 || len(f.pictures) != 1 || !strings.Contains(got[0], "🟢 <b>正在实盘运行</b>") || strings.Contains(got[0], "<pre>") {
		t.Fatalf("%d pictures over %q", len(f.pictures), got)
	}
	img, err := png.Decode(bytes.NewReader(f.pictures[0]))
	if err != nil || img.Bounds().Dx() != phoneCardW*phoneCardScale || img.Bounds().Dy() < 1000 || img.Bounds().Dy() >= phoneCardMaxH*phoneCardScale {
		t.Fatalf("picture %v, error %v", img.Bounds(), err)
	}

	snap := r.a.phoneSnaps()[0]
	_, card := r.a.phoneRunStatus(r.run, trading.ProfileID(snap.cfg), snap, true)
	tt := ui.NewTesterWith(func() { r.a.phoneCardView(ui.DarkTheme(), paletteFor(true), *card) }, phoneCardW, phoneCardMaxH, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.Frame()
	res := r.a.liveResult(&r.a.indicators[0])
	for _, want := range []string{"Plan", "XAUUSDc · 4h", "正在实盘运行", "净利润", sideMoney(true, formatSignedUSD(res.NetProfit)), "胜率", "盈亏比", "最大回撤", "总成交", "初始资金",
		"资金曲线与回撤", "持仓中的订单", "已平仓的订单", "+1,005.00", "+1,002.00"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("no %q in the picture", want)
		}
	}
	if _, ok := tt.Find("+1,001.00"); ok {
		t.Error("a fifth trade in the picture")
	}

	// A picture Telegram will not have goes as text.
	f.noPictures = true
	r.a.sendNote(r.a.phoneStatus()[0])
	if got := f.take(); len(got) != 1 || !strings.Contains(got[0], "<pre>") || r.a.phone.sendErr != "" {
		t.Fatalf("%q, error %q", got, r.a.phone.sendErr)
	}
}

// An entry and a close come with a picture of the trade, over a caption that
// says the same in short.
func TestPhoneTradePictures(t *testing.T) {
	r, f := phoneRig(t)
	f.noPictures = false
	r.plan(0, 4)
	got := f.take()
	d := r.b.open[0]
	if len(got) != 1 || len(f.pictures) != 1 || !strings.Contains(got[0], "BUY XAUUSDc</b>\n0.1 lot @ "+fmtFloat(d.entry)+" · SL ") || strings.Contains(got[0], "<pre>") || !strings.Contains(got[0], "Plan · 4h") {
		t.Fatalf("%d pictures over %q", len(f.pictures), got)
	}
	f.pictures = nil
	for n := 5; len(r.b.open) > 0; n++ {
		r.plan(n, n)
	}
	got = f.take()
	if last := got[len(got)-1]; len(got) != len(f.pictures) || !strings.Contains(last, "平仓 BUY XAUUSDc: ") {
		t.Fatalf("%d pictures over %q", len(f.pictures), got)
	}
	for _, data := range f.pictures {
		if img, err := png.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() != phoneCardW*phoneCardScale || img.Bounds().Dy() < 600 || img.Bounds().Dy() > 1600 {
			t.Errorf("picture %v, error %v", img, err)
		}
	}
	if bars, interval := r.a.phoneBars("XAUUSDc", "Plan · 4h"); len(bars) != phoneChartBars || interval != "4h" {
		t.Errorf("%d candles of %q", len(bars), interval)
	}

	shown := func(c phoneTradeCard, want ...string) {
		t.Helper()
		tt := ui.NewTesterWith(func() { r.a.phoneTradeView(ui.DarkTheme(), paletteFor(true), c, nil, "") }, phoneCardW, phoneCardMaxH, ui.TesterOptions{Dark: true})
		defer tt.Close()
		tt.Frame()
		for _, w := range want {
			if _, ok := tt.Find(w); !ok {
				t.Errorf("no %q in the picture", w)
			}
		}
	}
	// 0.1 lot of 100 ounces, 50 under the entry: 500 lost of 1,000.
	shown(phoneTradeCard{opened: true, side: "long", symbol: "XAUUSDc", equity: 1000, legs: []phoneLeg{{lots: 0.1, entry: 4000, sl: 3950}}}, "开仓 BUY", "0.1 lot", "4,000", "3,950", "-500.00", "-50.0%", "手动交易")
	shown(phoneTradeCard{opened: true, side: "short", symbol: "XAUUSDc", equity: 1000, legs: []phoneLeg{{lots: 0.1, entry: 4000}}}, "开仓 SELL", "无止损")
	shown(phoneTradeCard{side: "long", symbol: "XAUUSDc", known: true, result: 12.5, bot: "Plan · 4h", legs: []phoneLeg{{lots: 0.1, entry: 4000, exit: 4001.25, pnl: 12.5}}}, "平仓成交 BUY", "+12.50", "4,000 → 4,001.25", "Plan · 4h")
	shown(phoneTradeCard{side: "long", symbol: "XAUUSDc", legs: []phoneLeg{{lots: 0.1, entry: 4000}}}, "4,000 → ?")
}

// The samples are one of each message, marked, asked for by the user's chat;
// they leave nothing behind.
func TestPhoneSamples(t *testing.T) {
	r, f := phoneRig(t)
	for _, refuses := range []bool{false, true} {
		f.noPictures, f.pictures = refuses, nil
		before, _ := json.Marshal(r.a.set)
		f.updates = append(f.updates, map[string]any{"update_id": len(f.sent) + 50 + int(r.a.phone.offset), "message": map[string]any{"date": r.now.Unix(), "text": "/test", "chat": map[string]any{"id": 77}}})
		r.a.listenPhone()
		got := f.take()
		if after, _ := json.Marshal(r.a.set); string(after) != string(before) {
			t.Error("the samples changed the settings")
		}
		if len(got) != 9 || r.a.phone.sendErr != "" || len(r.b.open) != 0 {
			t.Fatalf("%d messages, error %q, %d orders: %q", len(got), r.a.phone.sendErr, len(r.b.open), got)
		}
		if want := 8; !refuses && len(f.pictures) != want {
			t.Errorf("%d pictures, want %d", len(f.pictures), want)
		}
		for i, want := range []string{"开仓 BUY", "开仓 BUY", "✅ 平仓 BUY", "开仓 SELL", "🔻 平仓 SELL", "无止损", "☑️ 平仓 BUY", "保证金不足", "正在实盘运行"} {
			if !strings.Contains(got[i], want) || !strings.HasPrefix(got[i], "🧪 <i>示例消息") {
				t.Errorf("message %d has no %q: %s", i, want, got[i])
			}
		}
	}
}

// What the exchange says may look like markup. It is sent as it is, and a
// text Telegram takes for bad markup goes without any.
func TestPhoneMarkup(t *testing.T) {
	r, f := phoneRig(t)
	id, _ := r.a.autoIdentityFor(r.run)
	r.a.notifyRealTrade(realAction{Kind: "entry", Identity: id, Request: trading.OrderRequest{Symbol: "A<B", Side: "buy", Amount: "1"}}, "price < stop & more", errors.New("x"))
	if got := f.take(); len(got) != 1 || !strings.Contains(got[0], "<b>") || !strings.Contains(got[0], "price &lt; stop &amp; more") {
		t.Fatalf("%q", got)
	}
	r.a.tellPhone("<b>1 < 2</b>")
	if got := f.take(); len(got) != 1 || got[0] != "1 < 2" || r.a.phone.sendErr != "" {
		t.Fatalf("%q, error %q", got, r.a.phone.sendErr)
	}
}

// A failure to listen waits before the next try, and a request hung up on,
// as for connecting again, leaves its answer unread.
func TestPhoneListensAgain(t *testing.T) {
	r, f := phoneRig(t)
	f.noPictures = false
	f.down = true
	r.a.listenPhone()
	if r.a.phone.listenErr == "" || r.a.phone.listen != nil {
		t.Fatalf("error %q", r.a.phone.listenErr)
	}
	f.down, f.calls = false, 0
	r.a.listenPhone()
	if f.calls != 0 {
		t.Fatal("asked again at once")
	}
	r.now = r.now.Add(time.Minute)
	var late func()
	spawn := r.a.spawn
	r.a.spawn = func(fn func()) { late = fn }
	r.a.listenPhone()
	r.a.stopListening()
	f.updates = []map[string]any{{"update_id": 9, "message": map[string]any{"text": "/status", "date": r.now.Unix(), "chat": map[string]any{"id": 77}}}}
	late()
	if len(f.take()) != 0 || r.a.phone.offset != 0 {
		t.Fatal("a request hung up on was answered")
	}
	r.a.spawn = spawn
	r.a.listenPhone()
	if got := f.take(); len(got) != 1 || len(f.pictures) != 1 || r.a.phone.listenErr != "" {
		t.Fatalf("answered %q, error %q", got, r.a.phone.listenErr)
	}
	r.a.set.Phone.Telegram, f.calls = false, 0
	r.a.servePhone()
	if f.calls != 0 {
		t.Fatal("a bot turned off is asked")
	}
}

// The token is in the vault, not in the file, and typing
// in the settings changes nothing until 确认.
func TestPhoneSettingsKept(t *testing.T) {
	useVault(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	s := defaultSettings()
	s.Phone = phoneSettings{Telegram: true, Token: "tok-secret", Chat: 5}
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	if s.Phone.Token != "tok-secret" {
		t.Fatal("saving emptied the settings in use")
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "tok-secret") {
		t.Fatalf("in the file:\n%s", data)
	}
	got := loadSettings(file)
	if got.Phone.Token != "tok-secret" || got.Phone.Chat != 5 {
		t.Fatalf("read back %+v", got.Phone)
	}
	a := testAppFrom(got)
	a.openSettings()
	a.set.Phone.Token = "half"
	if a.phoneNow().Token != "tok-secret" || a.current().Phone.Token != "tok-secret" {
		t.Fatal("what is being typed is used already")
	}
	a.closeSettings(false)
	if a.set.Phone.Token != "tok-secret" {
		t.Fatalf("after 取消: %+v", a.set.Phone)
	}
}

func TestPhonePageOfSettings(t *testing.T) {
	a := testApp()
	a.set.Phone = phoneSettings{Telegram: true, Token: "t", Chat: 5, ChatName: "Me"}
	tt := newTester(a, true)
	openSettings(t, tt, "手机")
	for _, want := range []string{"已连接：Me", "发送示例消息"} {
		if !tt.HasText(want) {
			t.Errorf("no %q", want)
		}
	}
	shot(t, tt, "phone-settings")
	click(t, tt, "启用 Telegram Bot")
	if a.set.Phone.Telegram {
		t.Fatal("the bot's switch does nothing")
	}
}

package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// What the user follows from a phone, with a Telegram bot of their own: a
// message for every trade (phone_trades.go), and the accounts and strategies
// as they are now when they ask with /status. The bot answers that one chat
// only, and knows nothing that places an order.

// phoneSettings are this machine's: no export or sync folder has them.
type phoneSettings struct {
	Telegram bool   `json:",omitempty"` // the bot is on
	Token    string `json:",omitempty"` // the user's bot; in the vault where there is one, as TqPass is
	TokenIn  string `json:",omitempty"`
	Chat     int64  `json:",omitempty"` // where its messages go
	ChatName string `json:",omitempty"`
	// Accounts are the positions told of, by account.
	Accounts map[string]*phoneAccount `json:",omitempty"`
}

const phoneTokenKey = "telegram-token"

// phoneNote is a message, its text Telegram's HTML. With a picture that is
// what is sent, over its caption, and the text only if Telegram won't have it.
type phoneNote struct {
	text, caption string
	picture       []byte // PNG
}

// phoneState is what the bot keeps in memory only.
type phoneState struct {
	out      []phoneNote // to send, oldest first
	sending  bool
	sendAt   time.Time // not before, after a failure
	sendWait time.Duration
	sendErr  string

	pair     *phonePair
	pairText string
	pairOK   bool

	listen    *phoneListen // the request waiting for a message, if any
	listenAt  time.Time    // not before, after a failure
	listenErr string
	heard     string // the bot offset and menu are of
	offset    int64  // the first update not read yet
	menu      bool   // Telegram knows the commands

	seen map[string]time.Time // the snapshot last compared, by account
	asks map[string]*phoneAsk // the deals asked for, by account
	told map[string]time.Time // failures told, not to repeat them
	now  func() time.Time
}

func newPhoneState() phoneState {
	return phoneState{seen: map[string]time.Time{}, asks: map[string]*phoneAsk{}, told: map[string]time.Time{}, now: time.Now}
}

// phoneListen is a request waiting for the user's next message.
type phoneListen struct{ cancel context.CancelFunc }

// phonePair is a bot waiting for its user to say code to it.
type phonePair struct {
	token, bot, code string
	cancel           context.CancelFunc
}

const (
	phoneTick    = time.Second
	phoneRetry   = 5 * time.Second
	phoneRetryMx = 5 * time.Minute
	phoneOutMax  = 50
	phonePoll    = 10 // seconds Telegram holds a request for a message
	// phoneStale is how old a question may be to be answered: those asked
	// while the program was closed are not, the clocks may differ a little.
	phoneStale = 3 * time.Minute
)

// phoneNow are the phone's settings in use: not the ones being typed.
func (a *application) phoneNow() phoneSettings {
	if a.editing {
		return a.phoneBefore
	}
	return a.set.Phone
}

func (p phoneSettings) telegramReady() bool { return p.Telegram && p.Token != "" && p.Chat != 0 }

// startPhone has the phone served from now on.
func (a *application) startPhone() {
	a.spawn(func() {
		for range time.Tick(phoneTick) {
			a.post(a.servePhone)
		}
	})
}

func (a *application) servePhone() {
	a.watchPhoneTrades()
	a.sendPhone()
	a.listenPhone()
}

// ---- Telegram

// telegramRefusal is Telegram's answer to a request it did not like.
type telegramRefusal string

func (e telegramRefusal) Error() string { return string(e) }

var phoneTags = regexp.MustCompile(`</?[a-z]+>`)

var telegramAPI = "https://api.telegram.org"

// telegramBody is params as Telegram reads them: JSON, or a form when one of
// them is a file's bytes.
func telegramBody(params map[string]any) (body *bytes.Buffer, kind string, err error) {
	body = &bytes.Buffer{}
	form := multipart.NewWriter(body)
	file := false
	for name, v := range params {
		if data, ok := v.([]byte); ok {
			file = true
			w, err := form.CreateFormFile(name, name+".png")
			if err != nil {
				return nil, "", err
			}
			w.Write(data)
		}
	}
	if !file {
		body.Reset()
		return body, "application/json", json.NewEncoder(body).Encode(params)
	}
	for name, v := range params {
		if _, ok := v.([]byte); !ok {
			form.WriteField(name, fmt.Sprint(v))
		}
	}
	return body, form.FormDataContentType(), form.Close()
}

// telegram calls method of token's bot. No error carries the token, which
// is in the address.
func telegram(ctx context.Context, c *http.Client, token, method string, params map[string]any, out any) error {
	body, kind, err := telegramBody(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPI+"/bot"+url.PathEscape(token)+"/"+method, body)
	if err != nil {
		return errors.New(lang.T("Bot Token 格式不对"))
	}
	req.Header.Set("Content-Type", kind)
	res, err := c.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return errors.New(lang.F("连不上 Telegram：%s", err))
	}
	defer res.Body.Close()
	var got struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&got); err != nil {
		return errors.New(lang.F("连不上 Telegram：%s", "HTTP "+strconv.Itoa(res.StatusCode)))
	}
	switch {
	case got.OK && out == nil:
		return nil
	case got.OK:
		return json.Unmarshal(got.Result, out)
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusNotFound:
		return errors.New(lang.T("Telegram 不认识这个 Bot Token"))
	}
	return telegramRefusal(lang.F("Telegram 拒绝：%s", got.Description))
}

// tellPhone queues text, Telegram's HTML, for the user's chat.
func (a *application) tellPhone(text string) { a.sendNote(phoneNote{text: text}) }

func (a *application) sendNote(note phoneNote) {
	if !a.phoneNow().telegramReady() {
		return
	}
	if a.phone.out = append(a.phone.out, note); len(a.phone.out) > phoneOutMax {
		a.phone.out = a.phone.out[len(a.phone.out)-phoneOutMax:]
	}
	a.sendPhone()
}

// sendPhone sends the oldest message; one that fails is tried again, ever
// more rarely.
func (a *application) sendPhone() {
	ph, p := &a.phone, a.phoneNow()
	if !p.telegramReady() {
		ph.out = nil
		return
	}
	if ph.sending || len(ph.out) == 0 || ph.now().Before(ph.sendAt) {
		return
	}
	note, client := ph.out[0], a.webhookHTTP
	ph.out, ph.sending = ph.out[1:], true
	a.spawn(func() {
		err := note.send(client, p)
		a.post(func() {
			ph.sending = false
			if err != nil {
				ph.out = append([]phoneNote{note}, ph.out...)
				ph.sendWait = min(max(2*ph.sendWait, phoneRetry), phoneRetryMx)
				ph.sendAt, ph.sendErr = ph.now().Add(ph.sendWait), err.Error()
			} else {
				ph.sendWait, ph.sendAt, ph.sendErr = 0, time.Time{}, ""
				a.sendPhone()
			}
			a.publishUI()
		})
	})
}

// send sends n. Telegram's refusal of how it looks must not hold up the
// messages after it: a plainer one goes instead.
func (n phoneNote) send(client *http.Client, p phoneSettings) error {
	ctx := context.Background()
	refused := func(err error) bool { _, ok := err.(telegramRefusal); return ok }
	if len(n.picture) > 0 {
		err := telegram(ctx, client, p.Token, "sendPhoto", map[string]any{"chat_id": p.Chat, "caption": n.caption, "parse_mode": "HTML", "photo": n.picture}, nil)
		if !refused(err) {
			return err
		}
	}
	message := map[string]any{"chat_id": p.Chat, "text": n.text, "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true}}
	err := telegram(ctx, client, p.Token, "sendMessage", message, nil)
	if refused(err) {
		delete(message, "parse_mode")
		message["text"] = html.UnescapeString(phoneTags.ReplaceAllString(n.text, ""))
		err = telegram(ctx, client, p.Token, "sendMessage", message, nil)
	}
	return err
}

// pairTelegram looks the typed bot up and waits for the user to say its code
// to it, which tells their chat from any other person's.
func (a *application) pairTelegram() {
	defer a.publishUI()
	ph := &a.phone
	a.stopPairing()
	a.stopListening()
	token := strings.TrimSpace(a.set.Phone.Token)
	if token == "" {
		ph.pairText, ph.pairOK = lang.T("先填上 Bot Token"), false
		return
	}
	code := make([]byte, 6)
	if _, err := rand.Read(code); err != nil {
		ph.pairText = err.Error()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	pair := &phonePair{token: token, code: hex.EncodeToString(code), cancel: cancel}
	ph.pair, ph.pairText, ph.pairOK = pair, lang.T("正在连接 Telegram…"), false
	client := a.webhookHTTP
	fail := func(err error) {
		late := ctx.Err() != nil // now: ctx is over anyway once this has returned
		a.post(func() {
			if ph.pair != pair {
				return
			}
			if ph.pair, ph.pairText = nil, err.Error(); late {
				ph.pairText = lang.T("等了 5 分钟没有收到，请再连接一次")
			}
			a.publishUI()
		})
	}
	a.spawn(func() {
		defer cancel()
		var me struct {
			Username string `json:"username"`
		}
		if err := telegram(ctx, client, token, "getMe", nil, &me); err != nil {
			fail(err)
			return
		}
		a.post(func() {
			if ph.pair == pair {
				pair.bot, ph.pairText = me.Username, ""
				a.publishUI()
			}
		})
		offset := int64(0)
		for {
			var got []phoneMessage
			err := telegram(ctx, client, token, "getUpdates", map[string]any{"offset": offset, "timeout": 8, "allowed_updates": []string{"message"}}, &got)
			if err != nil {
				fail(err)
				return
			}
			for _, u := range got {
				offset = u.ID + 1
				if !strings.Contains(u.Message.Text, pair.code) {
					continue
				}
				// Read, so that the bot does not hand it out again.
				telegram(ctx, client, token, "getUpdates", map[string]any{"offset": offset, "timeout": 0}, nil)
				chat := u.Message.Chat
				a.post(func() {
					if ph.pair == pair {
						a.paired(chat.ID, cmp.Or(chat.Title, chat.Name, chat.Username))
					}
				})
				return
			}
		}
	})
}

// paired keeps the chat found, whatever the dialog is left with.
func (a *application) paired(chat int64, name string) {
	ph := &a.phone
	keep := func(p *phoneSettings) {
		p.Telegram, p.Token, p.Chat, p.ChatName, p.Accounts = true, ph.pair.token, chat, name, nil
	}
	keep(&a.set.Phone)
	keep(&a.phoneBefore)
	ph.pair, ph.pairOK, ph.pairText = nil, true, ""
	ph.sendAt, ph.sendWait, ph.sendErr, ph.seen = time.Time{}, 0, "", map[string]time.Time{}
	ph.listenAt, ph.listenErr = time.Time{}, ""
	a.save()
	a.tellPhone(lang.T("✅ 已连接 LVQ Std Chart。开仓、平仓和下单失败都会发到这里，发送 /status 查看账户。"))
	a.publishUI()
}

func (a *application) stopPairing() {
	if p := a.phone.pair; p != nil {
		p.cancel()
	}
	a.phone.pair, a.phone.pairText = nil, ""
}

// phoneMessage is an update of Telegram's, as far as the program reads it.
type phoneMessage struct {
	ID      int64 `json:"update_id"`
	Message struct {
		Date int64  `json:"date"` // Unix seconds
		Text string `json:"text"`
		Chat struct {
			ID       int64  `json:"id"`
			Title    string `json:"title"`
			Name     string `json:"first_name"`
			Username string `json:"username"`
		} `json:"chat"`
	} `json:"message"`
}

// listenPhone waits for the user's next message, one request at a time.
func (a *application) listenPhone() {
	ph, p := &a.phone, a.phoneNow()
	if !p.telegramReady() {
		a.stopListening()
		return
	}
	if ph.listen != nil || ph.pair != nil || ph.now().Before(ph.listenAt) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	listen := &phoneListen{cancel}
	ph.listen = listen
	if ph.heard != p.Token {
		ph.heard, ph.offset, ph.menu = p.Token, 0, false
	}
	client, offset, menu := a.webhookHTTP, ph.offset, ph.menu
	commands := map[string]any{"commands": []map[string]string{{"command": "status", "description": lang.T("账户、持仓和策略现在的状态")},
		{"command": "test", "description": lang.T("发送示例消息")}}}
	a.spawn(func() {
		defer cancel()
		var got []phoneMessage
		var err error
		if !menu {
			err = telegram(ctx, client, p.Token, "setMyCommands", commands, nil)
		}
		if err == nil {
			err = telegram(ctx, client, p.Token, "getUpdates", map[string]any{"offset": offset, "timeout": phonePoll, "allowed_updates": []string{"message"}}, &got)
		}
		a.post(func() {
			if ph.listen != listen {
				return // hung up: another request may be on its way
			}
			ph.listen = nil
			if err != nil {
				ph.listenAt, ph.listenErr = ph.now().Add(3*phoneRetry), err.Error()
				a.publishUI()
				return
			}
			ph.listenAt, ph.listenErr, ph.menu = time.Time{}, "", true
			a.answerPhone(p.Chat, got)
		})
	})
}

func (a *application) stopListening() {
	if l := a.phone.listen; l != nil {
		l.cancel()
	}
	a.phone.listen = nil
}

// answerPhone answers what the user's chat asked, once however often it did;
// anyone else gets no answer.
func (a *application) answerPhone(chat int64, got []phoneMessage) {
	status, samples, other := false, false, false
	for _, u := range got {
		a.phone.offset = max(a.phone.offset, u.ID+1)
		text := strings.ToLower(strings.TrimSpace(u.Message.Text))
		if u.Message.Chat.ID != chat || text == "" || a.phone.now().Sub(time.Unix(u.Message.Date, 0)) > phoneStale {
			continue
		}
		command, _, _ := strings.Cut(strings.Fields(text)[0], "@")
		switch strings.TrimPrefix(command, "/") {
		case "status":
			status = true
		case "test":
			samples = true
		case "start":
		default:
			other = true
		}
	}
	if status {
		for _, note := range a.phoneStatus() {
			a.sendNote(note)
		}
	}
	if samples {
		a.sendPhoneSamples()
	}
	if other && !status && !samples {
		a.tellPhone(lang.T("发送 /status 查看账户、持仓和策略。"))
	}
}

// phoneSnap is an account as last read.
type phoneSnap struct {
	cfg       trading.Config
	balances  []trading.Balance
	positions []trading.Position
	orders    []trading.Order
	err       string
	updated   time.Time // zero while an order may have changed it
}

// phoneSnaps are the accounts being read: those of the running strategies,
// then the toolbar's.
func (a *application) phoneSnaps() (out []phoneSnap) {
	if !a.realTrade.On {
		return nil
	}
	has := func(cfg trading.Config) bool {
		return slices.ContainsFunc(out, func(x phoneSnap) bool { return trading.ProfileID(x.cfg) == trading.ProfileID(cfg) })
	}
	for _, run := range a.runningAutoRuns() {
		id, err := a.autoIdentityFor(run)
		if err != nil || has(id.Config) {
			continue
		}
		st := a.autoAccountStateFor(id.Config)
		out = append(out, phoneSnap{id.Config, st.Balances, st.Positions, st.Orders, cmp.Or(st.BalanceErr, st.PositionErr, st.OrderErr), st.Updated})
	}
	if r := &a.realTrade; r.Config.Exchange != "" && !has(r.Config) {
		out = append(out, phoneSnap{r.Config, r.Balances, r.Positions, r.Orders, cmp.Or(r.BalanceErr, r.PositionErr, r.OrderErr), r.Updated})
	}
	return out
}

// money is the account's equity, balance and currency.
func (n phoneSnap) money() (equity, balance float64, currency string) {
	if len(n.balances) == 0 {
		return 0, 0, ""
	}
	equity, currency = realValue(n.balances[0].Total), n.balances[0].Asset
	balance = equity
	if n.cfg.Exchange == trading.Exness && len(n.balances) > 1 {
		balance = realValue(n.balances[1].Total)
	}
	return equity, balance, currency
}

// guards are the stop and the target of the position id.
func (n phoneSnap) guards(id string) (sl, tp string) {
	for _, o := range n.orders {
		if id != "" && o.PositionID == id && o.Type == "tpsl" {
			sl, tp = cmp.Or(o.StopLoss, sl), cmp.Or(o.TakeProfit, tp)
		}
	}
	return sl, tp
}

// phonePrice is the newest price of sym the program has, 0 without one.
func (a *application) phonePrice(sym string) float64 {
	for _, cl := range a.allCells() {
		if bars := cl.live(); cl.symbol == sym && cl.stream == live && !cl.loading && len(bars) > 0 {
			return bars[len(bars)-1].C
		}
	}
	return a.quotes[sym].Last
}

func phoneNumber(v string) string { return strconv.FormatFloat(realValue(v), 'f', -1, 64) }

// ---- The settings

// phonePage is the settings' page of the bot.
func (a *application) phonePage(t *ui.Theme, k palette) {
	p := &a.set.Phone
	field := func(label, key, hint string, value *string, password bool) {
		row(label, func() {
			text := ui.NewSignal(*value)
			ui.TextInput(text).OnChange(func() { *value = strings.TrimSpace(text.Peek()); a.publishUI() }).Password(password).Placeholder(hint).Key(key).
				Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T(label))
		})
	}
	note := func(text string, col s.Color) {
		if text != "" {
			ui.Text(text).Style(s.FontSize(12), s.TextColor(col), s.Grow(1), s.MinWidth(0))
		}
	}
	section(t, "Telegram 通知")
	sectionNote(t, "开仓、平仓（含止损）和下单失败时，用你自己的 Telegram Bot 发一条消息；发送 /status 随时查看账户、持仓和策略。Bot 不能下单。")
	field("Bot Token", "telegram-token", "123456:ABC…", &p.Token, true)
	type tele struct {
		on, paired, busy, ok      bool
		bot, code, text, name, at string
	}
	ui.DynamicOn(modelValue(a, func() tele {
		v := tele{on: p.Telegram, paired: p.Chat != 0 && p.Token != "", ok: a.phone.pairOK, text: a.phone.pairText, name: p.ChatName, at: cmp.Or(a.phone.sendErr, a.phone.listenErr)}
		if pair := a.phone.pair; pair != nil {
			v.busy, v.bot, v.code = true, pair.bot, pair.code
		}
		return v
	}).Get, func(v tele) {
		row("连接", func() {
			label := lang.T("连接 Telegram")
			if v.paired {
				label = lang.T("重新连接")
			}
			ui.Button(label).Key("telegram-pair").OnClick(a.pairTelegram)
			switch {
			case v.bot != "":
				ui.Link(lang.F("打开 @%s 并点 Start", v.bot), "https://t.me/"+v.bot+"?start="+v.code)
			case v.busy:
				note(v.text, t.TextMuted)
			case v.text != "":
				note(v.text, k.down)
			case v.paired && v.at != "":
				note(v.at, k.down)
			case v.paired:
				note(lang.F("已连接：%s", v.name), k.up)
			}
		})
		if v.bot != "" {
			rowHint(func() {
				ui.Text(lang.F("或者在手机上给 @%s 发送：/start %s", v.bot, v.code)).Style(s.FontSize(12), s.TextColor(t.TextMuted)).Selectable()
			})
		}
		if v.paired {
			a.checkRow(&p.Telegram, "启用 Telegram Bot", func() {
				ui.Button(lang.T("发送示例消息")).Key("telegram-test").OnClick(a.testTelegram)
			})
		}
	})
	rowHint(func() {
		ui.Link(lang.T("没有 Bot？在 Telegram 找 @BotFather，发送 /newbot"), "https://t.me/BotFather")
	})

}

// testTelegram sends the samples at once, also after failures.
func (a *application) testTelegram() {
	a.phone.sendAt = time.Time{}
	if len(a.phone.out) == 0 {
		a.sendPhoneSamples()
	}
	a.sendPhone()
	a.publishUI()
}

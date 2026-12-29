package lang

// Texts of the user's Telegram bot: its messages and settings. English, then
// Vietnamese.
func init() {
	for zh, words := range map[string][2]string{
		"手机":          {"Phone", "Điện thoại"},
		"Telegram 通知": {"Telegram messages", "Tin nhắn Telegram"},
		"开仓、平仓（含止损）和下单失败时，用你自己的 Telegram Bot 发一条消息；发送 /status 随时查看账户、持仓和策略。Bot 不能下单。": {
			"Your own Telegram bot sends you a message when a position opens or closes, a stop loss included, and when an order fails. Send it /status to see your accounts, positions and strategies. It cannot trade.",
			"Bot Telegram của bạn nhắn khi vào lệnh, đóng lệnh (kể cả chạm SL) và lệnh lỗi. Nhắn /status để xem tài khoản, lệnh đang mở và bot chạy hay dừng. Bot Telegram không đặt lệnh được."},
		"Bot Token":       {"Bot token", "Bot token"},
		"连接 Telegram":     {"Connect Telegram", "Nối Telegram"},
		"重新连接":            {"Connect again", "Nối lại"},
		"打开 @%s 并点 Start": {"Open @%s and press Start", "Mở @%s rồi bấm Start"},
		"已连接：%s":          {"Connected: %s", "Đã nối: %s"},
		"启用 Telegram Bot": {"Use the Telegram bot", "Bật bot Telegram"},
		"发送示例消息":          {"Send sample messages", "Gửi các tin mẫu"},
		"示例消息，不是真实交易":     {"Sample, not a real trade", "Tin mẫu, không phải lệnh thật"},
		"保证金不足":           {"Insufficient margin", "Không đủ ký quỹ"},
		"示例账户":            {"Sample account", "Tài khoản mẫu"},
		"先填上 Bot Token":   {"Enter the bot token first", "Hãy dán bot token trước"},
		"Bot Token 格式不对":  {"That is not a bot token", "Bot token sai định dạng"},
		"正在连接 Telegram…":  {"Connecting to Telegram…", "Đang nối Telegram…"},
		"连不上 Telegram：%s": {"Could not reach Telegram: %s", "Không kết nối được Telegram: %s"},
		"Telegram 拒绝：%s":  {"Telegram refused: %s", "Telegram từ chối: %s"},
		"等了 5 分钟没有收到，请再连接一次":                        {"Nothing came for 5 minutes. Connect again", "Chờ 5 phút không nhận được gì. Hãy nối lại"},
		"Telegram 不认识这个 Bot Token":                  {"Telegram does not know this bot token", "Telegram không nhận bot token này"},
		"或者在手机上给 @%s 发送：/start %s":                  {"Or send @%s this from your phone: /start %s", "Hoặc trên điện thoại, nhắn cho @%s: /start %s"},
		"没有 Bot？在 Telegram 找 @BotFather，发送 /newbot": {"No bot yet? Send /newbot to @BotFather on Telegram", "Chưa có bot? Nhắn /newbot cho @BotFather trên Telegram"},
		"✅ 已连接 LVQ Std Chart。开仓、平仓和下单失败都会发到这里，发送 /status 查看账户。": {
			"✅ Connected to LVQ Std Chart. Entries, exits and failed orders will be told here. Send /status to see your account.",
			"✅ Đã nối với LVQ Std Chart. Vào lệnh, đóng lệnh và lỗi đặt lệnh sẽ báo ở đây. Nhắn /status để xem tài khoản."},

		"账户、持仓和策略现在的状态":          {"Accounts, positions and strategies now", "Xem tài khoản, lệnh đang mở và bot"},
		"发送 /status 查看账户、持仓和策略。": {"Send /status to see your accounts, positions and strategies.", "Nhắn /status để xem tài khoản, lệnh đang mở và bot."},
		"真实交易未开启，策略不会下单":         {"Live trading is off: no strategy trades", "Live trading đang tắt, bot không đặt lệnh"},
		"进场价":      {"Entry", "Giá vào"},
		"到止损的盈亏":   {"P&L at SL", "Lãi/lỗ nếu chạm SL"},
		"平仓成交":     {"Closed", "Đóng lệnh"},
		"胜 / 负":    {"Won / lost", "Thắng / thua"},
		"最近 %d 笔":  {"last %d", "%d lệnh gần nhất"},
		"没有策略在运行":  {"No strategy is set up", "Chưa cài bot nào để chạy live"},
		"数据是 %s 的": {"As of %s", "Số liệu lúc %s"},

		"%s 开仓 %s %s": {"%s Opened %s %s", "%s Vào lệnh %s %s"},
		"%s 平仓 %s %s": {"%s Closed %s %s", "%s Đóng lệnh %s %s"},
		"%s 失败：%s":    {"%s failed: %s", "%s lỗi: %s"},
		"无止损":         {"no SL", "chưa có SL"},
		"手动交易":        {"Manual trade", "Lệnh tay"},
		"成交于 %s":      {"Filled at %s", "Khớp lúc %s"},
		"交易所还没有给出成交价，请在交易所核对": {"The exchange has not told the fill price; check it there", "Sàn chưa trả giá khớp, hãy kiểm tra trên sàn"},
	} {
		en[zh], vi[zh] = words[0], words[1]
	}
}

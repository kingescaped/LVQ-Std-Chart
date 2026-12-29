<div align="center">

<img src="work/assets/icon.png" width="128" height="128" alt="Biểu tượng LVQ Std Chart">

# LVQ Std Chart

**App xem chart chạy thẳng trên máy tính, mã nguồn mở, dùng thay TradingView trên Windows, macOS và Linux**

**Tiếng Việt** · [English](README.en.md) · [Lịch sử thay đổi](CHANGELOG.md)

[![Windows 10 / 11](https://img.shields.io/badge/Windows-10%20%2F%2011-23272e?style=flat-square&logo=windows&logoColor=white)](#cài-đặt)
[![macOS 13+](https://img.shields.io/badge/macOS-13%2B-23272e?style=flat-square&logo=apple&logoColor=white)](#cài-đặt)
[![Linux x64](https://img.shields.io/badge/Linux-x64-23272e?style=flat-square&logo=linux&logoColor=white)](#cài-đặt)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-23272e?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Giấy phép MIT](https://img.shields.io/badge/gi%E1%BA%A5y%20ph%C3%A9p-MIT-15624a?style=flat-square)](LICENSE)

<img src="docs/screenshots/app/vi/main.webp" width="900" alt="Chart BTC/USDT khung 4h trong LVQ Std Chart, có EMA 20, EMA 50, volume, MACD, thanh vẽ bên trái và watchlist bên phải">

</div>

LVQ Std Chart viết bằng Go và [MyGo](https://github.com/egoist/mygo), không bọc trình duyệt. Xem chart không cần tài khoản, không quảng cáo, không giới hạn số chỉ báo hay số chart. Giao diện mặc định là tiếng Việt, giữ nguyên các từ trade quen dùng như buy, sell, stop loss.

> App là bản phát triển tiếp từ [OpenBar](https://github.com/margbug01/OpenBar) của margbug01 (từ v0.20.11, giấy phép MIT). Chưa có bản cài sẵn: hiện bạn cần [tự dựng từ mã nguồn](#cài-đặt).

## Mục lục

- [Ảnh chụp app](#ảnh-chụp-app)
- [Bản này có gì thêm so với OpenBar](#bản-này-có-gì-thêm-so-với-openbar)
- [Tính năng](#tính-năng)
- [Thị trường và nguồn giá](#thị-trường-và-nguồn-giá)
- [Cài đặt](#cài-đặt)
- [Phím tắt](#phím-tắt)
- [Pine Script](#pine-script)
- [Trade thật và khóa API](#trade-thật-và-khóa-api)
- [Giới hạn](#giới-hạn)
- [Phát triển](#phát-triển)
- [Ghi công và giấy phép](#ghi-công-và-giấy-phép)

## Ảnh chụp app

Ảnh chụp từ app đang chạy trên Windows, giá thật ngày 29/12/2026, dùng chỉ báo và chiến lược có sẵn trong app.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/app/vi/strategy.webp" alt="Bảng Strategy tester: lãi ròng, win rate, profit factor, drawdown, đường vốn và danh sách lệnh"><br><b>Strategy tester</b>: backtest chiến lược SuperTrend có sẵn</td>
    <td width="50%"><img src="docs/screenshots/app/vi/layout.webp" alt="Bốn chart BTC, MNQ, ETH và EUR/USD trong một cửa sổ"><br><b>Nhiều chart</b>: bốn thị trường, mỗi chart một khung giờ</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/app/vi/drawings.webp" alt="Giao diện sáng với Fibonacci, đường ngang và khung lệnh long có TP, SL"><br><b>Công cụ vẽ</b>: Fibonacci, đường ngang, lệnh long có R:R</td>
    <td width="50%"><img src="docs/screenshots/app/vi/indicators.webp" alt="Hộp thoại chỉ báo với các nhóm chiến lược, mẫu nến, đường trung bình"><br><b>Chỉ báo</b>: tìm theo tên, theo nhóm, hoặc thêm script của bạn</td>
  </tr>
</table>

## Bản này có gì thêm so với OpenBar

- **Tiếng Việt** là ngôn ngữ mặc định. Đổi ngôn ngữ trong **Cài đặt › Giao diện**.
- **Chạy chiến lược trên tài khoản Exness**: app so lệnh của chiến lược với position đang mở trên tài khoản, rồi vào lệnh, đóng lệnh hoặc dời stop loss cho khớp. Kết quả thật hiện riêng bên cạnh backtest.
- **Telegram**: bot Telegram của chính bạn nhắn khi vào lệnh, đóng lệnh hoặc lệnh lỗi. Nhắn `/status` để xem tài khoản và position. Bot chỉ trả lời đúng một khung chat và không đặt được lệnh.
- **Strategy tester** sắp xếp được theo cột và gộp các lệnh đóng cùng lúc.
- **Khay hệ thống trên Windows**: đóng cửa sổ thì app thu xuống khay và chạy tiếp. Có thể đổi thành thoát hẳn.

## Tính năng

| Nhóm | Có gì |
|---|---|
| **Chart** | 8 kiểu chart (nến, nến rỗng, Heikin Ashi, Renko, bar, line, area, baseline), khung 1 phút tới 1 tháng và khung tự gõ như `6m`, `90m`, `2D` |
| **Nhiều chart** | 41 cách chia, tối đa 8 chart một cửa sổ, đồng bộ crosshair, mã và khung giờ, mở thêm cửa sổ cho màn hình khác |
| **Chỉ báo** | Hơn 30 chỉ báo có sẵn: MA, EMA, BOLL, MACD, RSI, KDJ, VPVR, Ichimoku, SuperTrend, SMC, mẫu nến, phân kỳ RSI... |
| **Backtest** | Chạy `strategy()` của Pine Script, có đường vốn, drawdown, danh sách lệnh, xuất Excel |
| **Vẽ** | Trendline, kênh giá, Fibonacci, Anchored VWAP, brush, khung lệnh long/short tính theo rủi ro, thước đo |
| **Cảnh báo** | Cảnh báo giá, chỉ báo hoặc trendline, báo bằng thông báo của hệ điều hành |
| **Replay** | Tua lại chart từng nến và trade giả lập trên đó |
| **Watchlist** | Nhiều danh sách, gắn cờ màu, bộ lọc kỹ thuật, sổ lệnh L2 cho crypto |
| **Kết nối** | API nội bộ chỉ nghe trên `127.0.0.1` cho script và AI agent, mặc định tắt ([tài liệu](docs/agent-api.md)) |

## Thị trường và nguồn giá

| Thị trường | Ví dụ mã | Nguồn |
|---|---|---|
| Crypto spot và perpetual | `BTCUSDT`, `BTCUSDT.P`, `BYBIT:ETHUSDT` | Binance, Bybit, MEXC, Gate, giá thời gian thực |
| Exness CFD | `EXNESS:XAUUSD`, `EXNESS:EURUSD`, `EXNESS:BTCUSD` | Tài khoản Exness của bạn, qua Exness Trader API |
| MetaTrader 5 | `MT5:EURUSD` | Terminal MT5 trên cùng máy Windows, qua [cầu nối nhỏ](tools/mt5_bridge/README.md) |
| Forex | `FX:EURUSD`, `FX:USDJPY` | Yahoo Finance |
| Futures CME | `CME:NQ`, `CME:ES`, `CME:MGC` | Yahoo Finance, trễ 10 phút |
| Cổ phiếu Mỹ, ETF | `US:NVDA`, `US:QQQ` | Yahoo Finance |
| Châu Âu, Nhật, Hàn, Trung Quốc, Hồng Kông... | `XETR:SAP`, `TSE:7203`, `HKEX:00700` | Xem [bảng đầy đủ bằng tiếng Anh](README.en.md#supported-markets--data-feeds) |

Góc trên bên phải ghi **Live** khi giá là thời gian thực, và ghi số phút trễ khi nguồn miễn phí đưa giá chậm.

## Cài đặt

Hiện chưa có file cài sẵn, bạn dựng từ mã nguồn. Cần [Go](https://go.dev/dl/) và Git.

```sh
git clone https://github.com/kingescaped/LVQ-Studio-Chart
cd LVQ-Studio-Chart/work
```

**Windows (x64)**

```sh
go build -trimpath -ldflags="-H windowsgui -s -w" -o "../outputs/LVQ Std Chart.exe" .
```

**macOS 13 trở lên** (máy Intel thêm `-platform darwin/amd64`)

```sh
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 build -skip-dmg
```

**Linux (x64)**, lúc chạy cần GTK 4.14 trở lên

```sh
go build -trimpath -ldflags="-s -w" -o ../outputs/lvq-std-chart .
```

File chạy nằm trong thư mục `outputs`. Cài đặt, watchlist và hình vẽ được lưu ở:

| Hệ điều hành | Thư mục |
|---|---|
| Windows | `%APPDATA%\LVQ Std Chart` |
| macOS | `~/Library/Application Support/LVQ Std Chart` |
| Linux | `~/.config/LVQ Std Chart` |

## Phím tắt

Trên macOS dùng <kbd>⌘</kbd> thay cho <kbd>Ctrl</kbd>.

| Phím | Việc |
|---|---|
| <kbd>Ctrl+K</kbd> hoặc gõ chữ trên chart | Tìm mã |
| Gõ số trên chart (`15`, `4h`, `2D`) | Đổi khung giờ |
| <kbd>Alt+B</kbd> | Mở Strategy tester |
| <kbd>Alt+A</kbd> | Cảnh báo giá |
| <kbd>Alt+S</kbd> | Bộ lọc kỹ thuật cho watchlist |
| <kbd>Alt+D</kbd> | Sổ lệnh L2 |
| <kbd>Alt+N</kbd> | Ghi chú theo mã |
| <kbd>Alt+O</kbd> | Danh sách chỉ báo, hình vẽ và cảnh báo trên chart |
| <kbd>Alt+G</kbd> | Tới một ngày |
| <kbd>Ctrl+R</kbd> | Đưa chart về mặc định |
| <kbd>Shift</kbd> + kéo chuột | Đo giá, số nến và thời gian |
| <kbd>Shift+→</kbd> / <kbd>Shift+←</kbd> | Tiến, lùi một nến khi replay |

## Pine Script

App chạy chỉ báo và chiến lược Pine Script v5, v6. Dán script vào từ clipboard, viết trong trình soạn thảo của app, hoặc bỏ file `.pine` vào thư mục `indicators` trong thư mục cài đặt ở trên. App tự nạp lại sau khoảng 1,5 giây khi file thay đổi.

Chưa hỗ trợ `import` thư viện. Danh sách hàm chạy được: [docs/pine-compatibility.md](docs/pine-compatibility.md).

## Trade thật và khóa API

App nối được tài khoản Binance, OKX, Bitget (spot và USDT perpetual) và Exness (CFD).

- **Khóa API nằm trên máy bạn**, trong kho bảo mật của hệ điều hành: DPAPI trên Windows, Keychain trên macOS, Secret Service trên Linux. Máy không có kho này thì khóa nằm dạng chữ thường trong `trading/accounts.json`.
- Khóa không đi theo file xuất cài đặt hay thư mục đồng bộ.
- Mỗi lệnh đặt tay đều hỏi lại trước khi gửi, trừ khi bạn tắt trong cài đặt.
- Khi tạo khóa trên sàn, chỉ bật quyền đọc và trade. Đừng bật quyền rút tiền.

> **Rủi ro:** chiến lược chạy thật có thể thua lỗ dù backtest đẹp. Hãy thử trên tài khoản demo trước. App không đưa ra lời khuyên đầu tư, và bạn tự chịu trách nhiệm với lệnh của mình.

## Giới hạn

- Chưa có bản cài sẵn và chưa tự cập nhật trong app.
- Nguồn miễn phí có thị trường bị trễ: CME 10 phút, đa số sàn châu Âu 15 phút, Hàn và Nhật 20 phút.
- Chỉ Binance, OKX, Bitget và Exness đặt được lệnh. Các nguồn khác chỉ để xem chart.
- Linux chỉ có bản x64.

## Phát triển

```sh
cd work
go test ./...                                    # toàn bộ test, không cần mạng
go run ./cmd/pinecheck duong/dan/script.pine     # kiểm tra một script Pine
```

Quy ước đóng góp nằm trong [AGENTS.md](AGENTS.md). Báo lỗi hoặc góp ý ở [Issues](https://github.com/kingescaped/LVQ-Studio-Chart/issues), và nhớ che khóa API, số tài khoản trong ảnh chụp.

## Ghi công và giấy phép

LVQ Std Chart phát triển từ [OpenBar](https://github.com/margbug01/OpenBar), Copyright (c) 2026 margbug01, dùng [MyGo](https://github.com/egoist/mygo) và [coder/websocket](https://github.com/coder/websocket). Phát hành theo [giấy phép MIT](LICENSE). Giấy phép của các thư viện nằm trong [`licenses/`](licenses/).

App là dự án độc lập, không liên kết với TradingView, Exness, Binance, OKX, Bitget, Bybit hay MEXC.

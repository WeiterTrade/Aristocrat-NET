module obhod

go 1.20

require (
	fyne.io/systray v1.12.2
	github.com/lxn/walk v0.0.0-20210112085537-c389da54e794
	github.com/lxn/win v0.0.0-20210218163916-a377121e959e
	golang.org/x/sys v0.15.0
	golang.org/x/net v0.7.0
	golang.zx2c4.com/wireguard v0.0.0-20231010133717-ec8f6f82c20c
	// gVisor для Go 1.20 (Windows 7). Сборки на Go 1.24 заменяют его свежим через go get.
	gvisor.dev/gvisor v0.0.0-20221203005347-703fd9b7fbc0
)

require (
	github.com/godbus/dbus/v5 v5.1.0 // indirect
	gopkg.in/Knetic/govaluate.v3 v3.0.0 // indirect
)

// Бот «Хранилища» (ссылки из Telegram) — только в сборке сервера (-tags dev).
// Версия 0.89 — последняя, что собирается Go 1.20 (Windows 7).
require (
	github.com/gotd/td v0.89.0
	go.uber.org/zap v1.26.0
	golang.org/x/crypto v0.14.0
)

// Библиотека Telegram с поправкой часов (сервер сам подстраивается под время Telegram).
replace github.com/gotd/td => ./third_party/gotd

// Подписка VPN для бота «Хранилища»: REALITY (uTLS) и WebSocket. Версии — для Go 1.20.
require (
	github.com/refraction-networking/utls v1.6.3
	nhooyr.io/websocket v1.8.10
)

// Лежат в репозитории: те же проверенные копии, что в «Хранилище».
require (
	github.com/andybalholm/brotli v1.0.6 // indirect
	github.com/cloudflare/circl v1.3.7 // indirect
	github.com/quic-go/quic-go v0.40.1 // indirect
)

replace (
	github.com/andybalholm/brotli => ./third_party/brotli
	github.com/cloudflare/circl => ./third_party/circl
	github.com/quic-go/quic-go => ./third_party/quicgo
	github.com/refraction-networking/utls => ./third_party/utls
)

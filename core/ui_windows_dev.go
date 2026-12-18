//go:build windows

package main

// Windows: раздел разработчика (сборка разработчика), значок антенны на главном экране,
// переключатель раздачи в трее и предупреждение для пользователей при выборе
// режима «Через разработчика».

import (
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// showAnt — показывать антенну раздачи на главном экране.
func (u *nativeUI) showAnt() bool { return devBuild && u.a.settings().DevMode }

func (u *nativeUI) antRect() walk.Rectangle {
	s := u.dpiScale()
	r := u.rGear
	r.X += r.Width + int(12*s)
	return r
}

// drawAntenna — кнопка-антенна: мачта, точка и «волны» (золотые, когда раздача включена).
func (u *nativeUI) drawAntenna(img *image.RGBA) {
	r := u.antRect()
	on := u.a.dev.On()
	ring, col := cLine, cSteel
	if on {
		ring, col = cGold, cGoldLight
	}
	circleShape(img, r, cCard, ring)
	cx, cy := float64(r.X)+float64(r.Width)/2, float64(r.Y)+float64(r.Height)*0.45
	s := float64(r.Width) / 44
	// мачта
	for y := cy; y < float64(r.Y)+float64(r.Height)*0.78; y++ {
		for x := cx - 1.2*s; x <= cx+1.2*s; x++ {
			fillPx(img, int(x), int(y), col, 1)
		}
	}
	// точка и две пары дуг
	drawRing(img, cx, cy, 0, 2.6*s, 0, 2*math.Pi, col)
	for _, rr := range []float64{7 * s, 12 * s} {
		drawRing(img, cx, cy, rr, 1.6*s, -0.75, 0.75, col)                // справа
		drawRing(img, cx, cy, rr, 1.6*s, math.Pi-0.75, math.Pi+0.75, col) // слева
	}
}

// drawRing рисует сглаженную дугу (r — радиус середины, w — толщина, углы в радианах).
func drawRing(img *image.RGBA, cx, cy, r, w, a0, a1 float64, col rgb) {
	ext := r + w
	for y := int(cy - ext - 1); y <= int(cy+ext+1); y++ {
		for x := int(cx - ext - 1); x <= int(cx+ext+1); x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(dx, dy)
			cov := clamp01(w/2 + 0.5 - math.Abs(d-r))
			if r == 0 {
				cov = clamp01(w + 0.5 - d)
			}
			if cov <= 0 {
				continue
			}
			if r > 0 {
				ang := math.Atan2(dy, dx)
				in := (ang >= a0 && ang <= a1) || (ang+2*math.Pi >= a0 && ang+2*math.Pi <= a1)
				if !in {
					continue
				}
			}
			fillPx(img, x, y, col, cov)
		}
	}
}

// toggleShare — антенна, трей, переключатель в настройках.
func (u *nativeUI) toggleShare() {
	on := !u.a.dev.On()
	go func() {
		err := u.a.devSetShare(on)
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
			}
			u.home.Invalidate()
			u.setPane.Invalidate()
		})
	}()
}

// toggleExit — выход в интернет через этот компьютер (для сервера «Ебаной Чукотки»).
func (u *nativeUI) toggleExit() {
	on := !u.a.dev.ExitOn()
	go func() {
		err := u.a.devSetExit(on)
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
			}
			u.setPane.Invalidate()
		})
	}()
}

// devItems — раздел «Разработчик» на главной странице настроек.
func (u *nativeUI) devItems(st Settings) []*sItem {
	if !devBuild {
		return nil
	}
	if !st.DevMode {
		return []*sItem{section("Разработчик"), row("Режим разработчика", "", "Выключен", u.open("devlogin"))}
	}
	return []*sItem{
		section("Разработчик"),
		toggleRow("Раздача интернета", u.a.dev.Status(), u.a.dev.On(), u.toggleShare),
		toggleRow("Выход в интернет через этот компьютер", u.a.dev.ExitStatus(), u.a.dev.ExitOn(), u.toggleExit),
		row("Ключ и код подключения", "", "", u.open("devkey")),
		row("Журнал подключений", "", "", u.open("devlog")),
		row("Защита портов", "", guardStatus(u.a.dir), func() { guard.ports = nil; u.open("devports")() }),
		{kind: kRow, title: "Выключить режим разработчика", danger: true, act: func() {
			u.a.devLock()
			u.showPage()
			u.home.Invalidate()
		}},
	}
}

// devPage — страницы раздела разработчика (nil — не страница раздела).
func (u *nativeUI) devPage(id string) *sPage {
	if !devBuild {
		return nil
	}
	switch id {
	case "devlogin":
		return &sPage{title: "Режим разработчика", parent: "root", items: []*sItem{
			{kind: kText, title: "Введите пароль разработчика. После входа появятся раздача интернета, ключ сервера и журнал подключений."},
			{kind: kNative, native: u.lePass, h: 30},
			{kind: kButtons, btns: []*sBtn{{label: "Включить", primary: true, act: u.devLogin}}},
		}}
	case "devkey":
		return &sPage{title: "Ключ и код подключения", parent: "root", items: []*sItem{
			section("Код подключения"),
			{kind: kText, title: "Включите раздачу, скопируйте код и вставьте его в секрет GitHub DEV_DIRECT — " +
				"в пользовательских сборках появится маршрут «Ебаная Чукотка». Нужен белый IP и открытый порт 443 (или 8443)."},
			{kind: kButtons, btns: []*sBtn{{label: "Копировать код подключения", primary: true, act: func() {
				go func() {
					c, err := u.a.dev.Code()
					u.mw.Synchronize(func() {
						if err != nil {
							walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
						} else if walk.Clipboard().SetText(c) == nil {
							u.showToast("Код скопирован — вставьте его в секрет DEV_DIRECT")
						}
					})
				}()
			}}}},
			section("Ссылка для Happ (iPhone)"),
			{kind: kText, title: "Для тех, у кого нет нашего приложения (iPhone). Подписка: в Happ появится «Для Сумасшедших " +
				"Яблочников» с сервером «🇰🇿 Mr. Aristocrat». Если Happ не примет подписку — добавьте просто ссылку на сервер. " +
				"«Новая ссылка» — старые сразу перестают работать."},
			{kind: kText, title: "Сертификат: " + u.a.dev.ACMEStatus()},
			{kind: kButtons, btns: []*sBtn{
				{label: "Копировать подписку", primary: true, act: func() { u.devHapp(false, true) }},
				{label: "Ссылка на сервер", act: func() { u.devHapp(false, false) }},
			}},
			section("Ссылки «Хранилища»"),
			{kind: kText, title: "Ссылки «Ссылка» и приглашения в общие папки из Хранилища (облако в Telegram) работают через этот " +
				"сервер и бота Telegram. Один раз: в Telegram откройте @BotFather → /newbot → придумайте имя → скопируйте токен " +
				"(строка вида 123456789:AA…) и нажмите «Вставить токен бота». Работает, пока включена раздача."},
			{kind: kText, title: "Бот: " + u.a.dev.storTG().Status()},
			{kind: kButtons, btns: []*sBtn{
				{label: "Вставить токен бота", primary: true, act: func() {
					txt, _ := walk.Clipboard().Text()
					if err := u.a.dev.storTG().SetToken(txt); err != nil {
						walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
						return
					}
					u.showToast("Токен принят — бот подключается")
				}},
			}},
			{kind: kText, title: "Чтобы файлы по ссылкам скачивались быстро, добавьте свой VPN: скопируйте ссылку на подписку " +
				"(как для Happ или v2rayNG, https://…) и нажмите «Вставить подписку VPN». Через неё пойдёт только связь этого бота " +
				"с Telegram. Программа сама выберет самый быстрый сервер и раз в полчаса проверяет, что он работает."},
			{kind: kText, title: "VPN: " + u.a.dev.storTG().VPNStatus()},
			u.devVPNRow(),
			{kind: kText, title: " "},
			{kind: kButtons, btns: []*sBtn{
				{label: "Вставить подписку VPN", primary: true, act: u.devPasteVPN},
				{label: "Проверить", act: func() {
					u.a.dev.storTG().CheckVPN()
					u.devWatchVPN()
				}},
				{label: "Убрать", act: func() {
					if walk.MsgBox(u.mw, appTitle, "Убрать подписку VPN? Ссылки Хранилища снова пойдут через WARP, Tor или компьютер-выход.",
						walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == win.IDYES {
						u.a.dev.storTG().ClearVPN()
						u.devWatchVPN()
					}
				}},
			}},
			{kind: kButtons, btns: []*sBtn{
				{label: "Копировать адрес для Хранилища", act: func() {
					go func() {
						link, err := u.a.dev.StorageURL()
						u.mw.Synchronize(func() {
							if err != nil {
								walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
							} else if walk.Clipboard().SetText(link) == nil {
								u.showToast("Адрес скопирован — вставьте его в Хранилище")
							}
						})
					}()
				}},
			}},
			{kind: kButtons, btns: []*sBtn{
				{label: "Новая ссылка", act: func() {
					if walk.MsgBox(u.mw, appTitle, "Сделать новую ссылку для Happ? Старые подписка и ссылка сразу перестанут работать у всех, кто их добавил.",
						walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == win.IDYES {
						u.devHapp(true, true)
					}
				}},
			}},
			section("Ключ сервера"),
			{kind: kText, title: "Ключ — сертификат сервера и ключ доступа. Сохраните копию: после переустановки Windows " +
				"восстановите ключ, и код подключения останется прежним — пересобирать приложения не придётся. Никому его не передавайте."},
			{kind: kButtons, btns: []*sBtn{
				{label: "Копировать ключ", act: u.devCopyKey},
				{label: "Сохранить в файл", act: u.devSaveFile},
			}},
			{kind: kButtons, btns: []*sBtn{
				{label: "Сохранить в облако", act: u.devSaveCloud},
			}},
			{kind: kButtons, btns: []*sBtn{
				{label: "Вставить ключ", act: u.devPasteKey},
				{label: "Восстановить из файла", act: u.devOpenFile},
			}},
		}}
	case "devvpn":
		return u.devVPNPage()
	case "devports":
		return u.guardPage()
	case "devlog":
		return &sPage{title: "Журнал подключений", parent: "root", items: []*sItem{
			{kind: kButtons, btns: []*sBtn{
				{label: "Копировать", primary: true, act: func() {
					if walk.Clipboard().SetText(u.a.dev.JournalText()) == nil {
						u.showToast("Журнал скопирован")
					}
				}},
				{label: "Очистить", act: func() {
					u.a.dev.ClearJournal()
					u.refreshPage()
				}},
			}},
			{kind: kNative, native: u.teDevLog},
		}}
	}
	return nil
}

// devVPNRow — строка «Сервер VPN»: открывает список.
func (u *nativeUI) devVPNRow() *sItem {
	rows, auto := u.a.dev.storTG().VPNList()
	if len(rows) == 0 {
		return row("Выбрать сервер VPN", "", "нет подписки", func() { u.showToast("Сначала вставьте подписку VPN") })
	}
	cur := "самый быстрый"
	if !auto {
		for _, r := range rows {
			if r.Picked {
				cur = "вручную"
			}
		}
	}
	return row("Выбрать сервер VPN", fmt.Sprintf("Серверов в подписке: %d", len(rows)), cur, func() {
		u.open("devvpn")()
		u.devWatchVPN()
	})
}

// devVPNPage — список серверов подписки: самый быстрый или один выбранный.
func (u *nativeUI) devVPNPage() *sPage {
	rows, auto := u.a.dev.storTG().VPNList()
	pick := func(id, name string) func() {
		return func() {
			if id == "" {
				u.showToast("Выбираю самый быстрый сервер…")
			} else {
				u.showToast("Проверяю «" + name + "»…")
			}
			go func() {
				err := u.a.dev.storTG().SelectVPN(id)
				u.mw.Synchronize(func() {
					if err != nil {
						walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
					} else if id != "" {
						u.showToast("Готово: ссылки идут через «" + name + "»")
					}
					u.devWatchVPN()
				})
			}()
		}
	}
	p := &sPage{title: "Сервер VPN", parent: "devkey", items: []*sItem{
		{kind: kText, title: "Нажмите на сервер, через который бот ссылок будет связываться с Telegram. Если он перестанет отвечать, " +
			"программа временно возьмёт другой и вернётся на ваш, когда он заработает."},
		{kind: kText, title: "Сейчас: " + u.a.dev.storTG().VPNStatus()},
		{kind: kButtons, btns: []*sBtn{{label: "Проверить все серверы", act: func() {
			u.a.dev.storTG().CheckVPN()
			u.devWatchVPN()
		}}}},
		section("Серверы"),
		{kind: kRow, title: "Самый быстрый", sub: "Программа выбирает сама", radio: true, selected: auto, act: pick("", "")},
	}}
	for _, r := range rows {
		sub := r.Ping
		if sub == "" {
			sub = "ещё не проверен"
		}
		if r.Used {
			sub += " · сейчас работает через него"
		}
		p.items = append(p.items, &sItem{kind: kRow, title: r.Name, sub: sub, radio: true, selected: r.Picked, act: pick(r.ID, r.Name)})
	}
	return p
}

// devPasteVPN — подписка VPN для бота «Хранилища» из буфера обмена.
func (u *nativeUI) devPasteVPN() {
	txt, _ := walk.Clipboard().Text()
	u.showToast("Загружаю подписку…")
	go func() {
		n, err := u.a.dev.storTG().SetVPN(txt)
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
				return
			}
			u.showToast(fmt.Sprintf("Подписка добавлена, серверов: %d. Выбираю самый быстрый…", n))
			u.devWatchVPN()
		})
	}()
}

// devWatchVPN — обновляет страницу, пока идёт проверка серверов.
func (u *nativeUI) devWatchVPN() {
	page, was := u.page, ""
	go func() {
		for i := 0; i < 180; i++ {
			rows, _ := u.a.dev.storTG().VPNList()
			st := u.a.dev.storTG().VPNStatus() + u.a.dev.storTG().Status() + fmt.Sprint(rows)
			if st != was {
				was = st
				u.mw.Synchronize(func() {
					if u.page == page {
						u.layoutPage()
						u.refreshPage()
					}
				})
			}
			time.Sleep(time.Second)
		}
	}()
}

func (u *nativeUI) devLogin() {
	pass := u.lePass.Text()
	go func() {
		err := u.a.devUnlock(pass)
		if err != nil {
			time.Sleep(time.Second) // перебор паролей — медленно
		}
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
				return
			}
			_ = u.lePass.SetText("")
			u.page, u.scroll = "root", 0
			u.showPage()
			u.home.Invalidate()
			u.showToast("Режим разработчика включён")
		})
	}()
}

func (u *nativeUI) devCopyKey() {
	k, err := u.a.dev.ExportKey()
	if err != nil {
		walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
		return
	}
	if walk.Clipboard().SetText(k) == nil {
		u.showToast("Ключ скопирован — храните его в надёжном месте")
	}
}

func (u *nativeUI) devSaveFile() {
	if _, err := u.a.dev.ExportKey(); err != nil {
		walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
		return
	}
	dlg := &walk.FileDialog{Title: "Сохранить ключ разработчика", Filter: "Текстовый файл (*.txt)|*.txt",
		FilePath: "AristocratNET-ключ-разработчика.txt"}
	if ok, err := dlg.ShowSave(u.mw); err != nil || !ok {
		return
	}
	p := dlg.FilePath
	if !strings.HasSuffix(strings.ToLower(p), ".txt") {
		p += ".txt"
	}
	if err := u.a.dev.SaveKey(p); err != nil {
		walk.MsgBox(u.mw, appTitle, "Не удалось сохранить: "+err.Error(), walk.MsgBoxIconWarning)
		return
	}
	u.showToast("Ключ сохранён")
}

func (u *nativeUI) devSaveCloud() {
	paths, err := u.a.dev.SaveKeyToCloud()
	if err != nil {
		walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
		return
	}
	walk.MsgBox(u.mw, appTitle, "Ключ сохранён:\n"+strings.Join(paths, "\n"), walk.MsgBoxIconInformation)
}

func (u *nativeUI) devImport(text string) {
	go func() {
		err := u.a.dev.ImportKey(text)
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
				return
			}
			u.showPage()
			u.showToast("Ключ восстановлен")
		})
	}()
}

func (u *nativeUI) devPasteKey() {
	t, err := walk.Clipboard().Text()
	if err != nil || strings.TrimSpace(t) == "" {
		walk.MsgBox(u.mw, appTitle, "В буфере обмена нет ключа. Скопируйте ключ и нажмите «Вставить ключ» ещё раз.", walk.MsgBoxIconInformation)
		return
	}
	u.devImport(t)
}

func (u *nativeUI) devOpenFile() {
	dlg := &walk.FileDialog{Title: "Ключ разработчика", Filter: "Текстовый файл (*.txt)|*.txt|Все файлы (*.*)|*.*"}
	if ok, err := dlg.ShowOpen(u.mw); err != nil || !ok {
		return
	}
	b, err := readSmallFile(dlg.FilePath)
	if err != nil {
		walk.MsgBox(u.mw, appTitle, "Не удалось прочитать файл: "+err.Error(), walk.MsgBoxIconWarning)
		return
	}
	u.devImport(b)
}

// confirmDevRoute — предупреждение перед выбором режима «Через разработчика».
func (u *nativeUI) confirmDevRoute(apply func()) {
	p := &popup{u: u, dialog: true, title: "Подключиться через разработчика?",
		text: "Интернет пойдёт через сервер разработчика: сайты увидят его IP. " +
			"Разработчик увидит имя вашего устройства, ваш IP-адрес, город и страну, версию приложения и объём трафика."}
	p.items = []*popItem{
		{label: "Отмена", button: true},
		{label: "Подключиться", button: true, primary: true, act: apply},
	}
	p.show(0, 0)
}

// refreshDevLog — журнал на странице обновляется раз в секунду.
func (u *nativeUI) refreshDevLog() {
	if u.page != "devlog" || u.teDevLog == nil {
		return
	}
	if t := u.a.dev.JournalText(); u.teDevLog.Text() != t {
		_ = u.teDevLog.SetText(t)
	}
}

// readSmallFile — текст файла ключа (не больше 64 КБ).
func readSmallFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	return string(b), err
}

// ---------------------------------------------------------------------------
// Защита портов (см. portguard.go).

var guard struct {
	ports []guardPort
	rdp   int
	busy  bool
}

func guardStatus(dir string) string {
	if guardActive(dir) {
		return "Включена"
	}
	return "Выключена"
}

func (u *nativeUI) guardPage() *sPage {
	if guard.ports == nil {
		guard.ports, guard.rdp = guardList()
	}
	items := []*sItem{
		{kind: kText, title: "Брандмауэр Windows закроет снаружи все порты, кроме отмеченных. Открытыми по умолчанию " +
			"остаются раздача Aristocrat, Jellyfin, Audiobookshelf и удалённый рабочий стол. Программы на этом компьютере " +
			"работают как обычно — закрываются только входящие подключения из интернета."},
		{kind: kText, title: "После включения программа спросит, работает ли доступ к серверу. Нет ответа за " +
			strconv.Itoa(guardWait) + " секунд — всё само вернётся как было."},
		section("Открыты снаружи"),
	}
	for i := range guard.ports {
		p := &guard.ports[i]
		title := strconv.Itoa(p.Port)
		if p.Proc != "" {
			title += " · " + p.Proc
		}
		items = append(items, toggleRow(title, p.Note, p.Keep || p.Locked, func() {
			if p.Locked {
				u.showToast("Этот порт закрывать нельзя — пропадёт доступ к серверу")
				return
			}
			p.Keep = !p.Keep
			u.showPage()
		}))
	}
	btns := []*sBtn{{label: "Включить защиту", primary: true, act: u.guardOn}}
	if guardActive(u.a.dir) {
		btns[0].label = "Применить"
		btns = append(btns, &sBtn{label: "Снять защиту", act: u.guardOff})
	}
	items = append(items, &sItem{kind: kButtons, btns: btns},
		&sItem{kind: kButtons, btns: []*sBtn{{label: "Обновить список", act: func() {
			guard.ports = nil
			u.showPage()
		}}}})
	return &sPage{title: "Защита портов", parent: "root", items: items}
}

func (u *nativeUI) guardOn() {
	if guard.busy {
		return
	}
	guard.busy = true
	ports := append([]guardPort(nil), guard.ports...)
	u.showToast("Включаю защиту — Windows спросит разрешение…")
	go func() {
		err := guardApply(u.a.dir, ports, guard.rdp)
		u.mw.Synchronize(func() {
			defer func() { guard.busy = false; u.showPage() }()
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
				return
			}
			r := walk.MsgBox(u.mw, appTitle, "Защита включена.\n\nПроверьте, что доступ к серверу есть (удалённый рабочий стол "+
				"не отключился, Jellyfin открывается). Оставить защиту?\n\nЕсли не ответить за "+strconv.Itoa(guardWait)+
				" секунд, всё вернётся как было.", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
			if guardConfirm(u.a.dir, r == win.IDYES) {
				u.showToast("Защита портов включена")
			} else if r == win.IDYES {
				walk.MsgBox(u.mw, appTitle, "Не успели подтвердить — брандмауэр вернулся к прежним настройкам. Включите защиту ещё раз.", walk.MsgBoxIconInformation)
			} else {
				u.showToast("Вернул брандмауэр как было")
			}
		})
	}()
}

func (u *nativeUI) guardOff() {
	if guard.busy {
		return
	}
	guard.busy = true
	go func() {
		err := guardRemove(u.a.dir)
		u.mw.Synchronize(func() {
			guard.busy = false
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
			} else {
				u.showToast("Защита снята — брандмауэр как до неё")
			}
			u.showPage()
		})
	}()
}

// devHapp — скопировать подписку (sub) или ссылку на сервер для Happ (renew — сначала заменить ключ).
func (u *nativeUI) devHapp(renew, sub bool) {
	go func() {
		if renew {
			u.a.dev.NewHappKey()
		}
		link, err := u.a.dev.HappLink()
		msg := "Ссылка на сервер скопирована"
		if sub && err == nil {
			link, err = u.a.dev.HappSubURL()
			msg = "Подписка для Happ скопирована"
		}
		u.mw.Synchronize(func() {
			if err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconInformation)
			} else if walk.Clipboard().SetText(link) == nil {
				u.showToast(msg)
			}
		})
	}()
}

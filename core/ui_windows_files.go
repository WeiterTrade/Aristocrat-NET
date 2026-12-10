//go:build windows

package main

// Передача файлов (Privat Version) в окне Windows: «Настройки → Передача файлов».
// Отправка: выбрать файл → выбрать получателя. Входящие сохраняются сами в «Загрузки»,
// о каждом — сообщение у значка в трее.

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lxn/walk"
)

type filesUI struct {
	seq       int        // последний показанный полученный файл
	path      string     // выбранный для отправки файл
	peers     []FilePeer // получатели
	peersErr  string
	peersBusy bool
}

// filesItems — строка в главной странице настроек.
func (u *nativeUI) filesItems() []*sItem {
	if !filesAvailable() {
		return nil
	}
	sub := "Файл придёт сразу в «Загрузки» — между городами и странами"
	if h := u.a.eng.HomeNets(); len(h) > 0 {
		sub = "Файлы и домашняя сеть разработчика"
	}
	return []*sItem{
		section("Privat Version"),
		row("Передача файлов", sub, "", u.open("files")),
	}
}

func (u *nativeUI) filesPage(id string) *sPage {
	switch id {
	case "files":
	case "files-to":
		return u.filesPeersPage()
	default:
		return nil
	}
	st := u.a.filesStateMap()
	var status, warns []string
	if s, _ := st["sending"].(string); s != "" {
		sent, _ := st["sent"].(int64)
		total, _ := st["total"].(int64)
		pct := 0
		if total > 0 {
			pct = int(sent * 100 / total)
		}
		status = append(status, fmt.Sprintf("Отправляется «%s»: %d%% (%s из %s)", s, pct, humanSize(sent), humanSize(total)))
	} else if s, _ := st["ok"].(string); s != "" {
		status = append(status, s+" ✓")
	}
	if s, _ := st["error"].(string); s != "" {
		warns = append(warns, s)
	}
	items := []*sItem{}
	if len(status)+len(warns) > 0 {
		items = append(items, &sItem{kind: kStatus, lines: status, warns: warns})
	}
	items = append(items,
		section("Отправить"),
		&sItem{kind: kText, title: "Как LocalSend, только через сервер: файл можно отправить любому, у кого Privat Version, " +
			"даже в другом городе. У получателя он сразу появится в папке «Загрузки». Размер — до 2 ГБ."},
		&sItem{kind: kButtons, btns: []*sBtn{
			{label: "Отправить файл…", primary: true, act: u.filesPick},
			{label: "Открыть «Загрузки»", act: func() { _ = exec.Command("explorer.exe", downloadsDir()).Start() }},
		}},
	)
	if recv, _ := st["recv"].([]FileRecv); len(recv) > 0 {
		items = append(items, section("Получено"))
		for i := len(recv) - 1; i >= 0; i-- {
			r := recv[i]
			items = append(items, row(r.Name, "от "+r.From+" · "+r.Time.Format("02.01 15:04")+" · "+humanSize(r.Size), "",
				func() { _ = exec.Command("explorer.exe", "/select,", r.Path).Start() }))
		}
	}
	if h, _ := st["home"].(string); h != "" {
		ip := strings.Split(strings.Split(h, ",")[0], "/")[0]
		items = append(items,
			section("Домашняя сеть разработчика"),
			&sItem{kind: kText, title: "В режиме «Ебаная Чукотка» открываются адреса домашней сети разработчика: " + h +
				". Например, роутер — в браузере по адресу " + routerGuess(ip) + "."},
		)
	}
	return &sPage{title: "Передача файлов", parent: "root", items: items}
}

// routerGuess — обычный адрес роутера в подсети (192.168.8.0 → http://192.168.8.1).
func routerGuess(netIP string) string {
	if i := strings.LastIndex(netIP, "."); i > 0 {
		return "http://" + netIP[:i] + ".1"
	}
	return netIP
}

func (u *nativeUI) filesPick() {
	dlg := &walk.FileDialog{Title: "Какой файл отправить?", Filter: "Все файлы (*.*)|*.*"}
	if ok, err := dlg.ShowOpen(u.mw); err != nil || !ok {
		return
	}
	u.fx.path = dlg.FilePath
	u.fx.peers, u.fx.peersErr, u.fx.peersBusy = nil, "", true
	u.page, u.scroll = "files-to", 0
	u.showPage()
	go func() {
		p, err := u.a.filesPeers()
		u.mw.Synchronize(func() {
			u.fx.peers, u.fx.peersBusy = p, false
			if err != nil {
				u.fx.peersErr = "Не удалось получить список с сервера: " + shortErr(err)
			}
			u.layoutPage()
			u.setPane.Invalidate()
		})
	}()
}

func (u *nativeUI) filesPeersPage() *sPage {
	items := []*sItem{
		{kind: kText, title: "Файл: " + filepath.Base(u.fx.path)},
		section("Кому"),
	}
	switch {
	case u.fx.peersBusy:
		items = append(items, &sItem{kind: kText, title: "Получаю список с сервера…"})
	case u.fx.peersErr != "":
		items = append(items, &sItem{kind: kStatus, warns: []string{u.fx.peersErr}})
	case len(u.fx.peers) == 0:
		items = append(items, &sItem{kind: kText, title: "Пока никого нет: получатели появляются в списке, когда включают Privat Version."})
	}
	for _, p := range u.fx.peers {
		p := p
		sub := p.Place
		if p.Online {
			sub = strings.TrimPrefix(sub+" · на связи", " · ")
		}
		items = append(items, row(p.Name, sub, "", func() {
			if err := u.a.sendFile(p.ID, u.fx.path); err != nil {
				walk.MsgBox(u.mw, appTitle, err.Error(), walk.MsgBoxIconWarning)
				return
			}
			u.page, u.scroll = "files", 0
			u.showPage()
		}))
	}
	return &sPage{title: "Кому отправить", parent: "files", items: items}
}

// filesTick — раз в секунду: сообщение о новых полученных файлах.
func (u *nativeUI) filesTick() {
	if !filesAvailable() {
		return
	}
	u.a.files.mu.Lock()
	seq, recv := u.a.files.recvSeq, append([]FileRecv(nil), u.a.files.recv...)
	u.a.files.mu.Unlock()
	if seq == u.fx.seq {
		return
	}
	n := seq - u.fx.seq
	u.fx.seq = seq
	if len(recv) == 0 || time.Since(recv[len(recv)-1].Time) > time.Minute {
		return
	}
	r := recv[len(recv)-1]
	msg := r.Name + " — в папке «Загрузки»"
	if n > 1 {
		msg = fmt.Sprintf("%s и ещё %d — в папке «Загрузки»", r.Name, n-1)
	}
	_ = u.ni.ShowInfo("Получен файл от "+r.From, msg)
}

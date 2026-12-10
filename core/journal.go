package main

// Подробный журнал — для разбора проблем («почему не грузится видео в Instagram»).
//
// В файл journal.txt (папка данных программы) пишутся сообщения программы и, если включён
// «Подробный журнал», по строке на каждое соединение: сайт, путь (напрямую, через сервер,
// WARP, Tor…), длительность, сколько данных прошло и чем закончилось. Файл ограничен
// размером (старая часть уходит в journal.1.txt). На Android его отправляет приложение
// («Журнал» → «Отправить»), на ПК — «Сохранить в файл».

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const journalMax = 3 << 20 // 3 МБ на файл

type journal struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func newJournal(dir string) *journal {
	return &journal{path: filepath.Join(dir, "journal.txt")}
}

// add дописывает строку (со временем до миллисекунд).
func (j *journal) add(line string) {
	if j == nil {
		return
	}
	s := time.Now().Format("02.01 15:04:05.000 ") + strings.TrimRight(line, "\n") + "\n"
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		f, err := os.OpenFile(j.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		st, _ := f.Stat()
		j.f = f
		if st != nil {
			j.size = st.Size()
		}
	}
	if j.size+int64(len(s)) > journalMax {
		j.f.Close()
		_ = os.Rename(j.path, strings.TrimSuffix(j.path, ".txt")+".1.txt")
		f, err := os.OpenFile(j.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			j.f = nil
			return
		}
		j.f, j.size = f, 0
	}
	n, _ := j.f.WriteString(s)
	j.size += int64(n)
}

// text — весь журнал (старая часть, затем новая).
func (j *journal) text() string {
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	old, _ := os.ReadFile(strings.TrimSuffix(j.path, ".txt") + ".1.txt")
	cur, _ := os.ReadFile(j.path)
	return string(old) + string(cur)
}

// ---------------------------------------------------------------------------
// Строка о соединении.

// connNote — что известно о соединении (заполняется по ходу обработки).
type connNote struct {
	mu     sync.Mutex
	host   string
	port   int
	via    string // путь: "" — напрямую
	result string // "" — нормально; иначе причина
}

// jConn — соединение пользователя, по которому пишется строка журнала.
type jConn struct {
	net.Conn
	note    connNote
	in, out atomic.Int64 // от пользователя / к пользователю
	start   time.Time
}

func (c *jConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.in.Add(int64(n))
	return n, err
}

func (c *jConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.out.Add(int64(n))
	return n, err
}

func (c *jConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// note — дописать сведения о соединении (если по нему пишется журнал).
func note(c net.Conn, f func(n *connNote)) {
	if cc, ok := c.(*countConn); ok {
		c = cc.Conn
	}
	if jc, ok := c.(*jConn); ok {
		jc.note.mu.Lock()
		f(&jc.note)
		jc.note.mu.Unlock()
	}
}

// viaName — путь соединения по-русски.
func viaName(via string) string {
	switch via {
	case "":
		return "напрямую"
	case StratWarp:
		return "WARP"
	case StratTor:
		return "Tor"
	case StratDev:
		return "сервер"
	case StratPhone:
		return "раздача"
	case "exit":
		return "компьютер-выход"
	case "lan":
		return "домашняя сеть"
	}
	if n := StratNames[via]; n != "" {
		return "напрямую, обход DPI: " + n
	}
	return via
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МБ", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f КБ", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d Б", n)
}

// line — строка журнала о завершённом соединении ("" — писать нечего).
func (c *jConn) line(prefix, running string) string {
	c.note.mu.Lock()
	host, port, via, result := c.note.host, c.note.port, c.note.via, c.note.result
	c.note.mu.Unlock()
	if host == "" {
		return ""
	}
	res := "ок"
	if result != "" {
		res = result
	}
	if running != "" {
		res = running
	}
	return fmt.Sprintf("%s%s:%d · %s · %s · ↓%s ↑%s · %s", prefix, host, port, viaName(via),
		time.Since(c.start).Round(10*time.Millisecond), humanSize(c.out.Load()), humanSize(c.in.Load()), res)
}

// noteConnect — куда и как открыто соединение (или почему не открылось).
func noteConnect(c net.Conn, host string, port int, via string, err error) {
	note(c, func(n *connNote) {
		n.host, n.port, n.via = host, port, via
		if err != nil {
			n.result = "не открылся: " + shortErr(err)
			if errors.Is(err, errAdBlocked) {
				n.result = "реклама"
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Отчёт для разработчика: заголовок с состоянием программы и весь журнал.

func (a *App) journalReport() string {
	st := a.settings()
	var b strings.Builder
	fmt.Fprintf(&b, "Журнал %s %s · %s/%s · %s\n", appTitle, versionLabel(), runtime.GOOS, runtime.GOARCH, time.Now().Format("02.01.2006 15:04:05"))
	fmt.Fprintf(&b, "Обход: %v · маршрут: %s · запасной путь: %s · метод DPI: %s · подробный журнал: %v\n",
		a.eng != nil && a.eng.Running(), st.Route, st.Heavy, st.Mode, a.detailOn.Load())
	if on, bypass := a.shareOn(); on {
		fmt.Fprintf(&b, "Раздача: включена (с обходом: %v), адреса: %s\n", bypass, strings.Join(lanAddrs(), ", "))
	}
	if on, host, rerr := a.recvOn(); on || rerr != "" {
		fmt.Fprintf(&b, "Подключение к раздаче: %v %s %s\n", on, host, rerr)
	}
	if a.dev != nil && devBuild {
		fmt.Fprintf(&b, "Раздача «Ебаная Чукотка»: %s\nВыход через этот компьютер: %s\n", a.dev.Status(), a.dev.ExitStatus())
	}
	if a.eng != nil {
		if l := a.eng.devLink(); l != nil {
			fmt.Fprintf(&b, "Связь с сервером разработчика: %s\n", l.State())
		}
	}
	b.WriteString("\n")
	b.WriteString(a.jr.text())
	return b.String()
}

// saveJournal сохраняет отчёт на рабочий стол (или в «Загрузки», или в домашнюю папку).
func (a *App) saveJournal() (string, error) {
	home, _ := os.UserHomeDir()
	dir := home
	for _, d := range []string{"Desktop", "Рабочий стол", "Downloads", "Загрузки"} {
		if st, err := os.Stat(filepath.Join(home, d)); err == nil && st.IsDir() {
			dir = filepath.Join(home, d)
			break
		}
	}
	p := filepath.Join(dir, "AristocratNET-журнал-"+time.Now().Format("2006-01-02_15-04")+".txt")
	if err := os.WriteFile(p, []byte(a.journalReport()), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

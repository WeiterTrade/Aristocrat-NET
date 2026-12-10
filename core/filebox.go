//go:build dev

package main

// Передача файлов между пользователями Privat Version (как LocalSend, но через сервер
// «Ебаной Чукотки», поэтому работает между городами и странами).
//
// Сервер хранит «почтовый ящик»: отправитель загружает файл для получателя, приложение
// получателя забирает его (проверка — раз в 20 секунд), сохраняет в «Загрузки» и удаляет
// с сервера. Неполученные файлы удаляются через 7 дней.
//
// Протокол — обычный HTTP поверх соединения с сервером (SOCKS5 с логином → files.aristonet),
// поэтому кто отправил — сервер знает по логину, подделать отправителя нельзя.

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	boxMaxFile  = int64(2) << 30 // один файл — до 2 ГБ
	boxMaxTotal = int64(6) << 30 // всё неполученное вместе — до 6 ГБ
	boxKeep     = 7 * 24 * time.Hour
	boxServerID = "server"
)

type boxMeta struct {
	ID       string    `json:"id"`
	From     string    `json:"from"`
	FromName string    `json:"from_name"`
	To       string    `json:"to"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Time     time.Time `json:"time"`
}

type boxPeer struct {
	Name    string    `json:"name"`
	City    string    `json:"city,omitempty"`
	Country string    `json:"country,omitempty"`
	Last    time.Time `json:"last"`
}

type fileBoxStore struct {
	mu      sync.Mutex
	loaded  bool
	items   map[string]*boxMeta
	peers   map[string]*boxPeer
	savedAt time.Time
	used    int64 // занято загрузками, которые ещё идут
}

func (d *DevServer) boxDir(p ...string) string { return d.path(append([]string{"files"}, p...)...) }

func (d *DevServer) boxLoadLocked() {
	b := &d.box
	if b.loaded {
		return
	}
	b.loaded = true
	b.items, b.peers = map[string]*boxMeta{}, map[string]*boxPeer{}
	_ = os.MkdirAll(d.boxDir(), 0o700)
	if raw, err := os.ReadFile(d.boxDir("peers.json")); err == nil {
		_ = json.Unmarshal(raw, &b.peers)
	}
	ents, _ := os.ReadDir(d.boxDir())
	for _, e := range ents {
		n := e.Name()
		switch {
		case strings.HasSuffix(n, ".json") && n != "peers.json":
			var m boxMeta
			raw, err := os.ReadFile(d.boxDir(n))
			if err == nil && json.Unmarshal(raw, &m) == nil && m.ID+".json" == n {
				b.items[m.ID] = &m
			}
		case strings.HasSuffix(n, ".part"): // загрузка прервалась при выключении
			_ = os.Remove(d.boxDir(n))
		}
	}
}

// boxSeen — пользователь Privat Version был на связи (для списка получателей).
func (d *DevServer) boxSeen(id, name, city, country string) {
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	d.boxLoadLocked()
	p := d.box.peers[id]
	isNew := p == nil
	if isNew {
		p = &boxPeer{}
		d.box.peers[id] = p
	}
	p.Name, p.City, p.Country, p.Last = name, city, country, time.Now()
	if isNew || time.Since(d.box.savedAt) > 10*time.Minute {
		d.box.savedAt = time.Now()
		if raw, err := json.Marshal(d.box.peers); err == nil {
			_ = os.WriteFile(d.boxDir("peers.json"), raw, 0o600)
		}
	}
}

func (d *DevServer) boxName(id string) string {
	if id == boxServerID {
		return "Сервер разработчика"
	}
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	d.boxLoadLocked()
	if p := d.box.peers[id]; p != nil && p.Name != "" {
		return p.Name
	}
	return "без имени"
}

// boxCleanLocked удаляет файлы, которые не забрали за 7 дней.
func (d *DevServer) boxCleanLocked() {
	for id, m := range d.box.items {
		if time.Since(m.Time) > boxKeep {
			_ = os.Remove(d.boxDir(id + ".bin"))
			_ = os.Remove(d.boxDir(id + ".json"))
			delete(d.box.items, id)
		}
	}
}

// boxPeers — кому можно отправить (все пользователи Privat Version и сервер), кроме себя.
func (d *DevServer) boxPeers(me string) []FilePeer {
	d.box.mu.Lock()
	d.boxLoadLocked()
	var out []FilePeer
	for id, p := range d.box.peers {
		if id == me || time.Since(p.Last) > 90*24*time.Hour {
			continue
		}
		place := strings.Trim(strings.Join([]string{p.City, countryName(p.Country)}, ", "), ", ")
		out = append(out, FilePeer{ID: id, Name: nz(p.Name, "без имени"), Place: place,
			Online: time.Since(p.Last) < 10*time.Minute, last: p.Last})
	}
	d.box.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return out[i].last.After(out[j].last)
	})
	if me != boxServerID {
		out = append([]FilePeer{{ID: boxServerID, Name: "Сервер разработчика", Place: "Москва", Online: true}}, out...)
	}
	return out
}

var errBoxFull = errors.New("на сервере нет места для файлов: подождите, пока получатели заберут прежние")

// boxStore принимает файл от from для to.
func (d *DevServer) boxStore(from, to, name string, r io.Reader, size int64) error {
	if size <= 0 || size > boxMaxFile {
		return fmt.Errorf("файл больше %s — так нельзя", humanBytes(boxMaxFile))
	}
	if to == from {
		return errors.New("нельзя отправить файл самому себе")
	}
	d.box.mu.Lock()
	d.boxLoadLocked()
	d.boxCleanLocked()
	_, known := d.box.peers[to]
	if to != boxServerID && !known {
		d.box.mu.Unlock()
		return errors.New("нет такого получателя")
	}
	var total int64
	for _, m := range d.box.items {
		total += m.Size
	}
	if total+d.box.used+size > boxMaxTotal {
		d.box.mu.Unlock()
		return errBoxFull
	}
	d.box.used += size
	d.box.mu.Unlock()
	defer func() { d.box.mu.Lock(); d.box.used -= size; d.box.mu.Unlock() }()

	idb := make([]byte, 12)
	_, _ = rand.Read(idb)
	id := hex.EncodeToString(idb)
	part := d.boxDir(id + ".part")
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = errors.New("передача прервалась")
	}
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	m := &boxMeta{ID: id, From: from, FromName: d.boxName(from), To: to, Name: cleanFileName(name), Size: size, Time: time.Now()}
	raw, _ := json.Marshal(m)
	if err := os.Rename(part, d.boxDir(id+".bin")); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := os.WriteFile(d.boxDir(id+".json"), raw, 0o600); err != nil {
		_ = os.Remove(d.boxDir(id + ".bin"))
		return err
	}
	d.box.mu.Lock()
	d.box.items[id] = m
	d.box.mu.Unlock()
	d.addJournal(fmt.Sprintf("%s · файл «%s» (%s): %s → %s", time.Now().Format("02.01 15:04"), m.Name,
		humanBytes(size), m.FromName, d.boxName(to)))
	return nil
}

func (d *DevServer) boxInbox(me string) []FileItem {
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	d.boxLoadLocked()
	d.boxCleanLocked()
	var out []FileItem
	for _, m := range d.box.items {
		if m.To == me {
			out = append(out, FileItem{ID: m.ID, From: m.FromName, Name: m.Name, Size: m.Size, Time: m.Time})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func (d *DevServer) boxItem(me, id string) *boxMeta {
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	d.boxLoadLocked()
	if m := d.box.items[id]; m != nil && m.To == me {
		return m
	}
	return nil
}

func (d *DevServer) boxOpen(me, id string) (*os.File, *boxMeta, error) {
	m := d.boxItem(me, id)
	if m == nil {
		return nil, nil, os.ErrNotExist
	}
	f, err := os.Open(d.boxDir(id + ".bin"))
	return f, m, err
}

func (d *DevServer) boxDone(me, id string) {
	m := d.boxItem(me, id)
	if m == nil {
		return
	}
	d.box.mu.Lock()
	delete(d.box.items, id)
	d.box.mu.Unlock()
	_ = os.Remove(d.boxDir(id + ".bin"))
	_ = os.Remove(d.boxDir(id + ".json"))
}

// serveFiles — HTTP-запрос к почтовому ящику от пользователя cl (одно соединение — один запрос).
func (d *DevServer) serveFiles(c net.Conn, br *bufio.Reader, cl *ShareClient) {
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	reply := func(code int, ctype string, body []byte) {
		fmt.Fprintf(c, "HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
			code, http.StatusText(code), ctype, len(body))
		_, _ = c.Write(body)
	}
	fail := func(code int, err error) { reply(code, "text/plain; charset=utf-8", []byte(err.Error())) }
	asJSON := func(v any) {
		raw, _ := json.Marshal(v)
		reply(200, "application/json", raw)
	}
	me, q := cl.ID, req.URL.Query()
	switch {
	case req.Method == http.MethodGet && req.URL.Path == "/peers":
		asJSON(d.boxPeers(me))
	case req.Method == http.MethodGet && req.URL.Path == "/inbox":
		asJSON(d.boxInbox(me))
	case req.Method == http.MethodPost && req.URL.Path == "/send":
		if req.ContentLength <= 0 {
			fail(411, errors.New("нужен размер файла"))
			return
		}
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Minute)) // зависшая загрузка не держит место вечно
		r := &idleReader{c: c, r: req.Body}
		if err := d.boxStore(me, q.Get("to"), q.Get("name"), r, req.ContentLength); err != nil {
			fail(400, err)
			return
		}
		reply(200, "text/plain; charset=utf-8", []byte("ok"))
	case req.Method == http.MethodGet && req.URL.Path == "/get":
		f, m, err := d.boxOpen(me, q.Get("id"))
		if err != nil {
			fail(404, errors.New("файла нет"))
			return
		}
		defer f.Close()
		fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", m.Size)
		_, _ = io.Copy(c, f)
	case req.Method == http.MethodPost && req.URL.Path == "/done":
		d.boxDone(me, q.Get("id"))
		reply(200, "text/plain; charset=utf-8", []byte("ok"))
	default:
		fail(404, errors.New("нет такого запроса"))
	}
}

// idleReader продлевает срок чтения, пока данные идут (медленный, но живой канал — не обрыв).
type idleReader struct {
	c net.Conn
	r io.Reader
}

func (x *idleReader) Read(b []byte) (int, error) {
	n, err := x.r.Read(b)
	if n > 0 {
		_ = x.c.SetReadDeadline(time.Now().Add(2 * time.Minute))
	}
	return n, err
}

// ---------------------------------------------------------------------------
// Сам сервер тоже получатель («Сервер разработчика»): его ящик — без сети.

type localBox struct{ d *DevServer }

func (d *DevServer) localBox() fileBox {
	if d == nil || !d.On() {
		return nil
	}
	return localBox{d}
}

func (b localBox) Peers() ([]FilePeer, error) { return b.d.boxPeers(boxServerID), nil }
func (b localBox) Inbox() ([]FileItem, error) { return b.d.boxInbox(boxServerID), nil }
func (b localBox) Done(id string) error       { b.d.boxDone(boxServerID, id); return nil }

func (b localBox) Send(to, name string, r io.Reader, size int64) error {
	return b.d.boxStore(boxServerID, to, name, r, size)
}

func (b localBox) Get(id string, w io.Writer) error {
	f, m, err := b.d.boxOpen(boxServerID, id)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(w, f)
	if err == nil && n != m.Size {
		err = errors.New("файл на сервере повреждён")
	}
	return err
}

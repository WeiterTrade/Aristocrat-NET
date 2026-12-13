//go:build dev

// Ссылки «Поделиться» и приглашения в общие папки для «Хранилища» на Telegram.
//
// Как это работает. На сервере работает бот Telegram (токен от @BotFather вставляется в настройках
// раздачи). Когда в Хранилище нажимают «Ссылка», приложение пересылает файл этому боту (без
// повторной загрузки — Telegram просто делает копию сообщения) с подписью «hrshare …». Бот
// запоминает файл, а сервер отдаёт его по ссылке https://<сервер>/t/<код>/<имя>. Зашифрованные
// файлы расшифровываются на лету ключом этого одного файла, который есть только в самой ссылке (?k=…).
//   GET  /t/info               — имя бота (для приложения)
//   GET  /t/<код>/status       — дошли ли до бота все части файла (для приложения)
//   GET  /t/<код>[/<имя>]      — страница с просмотром и «Скачать»
//   GET  /t/<код>/f/<имя>      — сам файл (с перемоткой видео); ?dl=1 — скачать
//   POST /i/new                — приглашение в общую папку (от приложения)
//   GET  /i/<код>              — страница приглашения «Принять / Отклонить»
//   GET  /i/<код>.json         — приглашение для приложения

package main

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"
	"golang.org/x/crypto/chacha20poly1305"
)

// Ключ приложения Telegram (тот же, что у «Хранилища»).
const (
	storTGAppID   = 33877823
	storTGAppHash = "21edb13f64751d10d3364e978a76a12e"
)

type storPart struct {
	I     int    `json:"i"`
	Msg   int    `json:"msg"`
	Size  int64  `json:"size"`
	ID    int64  `json:"id"`
	Hash  int64  `json:"hash"`
	Ref   []byte `json:"ref"`
	Photo bool   `json:"photo,omitempty"`
	Thumb string `json:"thumb,omitempty"`
}

type storShare struct {
	Name    string     `json:"name"`
	N       int        `json:"n"`
	User    int64      `json:"user"`
	Created int64      `json:"created"`
	Parts   []storPart `json:"parts"`
}

func (s *storShare) ready() bool { return s.N > 0 && len(s.Parts) == s.N }

func (s *storShare) size() int64 {
	var n int64
	for _, p := range s.Parts {
		n += p.Size
	}
	return n
}

type storInvite struct {
	From     string `json:"from"`     // имя в Telegram
	Username string `json:"username"` // @ник (может быть пустым)
	Folder   string `json:"folder"`
	Link     string `json:"link"` // приглашение Telegram в канал папки
	Key      string `json:"key,omitempty"`
	Created  int64  `json:"created"`
}

// storFetcher читает кусок файла из Telegram (в проверках — подделка).
type storFetcher interface {
	fetch(ctx context.Context, sh *storShare, pt *storPart, off int64, limit int) ([]byte, error)
}

type storTG struct {
	dir string

	mu      sync.Mutex
	token   string
	bot     string
	status  string
	cancel  context.CancelFunc
	api     *tg.Client
	shares  map[string]*storShare
	invites map[string]*storInvite
	f       storFetcher
	cache   *storCache
}

// storBotDefault — токен бота, вшитый при сборке (секрет GitHub HR_BOT_TOKEN, только сборка разработчика).
// Токен, вставленный в окне сервера, важнее.
var storBotDefault = ""

var (
	storTGOnce sync.Once
	storTGInst *storTG
)

func (d *DevServer) storTG() *storTG {
	storTGOnce.Do(func() {
		storTGInst = newStorTG(d.path("hranilishche"))
		storTGInst.start()
	})
	return storTGInst
}

func newStorTG(dir string) *storTG {
	os.MkdirAll(dir, 0700)
	s := &storTG{dir: dir, shares: map[string]*storShare{}, invites: map[string]*storInvite{}, cache: newStorCache(48)}
	s.f = s
	if b, err := os.ReadFile(filepath.Join(dir, "bot-token.txt")); err == nil {
		s.token = strings.TrimSpace(string(b))
	}
	if s.token == "" && storTokenRe.MatchString(storBotDefault) {
		s.token = storBotDefault
	}
	if b, err := os.ReadFile(filepath.Join(dir, "shares.json")); err == nil {
		json.Unmarshal(b, &s.shares)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "invites.json")); err == nil {
		json.Unmarshal(b, &s.invites)
	}
	if s.token != "" {
		s.status = "подключаю бота…"
	} else {
		s.status = "бот не настроен — вставьте токен от @BotFather"
	}
	return s
}

func (s *storTG) saveLocked() {
	for name, v := range map[string]interface{}{"shares.json": s.shares, "invites.json": s.invites} {
		b, _ := json.Marshal(v)
		tmp := filepath.Join(s.dir, name+".tmp")
		if os.WriteFile(tmp, b, 0600) == nil {
			os.Rename(tmp, filepath.Join(s.dir, name))
		}
	}
}

// Status — для окна настроек.
func (s *storTG) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

var storTokenRe = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,50}$`)

// SetToken — новый токен бота (из буфера обмена).
func (s *storTG) SetToken(tok string) error {
	tok = strings.TrimSpace(tok)
	if !storTokenRe.MatchString(tok) {
		return errors.New("это не похоже на токен бота. В Telegram откройте @BotFather, создайте бота (/newbot) и скопируйте строку вида 123456789:AA…")
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.token, s.bot, s.api, s.status = tok, "", nil, "подключаю бота…"
	s.mu.Unlock()
	os.Remove(filepath.Join(s.dir, "bot.session"))
	if err := os.WriteFile(filepath.Join(s.dir, "bot-token.txt"), []byte(tok), 0600); err != nil {
		return err
	}
	s.start()
	return nil
}

func (s *storTG) start() {
	s.mu.Lock()
	tok := s.token
	if tok == "" {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()
	go s.loop(ctx, tok)
}

func (s *storTG) setStatus(st string) {
	s.mu.Lock()
	s.status = st
	s.mu.Unlock()
}

func (s *storTG) loop(ctx context.Context, tok string) {
	wait := 5 * time.Second
	for ctx.Err() == nil {
		disp := tg.NewUpdateDispatcher()
		disp.OnNewMessage(func(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
			if m, ok := u.Message.(*tg.Message); ok {
				s.onMessage(m)
			}
			return nil
		})
		cl := telegram.NewClient(storTGAppID, storTGAppHash, telegram.Options{
			SessionStorage: &session.FileStorage{Path: filepath.Join(s.dir, "bot.session")},
			UpdateHandler:  disp,
			Logger:         zap.NewNop(),
		})
		started := time.Now()
		err := cl.Run(ctx, func(ctx context.Context) error {
			st, err := cl.Auth().Status(ctx)
			if err != nil {
				return err
			}
			if !st.Authorized {
				if _, err := cl.Auth().Bot(ctx, tok); err != nil {
					return err
				}
			}
			self, err := cl.Self(ctx)
			if err != nil {
				return err
			}
			s.mu.Lock()
			s.bot, s.api = self.Username, cl.API()
			s.status = "бот @" + self.Username + " работает"
			s.mu.Unlock()
			log.Printf("Хранилище: бот @%s подключён", self.Username)
			<-ctx.Done()
			return ctx.Err()
		})
		s.mu.Lock()
		s.api = nil
		s.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		msg := "?"
		if err != nil {
			msg = err.Error()
		}
		if tgerr.Is(err, "ACCESS_TOKEN_INVALID", "ACCESS_TOKEN_EXPIRED", "AUTH_KEY_UNREGISTERED") {
			os.Remove(filepath.Join(s.dir, "bot.session"))
			s.setStatus("Telegram не принял токен бота — создайте новый у @BotFather и вставьте его снова")
			return
		}
		s.setStatus("нет связи с Telegram (" + msg + "), пробую снова…")
		log.Printf("Хранилище: бот: %v", err)
		if time.Since(started) > 5*time.Minute {
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if wait < 5*time.Minute {
			wait *= 2
		}
	}
}

var storCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,40}$`)

// parseShareCaption: «hrshare <код> <i> <n>\n<имя>».
func parseShareCaption(c string) (code string, i, n int, name string, ok bool) {
	first, rest, _ := strings.Cut(c, "\n")
	f := strings.Fields(first)
	if len(f) != 4 || f[0] != "hrshare" || !storCodeRe.MatchString(f[1]) {
		return
	}
	i, err1 := strconv.Atoi(f[2])
	n, err2 := strconv.Atoi(f[3])
	if err1 != nil || err2 != nil || n < 1 || n > 1000 || i < 1 || i > n {
		return
	}
	name = strings.TrimSpace(rest)
	if name == "" || len(name) > 500 || strings.ContainsAny(name, "/\\\x00") {
		return
	}
	return f[1], i, n, name, true
}

func storPartOf(m *tg.Message) (storPart, bool) {
	switch md := m.Media.(type) {
	case *tg.MessageMediaDocument:
		if d, ok := md.Document.(*tg.Document); ok {
			return storPart{Msg: m.ID, Size: d.Size, ID: d.ID, Hash: d.AccessHash, Ref: d.FileReference}, true
		}
	case *tg.MessageMediaPhoto:
		if p, ok := md.Photo.(*tg.Photo); ok {
			t, size := "", int64(0)
			for _, sc := range p.Sizes {
				switch v := sc.(type) {
				case *tg.PhotoSize:
					if int64(v.Size) > size {
						t, size = v.Type, int64(v.Size)
					}
				case *tg.PhotoSizeProgressive:
					if n := len(v.Sizes); n > 0 && int64(v.Sizes[n-1]) > size {
						t, size = v.Type, int64(v.Sizes[n-1])
					}
				}
			}
			return storPart{Msg: m.ID, Size: size, ID: p.ID, Hash: p.AccessHash, Ref: p.FileReference, Photo: true, Thumb: t}, t != ""
		}
	}
	return storPart{}, false
}

func (s *storTG) onMessage(m *tg.Message) {
	if m.Out {
		return
	}
	from, ok := m.PeerID.(*tg.PeerUser)
	if !ok {
		return
	}
	code, i, n, name, ok := parseShareCaption(m.Message)
	if !ok {
		return
	}
	pt, ok := storPartOf(m)
	if !ok {
		return
	}
	pt.I = i
	s.addPart(code, from.UserID, n, name, pt)
}

func (s *storTG) addPart(code string, user int64, n int, name string, pt storPart) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sh := s.shares[code]
	if sh == nil || sh.User != user {
		if sh != nil { // чужой код — не перезаписываем
			return
		}
		sh = &storShare{Name: name, N: n, User: user, Created: time.Now().Unix()}
		s.shares[code] = sh
	}
	for k := range sh.Parts {
		if sh.Parts[k].I == pt.I {
			sh.Parts[k] = pt
			s.saveLocked()
			return
		}
	}
	sh.Parts = append(sh.Parts, pt)
	sort.Slice(sh.Parts, func(a, b int) bool { return sh.Parts[a].I < sh.Parts[b].I })
	s.saveLocked()
}

func (s *storTG) share(code string) *storShare {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shares[code]
}

func (pt *storPart) location() tg.InputFileLocationClass {
	if pt.Photo {
		return &tg.InputPhotoFileLocation{ID: pt.ID, AccessHash: pt.Hash, FileReference: pt.Ref, ThumbSize: pt.Thumb}
	}
	return &tg.InputDocumentFileLocation{ID: pt.ID, AccessHash: pt.Hash, FileReference: pt.Ref}
}

// fetch — настоящий Telegram.
func (s *storTG) fetch(ctx context.Context, sh *storShare, pt *storPart, off int64, limit int) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		s.mu.Lock()
		api, loc := s.api, pt.location()
		s.mu.Unlock()
		if api == nil {
			return nil, errors.New("бот ещё не подключился к Telegram")
		}
		res, err := api.UploadGetFile(ctx, &tg.UploadGetFileRequest{Location: loc, Offset: off, Limit: limit})
		if err != nil {
			if attempt == 0 && tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID") && s.refresh(ctx, api, sh, pt) == nil {
				continue
			}
			return nil, err
		}
		if f, ok := res.(*tg.UploadFile); ok {
			return f.Bytes, nil
		}
		return nil, errors.New("Telegram отдал файл через CDN")
	}
}

var errStorGone = errors.New("файл удалён владельцем")

func (s *storTG) refresh(ctx context.Context, api *tg.Client, sh *storShare, pt *storPart) error {
	res, err := api.MessagesGetMessages(ctx, []tg.InputMessageClass{&tg.InputMessageID{ID: pt.Msg}})
	if err != nil {
		return err
	}
	var msgs []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesMessages:
		msgs = v.Messages
	case *tg.MessagesMessagesSlice:
		msgs = v.Messages
	}
	for _, mc := range msgs {
		if m, ok := mc.(*tg.Message); ok && m.ID == pt.Msg {
			if np, ok := storPartOf(m); ok {
				s.mu.Lock()
				pt.Ref, pt.ID, pt.Hash = np.Ref, np.ID, np.Hash
				s.saveLocked()
				s.mu.Unlock()
				return nil
			}
		}
	}
	return errStorGone
}

// check — живы ли сообщения у бота; если владелец их удалил, ссылка удаляется.
func (s *storTG) check(ctx context.Context, code string) bool {
	sh := s.share(code)
	if sh == nil {
		return true
	}
	s.mu.Lock()
	api := s.api
	s.mu.Unlock()
	if api == nil {
		return false
	}
	for i := range sh.Parts {
		if err := s.refresh(ctx, api, sh, &sh.Parts[i]); err == errStorGone {
			s.mu.Lock()
			delete(s.shares, code)
			s.saveLocked()
			s.mu.Unlock()
			return true
		}
	}
	return false
}

// ---------- Чтение файла (части подряд, блоки по 1 МБ, кэш и упреждающее чтение) ----------

const storBlock = 1 << 20

type storCacheKey struct {
	id  int64
	off int64
}

type storCache struct {
	mu    sync.Mutex
	max   int
	order []storCacheKey
	m     map[storCacheKey][]byte
	wait  map[storCacheKey]chan struct{}
}

func newStorCache(max int) *storCache {
	return &storCache{max: max, m: map[storCacheKey][]byte{}, wait: map[storCacheKey]chan struct{}{}}
}

func (s *storTG) block(ctx context.Context, sh *storShare, pt *storPart, off int64) ([]byte, error) {
	c := s.cache
	k := storCacheKey{pt.ID, off}
	for {
		c.mu.Lock()
		if b, ok := c.m[k]; ok {
			c.mu.Unlock()
			return b, nil
		}
		if ch, ok := c.wait[k]; ok {
			c.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		ch := make(chan struct{})
		c.wait[k] = ch
		c.mu.Unlock()
		b, err := s.f.fetch(ctx, sh, pt, off, storBlock)
		c.mu.Lock()
		delete(c.wait, k)
		close(ch)
		if err == nil {
			c.m[k] = b
			c.order = append(c.order, k)
			for len(c.order) > c.max {
				delete(c.m, c.order[0])
				c.order = c.order[1:]
			}
		}
		c.mu.Unlock()
		return b, err
	}
}

type storReader struct {
	s   *storTG
	sh  *storShare
	ctx context.Context
}

func (r *storReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		// какая часть
		base := int64(0)
		var pt *storPart
		for i := range r.sh.Parts {
			if off < base+r.sh.Parts[i].Size {
				pt = &r.sh.Parts[i]
				break
			}
			base += r.sh.Parts[i].Size
		}
		if pt == nil {
			return n, io.EOF
		}
		in := off - base
		bo := in / storBlock * storBlock
		b, err := r.s.block(r.ctx, r.sh, pt, bo)
		if err != nil {
			return n, err
		}
		if in-bo >= int64(len(b)) {
			return n, io.ErrUnexpectedEOF
		}
		// упреждающее чтение двух следующих блоков (видео) — когда читаем начало блока
		for k := int64(1); k <= 2 && in-bo < int64(len(p)); k++ {
			if nb := bo + k*storBlock; nb < pt.Size {
				go r.s.block(context.Background(), r.sh, pt, nb)
			}
		}
		c := copy(p[n:], b[in-bo:])
		n += c
		off += int64(c)
	}
	return n, nil
}

// ---------- Расшифровка (формат «Хранилища»: «HRE1» + соль, сегменты по 64 КБ) ----------

const (
	storEncHdr    = 20
	storSegPlain  = 64 << 10
	storSegCipher = storSegPlain + chacha20poly1305.Overhead
)

func storPlainSize(c int64) int64 {
	body := c - storEncHdr
	if body <= 0 {
		return 0
	}
	n := (body + storSegCipher - 1) / storSegCipher
	return body - n*chacha20poly1305.Overhead
}

type storDec struct {
	raw   io.ReaderAt
	plain int64
	a     cipher.AEAD
	mu    sync.Mutex
	last  int64
	seg   []byte
}

func newStorDec(raw io.ReaderAt, cipherSize int64, key []byte) (*storDec, error) {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	hdr := make([]byte, 4)
	if _, err := raw.ReadAt(hdr, 0); err != nil && err != io.EOF {
		return nil, err
	}
	if string(hdr) != "HRE1" {
		return nil, errors.New("файл не зашифрован")
	}
	return &storDec{raw: raw, plain: storPlainSize(cipherSize), a: a, last: -1}, nil
}

func (d *storDec) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) && off < d.plain {
		i := off / storSegPlain
		d.mu.Lock()
		if i != d.last {
			sz := int64(storSegCipher)
			if left := d.plain - i*storSegPlain; left < storSegPlain {
				sz = left + chacha20poly1305.Overhead
			}
			buf := make([]byte, sz)
			if _, err := d.raw.ReadAt(buf, storEncHdr+i*storSegCipher); err != nil && err != io.EOF {
				d.mu.Unlock()
				return n, err
			}
			nonce := make([]byte, chacha20poly1305.NonceSize)
			binary.BigEndian.PutUint64(nonce[4:], uint64(i))
			pt, err := d.a.Open(nil, nonce, buf, nil)
			if err != nil {
				d.mu.Unlock()
				return n, errors.New("неверный ключ в ссылке")
			}
			d.seg, d.last = pt, i
		}
		c := copy(p[n:], d.seg[off-i*storSegPlain:])
		d.mu.Unlock()
		n += c
		off += int64(c)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// ---------- HTTP ----------

func (s *storTG) serveT(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) == 2 && parts[1] == "info" {
		s.mu.Lock()
		bot, st := s.bot, s.status
		s.mu.Unlock()
		if bot == "" {
			storJSON(w, map[string]interface{}{"ok": false, "error": "сервер ссылок не готов: " + st})
			return
		}
		storJSON(w, map[string]interface{}{"ok": true, "bot": bot})
		return
	}
	if len(parts) < 2 || !storCodeRe.MatchString(parts[1]) {
		storHTML(w, 400, "Ошибка", `<div class="box center"><h1>Неверная ссылка</h1></div>`)
		return
	}
	code := parts[1]
	sh := s.share(code)
	if len(parts) == 3 && parts[2] == "status" {
		if sh == nil {
			storJSON(w, map[string]interface{}{"ok": true, "parts": 0})
			return
		}
		s.mu.Lock()
		got, n := len(sh.Parts), sh.N
		s.mu.Unlock()
		storJSON(w, map[string]interface{}{"ok": true, "parts": got, "n": n})
		return
	}
	if len(parts) == 3 && parts[2] == "check" && r.Method == "POST" {
		// Владелец отключил ссылку (удалил сообщения у бота) — проверяем и забываем файл.
		gone := s.check(r.Context(), code)
		storJSON(w, map[string]interface{}{"ok": true, "gone": gone})
		return
	}
	if sh == nil || !sh.ready() {
		storHTML(w, 404, "Не найдено", `<div class="box center"><h1>Файл не найден</h1><p>Ссылка устарела или владелец её отключил.</p></div>`)
		return
	}
	key, enc, err := storKey(r)
	if err != nil {
		storHTML(w, 400, "Ошибка", `<div class="box center"><h1>Ссылка повреждена</h1><p>Скопируйте её целиком ещё раз.</p></div>`)
		return
	}
	if len(parts) >= 4 && parts[2] == "f" {
		s.serveFile(w, r, sh, key, enc)
		return
	}
	s.page(w, r, code, sh, enc)
}

func storKey(r *http.Request) ([]byte, bool, error) {
	k := r.URL.Query().Get("k")
	if k == "" {
		return nil, false, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(k)
	if err != nil || len(b) != 32 {
		return nil, false, errors.New("bad key")
	}
	return b, true, nil
}

func (s *storTG) serveFile(w http.ResponseWriter, r *http.Request, sh *storShare, key []byte, enc bool) {
	var rd io.ReaderAt = &storReader{s: s, sh: sh, ctx: r.Context()}
	size := sh.size()
	if enc {
		d, err := newStorDec(rd, size, key)
		if err != nil {
			http.Error(w, "не удалось открыть файл: "+err.Error(), 502)
			return
		}
		rd, size = d, d.plain
	}
	disp := "inline"
	if r.URL.Query().Has("dl") {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(sh.Name))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if ct := storMime(sh.Name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, sh.Name, time.Unix(sh.Created, 0), io.NewSectionReader(rd, 0, size))
}

func storMime(name string) string {
	switch strings.ToLower(name[strings.LastIndex(name, ".")+1:]) {
	case "mp4", "m4v":
		return "video/mp4"
	case "webm":
		return "video/webm"
	case "mov":
		return "video/quicktime"
	case "mkv":
		return "video/x-matroska"
	case "mp3":
		return "audio/mpeg"
	case "m4a":
		return "audio/mp4"
	case "ogg", "oga", "opus":
		return "audio/ogg"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "pdf":
		return "application/pdf"
	case "txt":
		return "text/plain; charset=utf-8"
	}
	return ""
}

func (s *storTG) page(w http.ResponseWriter, r *http.Request, code string, sh *storShare, enc bool) {
	e := html.EscapeString
	size := sh.size()
	if enc {
		size = storPlainSize(size)
	}
	q := ""
	if enc {
		q = "?k=" + url.QueryEscape(r.URL.Query().Get("k"))
	}
	src := "/t/" + code + "/f/" + url.PathEscape(sh.Name) + q
	dl := src + "&dl=1"
	if q == "" {
		dl = src + "?dl=1"
	}
	preview := `<div class="ficon">📄</div>`
	switch storKind(sh.Name) {
	case "image":
		preview = `<img src="` + e(src) + `" alt="">`
	case "video", "video-other":
		preview = `<video src="` + e(src) + `" controls playsinline preload="metadata"></video>`
	case "audio":
		preview = `<audio src="` + e(src) + `" controls></audio>`
	case "pdf":
		preview = `<iframe src="` + e(src) + `"></iframe>`
	}
	body := `<div class="box"><div class="preview">` + preview + `</div><h1>` + e(sh.Name) + `</h1><p class="muted">` + storSize(size) +
		`</p><div class="actions"><a class="btn primary" href="` + e(dl) + `">Скачать</a></div>` +
		`<p class="small">Файл из <a href="` + e(storAppURL) + `">Хранилища</a> — облака в Telegram для Windows, Linux и Android.</p></div>`
	storHTML(w, 200, sh.Name, body)
}

func storJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// ---------- Приглашения в общие папки ----------

func storRandCode(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *storTG) serveI(w http.ResponseWriter, r *http.Request, parts []string) {
	if r.Method == "POST" && len(parts) == 2 && parts[1] == "new" {
		var inv storInvite
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&inv); err != nil ||
			inv.Folder == "" || len(inv.Folder) > 200 || len(inv.From) > 200 || len(inv.Username) > 64 || len(inv.Key) > 200 ||
			!(strings.HasPrefix(inv.Link, "https://t.me/+") || strings.HasPrefix(inv.Link, "https://t.me/joinchat/")) || len(inv.Link) > 200 {
			http.Error(w, "bad invite", 400)
			return
		}
		inv.Created = time.Now().Unix()
		code := storRandCode(9)
		s.mu.Lock()
		for k, v := range s.invites { // приглашения живут 30 дней
			if time.Since(time.Unix(v.Created, 0)) > 30*24*time.Hour {
				delete(s.invites, k)
			}
		}
		if len(s.invites) > 5000 {
			s.mu.Unlock()
			http.Error(w, "too many", 503)
			return
		}
		s.invites[code] = &inv
		s.saveLocked()
		s.mu.Unlock()
		storJSON(w, map[string]interface{}{"ok": true, "id": code})
		return
	}
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	code, asJSON := strings.CutSuffix(parts[1], ".json")
	s.mu.Lock()
	inv := s.invites[code]
	s.mu.Unlock()
	if !storCodeRe.MatchString(code) || inv == nil {
		if asJSON {
			storJSON(w, map[string]interface{}{"ok": false, "error": "приглашение не найдено или устарело"})
			return
		}
		storHTML(w, 404, "Приглашение", `<div class="box center"><h1>Приглашение не найдено</h1><p>Возможно, оно устарело — попросите прислать новое.</p></div>`)
		return
	}
	if asJSON {
		storJSON(w, map[string]interface{}{"ok": true, "from": inv.From, "username": inv.Username, "folder": inv.Folder, "link": inv.Link, "key": inv.Key})
		return
	}
	e := html.EscapeString
	who := e(inv.From)
	if inv.Username != "" {
		who += ` <span class="muted">@` + e(inv.Username) + `</span>`
	}
	self := "https://" + r.Host + "/i/" + code
	android := "intent://join?inv=" + url.QueryEscape(self) + "#Intent;scheme=hranilishche;package=kz.aristocrat.hranilishche;end"
	open := "hranilishche://join?inv=" + url.QueryEscape(self)
	body := `<div class="box center"><div class="ficon">👥</div><h1>` + who + `</h1><p>приглашает вас в общую папку</p><h1>📁 ` + e(inv.Folder) + `</h1>` +
		`<p class="small">Вы оба сможете добавлять, открывать и удалять файлы в этой папке. Она появится в вашем Хранилище.</p>` +
		`<div class="actions" style="justify-content:center"><a class="btn primary" id="openApp" href="` + e(open) + `" data-android="` + e(android) + `">Принять</a>` +
		`<a class="btn" href="#" onclick="document.getElementById('no').style.display='block';return false">Отклонить</a></div>` +
		`<p class="small" id="no" style="display:none">Вы отказались. Можно просто закрыть страницу.</p>` +
		`<p class="small">Нет Хранилища? <a href="` + e(storAppURL) + `">Скачайте его</a> (Windows, Linux, Android), войдите через Telegram и снова откройте эту ссылку.</p></div>`
	storHTML(w, 200, "Приглашение в папку «"+inv.Folder+"»", body)
}

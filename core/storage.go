//go:build dev

// Сервер ссылок «Хранилища» внутри раздачи (тот же порт 443 и тот же сертификат Let's Encrypt
// «…sslip.io», что у подписки Happ). Приложение «Хранилище» (облако в Internet Archive) делает
// ссылки «Поделиться» вида https://<ip>.sslip.io/s/<id>/<файл>: этот сервер (в Москве, где
// archive.org открыт) берёт файл из архива и отдаёт его — ссылка открывается там, где archive.org
// заблокирован. Ходит ТОЛЬКО в archive.org (не открытый прокси), отдельных программ и портов нет.
//   /s/<id>[/<файл>] — страница с просмотром и кнопками «Скачать» / «Открыть в Хранилище»
//   /d/<id>/<файл>   — сам файл (с перемоткой видео); ?dl=1 — скачать

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const storPlaceholder = ".hranilishche" // скрытый файл-метка папки в Хранилище
const storAppURL = "https://github.com/WeiterTrade/Hranilishche-Talant/releases/latest"

// storageWeb — обработчик страниц и файлов Хранилища для раздачи.
func (d *DevServer) storageWeb() http.Handler {
	d.storTG() // бот Хранилища (Telegram) запускается вместе с раздачей
	cl := &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: netDial, MaxIdleConnsPerHost: 8,
		IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 60 * time.Second}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // r.URL.Path уже раскодирован
		switch {
		case len(parts) >= 3 && parts[0] == "d":
			storDownload(w, r, cl, parts[1], strings.Join(parts[2:], "/"))
		case len(parts) >= 2 && parts[0] == "s":
			storPage(w, r, cl, parts[1], strings.Join(parts[2:], "/"), storAppURL)
		case len(parts) >= 2 && parts[0] == "t":
			d.storTG().serveT(w, r, parts)
		case len(parts) >= 2 && parts[0] == "tgw":
			d.storTG().serveTGW(w, r, parts)
		case len(parts) >= 2 && parts[0] == "i":
			d.storTG().serveI(w, r, parts)
		default:
			http.NotFound(w, r)
		}
	})
}

// StorageURL — адрес для «Хранилище → Настройки → Ссылки «Поделиться»».
func (d *DevServer) StorageURL() (string, error) {
	d.mu.Lock()
	port := d.directPort
	on := d.direct != nil
	d.mu.Unlock()
	if !on {
		return "", errors.New("сначала включите раздачу")
	}
	host, real := d.happHost()
	if !real {
		return "", errors.New("ещё нет сертификата Let's Encrypt (" + d.ACMEStatus() + "). Без него браузеры покажут ошибку — подождите несколько минут после включения раздачи")
	}
	u := "https://" + host
	if port != 443 {
		u += ":" + strconv.Itoa(port)
	}
	return u, nil
}

func storStr(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case []interface{}:
		if len(t) > 0 {
			return storStr(t[0])
		}
	}
	return ""
}

func storEscape(n string) string {
	p := strings.Split(n, "/")
	for i := range p {
		p[i] = url.PathEscape(p[i])
	}
	return strings.Join(p, "/")
}

var (
	storID  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	storSys = regexp.MustCompile(`(_meta\.xml|_files\.xml|_meta\.sqlite|_reviews\.xml|__ia_thumb\.jpg|\.torrent)$`)
)

func storDownload(w http.ResponseWriter, r *http.Request, cl *http.Client, id, file string) {
	if !storID.MatchString(id) || file == "" || strings.Contains(file, "..") {
		http.Error(w, "bad link", 400)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", "https://archive.org/download/"+id+"/"+storEscape(file), nil)
	req.Header.Set("User-Agent", "Hranilishche-Relay/1.0")
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	resp, err := cl.Do(req)
	if err != nil {
		http.Error(w, "archive.org недоступен: "+err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	name := file[strings.LastIndex(file, "/")+1:]
	disp := "inline"
	if r.URL.Query().Has("dl") {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(name))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(resp.StatusCode)
	io.CopyBuffer(w, resp.Body, make([]byte, 256<<10))
}

type storFile struct {
	Name, Source, Original string
	Size                   int64
}

func storMeta(ctx context.Context, cl *http.Client, id string) (string, []storFile, []storFile, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://archive.org/metadata/"+id, nil)
	req.Header.Set("User-Agent", "Hranilishche-Relay/1.0")
	resp, err := cl.Do(req)
	if err != nil {
		return "", nil, nil, err
	}
	defer resp.Body.Close()
	var m struct {
		Metadata map[string]interface{}   `json:"metadata"`
		Files    []map[string]interface{} `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&m); err != nil || m.Files == nil {
		return "", nil, nil, fmt.Errorf("не найдено")
	}
	var all, user []storFile
	for _, f := range m.Files {
		rf := storFile{Name: storStr(f["name"]), Source: storStr(f["source"]), Original: storStr(f["original"])}
		rf.Size, _ = strconv.ParseInt(storStr(f["size"]), 10, 64)
		all = append(all, rf)
		if rf.Source == "original" && !storSys.MatchString(rf.Name) && !strings.HasSuffix("/"+rf.Name, "/"+storPlaceholder) {
			user = append(user, rf)
		}
	}
	title := storStr(m.Metadata["title"])
	if title == "" {
		title = id
	}
	return title, all, user, nil
}

func storKind(name string) string {
	e := strings.ToLower(name[strings.LastIndex(name, ".")+1:])
	switch e {
	case "mp4", "webm", "m4v", "ogv", "mov":
		return "video"
	case "mkv", "avi", "wmv", "flv", "mpg", "mpeg", "3gp", "ts":
		return "video-other"
	case "mp3", "ogg", "oga", "flac", "wav", "m4a", "aac", "opus":
		return "audio"
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg":
		return "image"
	case "pdf":
		return "pdf"
	}
	return "other"
}

func storSize(n int64) string {
	f, u := float64(n), []string{"Б", "КБ", "МБ", "ГБ", "ТБ"}
	i := 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d Б", n)
	}
	if f < 10 {
		return fmt.Sprintf("%.1f %s", f, u[i])
	}
	return fmt.Sprintf("%.0f %s", f, u[i])
}

func storPage(w http.ResponseWriter, r *http.Request, cl *http.Client, id, file, appURL string) {
	if !storID.MatchString(id) {
		storHTML(w, 400, "Ошибка", `<div class="box center"><h1>Неверная ссылка</h1></div>`)
		return
	}
	title, all, user, err := storMeta(r.Context(), cl, id)
	if err != nil {
		storHTML(w, 404, "Не найдено", `<div class="box center"><h1>Файл не найден</h1><p>Возможно, архив ещё обрабатывает загрузку — попробуйте через несколько минут.</p></div>`)
		return
	}
	e := html.EscapeString
	q := "id=" + url.QueryEscape(id)
	if file != "" {
		q += "&file=" + url.QueryEscape(file)
	}
	fallback := "https://" + r.Host + r.URL.EscapedPath() + "?web=1"
	android := "intent://open?" + q + "#Intent;scheme=hranilishche;package=kz.aristocrat.hranilishche;S.browser_fallback_url=" + url.QueryEscape(fallback) + ";end"
	openBtn := `<a class="btn" id="openApp" href="` + e("hranilishche://open?"+q) + `" data-android="` + e(android) + `">Открыть в Хранилище</a>`
	getApp := ""
	if appURL != "" {
		getApp = `<p class="small">Нет приложения? <a href="` + e(appURL) + `">Скачать Хранилище</a> — Windows, Linux, Android.</p>`
	}
	if file == "" && len(user) == 1 && !strings.Contains(user[0].Name, "/") {
		file = user[0].Name
	}
	var body string
	if file != "" {
		var f *storFile
		for i := range user {
			if user[i].Name == file {
				f = &user[i]
			}
		}
		if f == nil {
			storHTML(w, 404, "Не найдено", `<div class="box center"><h1>Файл не найден</h1></div>`)
			return
		}
		src := "/d/" + id + "/" + storEscape(file)
		k := storKind(file)
		if k == "video-other" {
			for _, d := range all {
				if d.Source == "derivative" && d.Original == file && strings.HasSuffix(strings.ToLower(d.Name), ".mp4") {
					src, k = "/d/"+id+"/"+storEscape(d.Name), "video"
				}
			}
		}
		preview := `<div class="ficon">📄</div>`
		switch k {
		case "image":
			preview = `<img src="` + src + `" alt="">`
		case "video":
			preview = `<video src="` + src + `" controls playsinline preload="metadata"></video>`
		case "audio":
			preview = `<audio src="` + src + `" controls></audio>`
		case "pdf":
			preview = `<iframe src="` + src + `"></iframe>`
		}
		name := file[strings.LastIndex(file, "/")+1:]
		body = `<div class="box"><div class="preview">` + preview + `</div><h1>` + e(name) + `</h1><p class="muted">` + storSize(f.Size) +
			`</p><div class="actions"><a class="btn primary" href="/d/` + id + "/" + storEscape(file) + `?dl=1">Скачать</a>` + openBtn + `</div>` + getApp + `</div>`
		title = name
	} else {
		var rows strings.Builder
		for _, f := range user {
			rows.WriteString(`<a class="row" href="/s/` + id + "/" + storEscape(f.Name) + `"><span>` + e(f.Name) + `</span><span class="muted">` + storSize(f.Size) + `</span></a>`)
		}
		body = `<div class="box"><h1>📁 ` + e(title) + `</h1><p class="muted">` + fmt.Sprint(len(user)) + ` файлов</p><div class="list">` + rows.String() +
			`</div><div class="actions">` + openBtn + `</div>` + getApp + `</div>`
	}
	storHTML(w, 200, title, body)
}

func storHTML(w http.ResponseWriter, code int, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	t := html.EscapeString(title)
	io.WriteString(w, `<!DOCTYPE html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>`+t+` — Хранилище</title><meta property="og:title" content="`+t+`"><meta property="og:site_name" content="Хранилище">
<style>
*{box-sizing:border-box}body{margin:0;font-family:"Segoe UI",Roboto,Arial,sans-serif;background:linear-gradient(160deg,#e8efff,#f4f6fa 60%);color:#1d2433;min-height:100vh}
.top{display:flex;align-items:center;gap:10px;padding:14px 20px;font-weight:700;font-size:18px}
.logo{width:30px;height:30px;border-radius:8px;background:linear-gradient(160deg,#3a7bf5,#5446dc);color:#fff;display:flex;align-items:center;justify-content:center}
.box{max-width:900px;margin:10px auto 40px;background:#fff;border-radius:18px;padding:24px;box-shadow:0 10px 40px rgba(29,36,51,.08)}
.center{text-align:center;max-width:520px}h1{font-size:22px;margin:14px 0 4px;word-break:break-word}.muted{color:#6b7488;margin:0}
.preview{background:#0e1117;border-radius:12px;overflow:hidden;display:flex;justify-content:center;align-items:center;min-height:120px}
.preview img,.preview video{max-width:100%;max-height:70vh;display:block}.preview audio{width:90%;margin:30px}.preview iframe{width:100%;height:70vh;border:0;background:#fff}
.ficon{font-size:64px;padding:30px}.actions{display:flex;gap:10px;flex-wrap:wrap;margin-top:18px}
.btn{display:inline-block;padding:12px 20px;border-radius:12px;border:1px solid #d5dbe6;color:#1d2433;text-decoration:none;font-weight:600}
.btn.primary{background:#2f6fed;border-color:#2f6fed;color:#fff}.small{font-size:13px;color:#6b7488;margin-top:14px}a{color:#2f6fed}
.list{margin-top:14px;border:1px solid #eef1f6;border-radius:12px;overflow:hidden}.row{display:flex;justify-content:space-between;gap:10px;padding:12px 14px;border-top:1px solid #eef1f6;color:#1d2433;text-decoration:none}.row:first-child{border-top:0}.row:hover{background:#f8fafc}
</style></head><body><div class="top"><div class="logo">☁</div>Хранилище</div>`+body+`
<script>var b=document.getElementById('openApp');if(b&&/Android/i.test(navigator.userAgent)&&!/[?&]web=1/.test(location.search))b.href=b.getAttribute('data-android');</script>
</body></html>`)
}

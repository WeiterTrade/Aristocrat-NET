//go:build dev

package main

// Настоящий сертификат Let's Encrypt для раздачи — нужен Happ и подобным приложениям
// (они не доверяют самодельному сертификату). Имя сервера — бесплатное «<ip-через-дефисы>.sslip.io»:
// такое имя само указывает на IP сервера, покупать домен не нужно.
//
// Получение — по протоколу ACME (RFC 8555) с проверкой tls-alpn-01 (RFC 8737) прямо на порту 443
// раздачи: Let's Encrypt подключается к серверу с ALPN «acme-tls/1», и сервер показывает ему
// особый временный сертификат. Сертификат продлевается сам за 30 дней до окончания.
// Наши приложения по-прежнему ходят с самодельным сертификатом (они сверяют его отпечаток).

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Адрес Let's Encrypt и HTTP-клиент — переменные только ради теста (там — поддельный сервер ACME).
var (
	acmeDirectoryURL = "https://acme-v02.api.letsencrypt.org/directory"
	acmeHTTP         = &http.Client{Timeout: 30 * time.Second}
	acmePoll         = 2 * time.Second
)

var oidAcmeIdentifier = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 31}

// sslipHost — имя сервера по его IPv4: 185.73.126.250 → 185-73-126-250.sslip.io.
func sslipHost(ip string) string {
	return strings.ReplaceAll(ip, ".", "-") + ".sslip.io"
}

type acmeState struct {
	mu        sync.Mutex
	cert      *tls.Certificate // действующий сертификат Let's Encrypt (nil — ещё нет)
	host      string
	notAfter  time.Time
	challenge map[string]*tls.Certificate // имя → временный сертификат проверки tls-alpn-01
	running   bool
	lastErr   string
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// acmeClient — минимальный клиент ACME (только то, что нужно для одного имени).
type acmeClient struct {
	key   *ecdsa.PrivateKey
	kid   string
	dir   map[string]any
	nonce string
	hc    *http.Client
}

func (c *acmeClient) jwk() map[string]string {
	size := (c.key.Curve.Params().BitSize + 7) / 8
	x, y := make([]byte, size), make([]byte, size)
	c.key.X.FillBytes(x)
	c.key.Y.FillBytes(y)
	return map[string]string{"crv": "P-256", "kty": "EC", "x": b64(x), "y": b64(y)}
}

// thumbprint — отпечаток ключа учётной записи (RFC 7638): поля по алфавиту, без пробелов.
func (c *acmeClient) thumbprint() string {
	j := c.jwk()
	s := `{"crv":"` + j["crv"] + `","kty":"` + j["kty"] + `","x":"` + j["x"] + `","y":"` + j["y"] + `"}`
	sum := sha256.Sum256([]byte(s))
	return b64(sum[:])
}

func (c *acmeClient) getNonce() error {
	if c.nonce != "" {
		return nil
	}
	u, _ := c.dir["newNonce"].(string)
	resp, err := c.hc.Head(u)
	if err != nil {
		return err
	}
	resp.Body.Close()
	c.nonce = resp.Header.Get("Replay-Nonce")
	if c.nonce == "" {
		return errors.New("ACME: нет nonce")
	}
	return nil
}

// post — запрос JWS (payload nil — POST-as-GET).
func (c *acmeClient) post(url string, payload any) (*http.Response, []byte, error) {
	for attempt := 0; attempt < 3; attempt++ {
		if err := c.getNonce(); err != nil {
			return nil, nil, err
		}
		prot := map[string]any{"alg": "ES256", "nonce": c.nonce, "url": url}
		if c.kid != "" {
			prot["kid"] = c.kid
		} else {
			prot["jwk"] = c.jwk()
		}
		c.nonce = ""
		pb, _ := json.Marshal(prot)
		pl := ""
		if payload != nil {
			b, _ := json.Marshal(payload)
			pl = b64(b)
		}
		signIn := b64(pb) + "." + pl
		h := sha256.Sum256([]byte(signIn))
		r, s, err := ecdsa.Sign(rand.Reader, c.key, h[:])
		if err != nil {
			return nil, nil, err
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		body, _ := json.Marshal(map[string]string{"protected": b64(pb), "payload": pl, "signature": b64(sig)})
		req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/jose+json")
		resp, err := c.hc.Do(req)
		if err != nil {
			return nil, nil, err
		}
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		c.nonce = resp.Header.Get("Replay-Nonce")
		if resp.StatusCode == 400 && bytes.Contains(rb, []byte("badNonce")) {
			continue
		}
		if resp.StatusCode >= 400 {
			return resp, rb, fmt.Errorf("ACME %s: %d %s", url, resp.StatusCode, strings.TrimSpace(string(rb)))
		}
		return resp, rb, nil
	}
	return nil, nil, errors.New("ACME: badNonce")
}

// acmeChallengeCert — временный сертификат проверки tls-alpn-01 (RFC 8737).
func acmeChallengeCert(host, keyAuth string) (*tls.Certificate, error) {
	sum := sha256.Sum256([]byte(keyAuth))
	ext, err := asn1.Marshal(sum[:])
	if err != nil {
		return nil, err
	}
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{host},
		ExtraExtensions: []pkix.Extension{{Id: oidAcmeIdentifier, Critical: true, Value: ext}},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &pk.PublicKey, pk)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: pk}, nil
}

// obtain — получить сертификат для host (проверка через st.challenge на порту 443).
func (st *acmeState) obtain(accountKey *ecdsa.PrivateKey, host string, logf func(string, ...any)) (certPEM, keyPEM []byte, err error) {
	c := &acmeClient{key: accountKey, hc: acmeHTTP}
	resp, err := c.hc.Get(acmeDirectoryURL)
	if err != nil {
		return nil, nil, err
	}
	err = json.NewDecoder(resp.Body).Decode(&c.dir)
	resp.Body.Close()
	if err != nil {
		return nil, nil, err
	}
	str := func(k string) string { s, _ := c.dir[k].(string); return s }
	// учётная запись
	r, _, err := c.post(str("newAccount"), map[string]any{"termsOfServiceAgreed": true})
	if err != nil {
		return nil, nil, err
	}
	c.kid = r.Header.Get("Location")
	// заказ
	r, body, err := c.post(str("newOrder"), map[string]any{"identifiers": []map[string]string{{"type": "dns", "value": host}}})
	if err != nil {
		return nil, nil, err
	}
	orderURL := r.Header.Get("Location")
	var order struct {
		Status         string   `json:"status"`
		Authorizations []string `json:"authorizations"`
		Finalize       string   `json:"finalize"`
		Certificate    string   `json:"certificate"`
	}
	if err := json.Unmarshal(body, &order); err != nil {
		return nil, nil, err
	}
	// проверка tls-alpn-01
	for _, az := range order.Authorizations {
		_, ab, err := c.post(az, nil)
		if err != nil {
			return nil, nil, err
		}
		var auth struct {
			Status     string `json:"status"`
			Challenges []struct {
				Type, URL, Token string
			} `json:"challenges"`
		}
		if err := json.Unmarshal(ab, &auth); err != nil {
			return nil, nil, err
		}
		if auth.Status == "valid" {
			continue
		}
		var chURL, token string
		for _, ch := range auth.Challenges {
			if ch.Type == "tls-alpn-01" {
				chURL, token = ch.URL, ch.Token
			}
		}
		if chURL == "" {
			return nil, nil, errors.New("Let's Encrypt не предложил проверку tls-alpn-01")
		}
		cc, err := acmeChallengeCert(host, token+"."+c.thumbprint())
		if err != nil {
			return nil, nil, err
		}
		st.mu.Lock()
		st.challenge[host] = cc
		st.mu.Unlock()
		defer func() { st.mu.Lock(); delete(st.challenge, host); st.mu.Unlock() }()
		if _, _, err := c.post(chURL, map[string]any{}); err != nil {
			return nil, nil, err
		}
		ok := false
		for i := 0; i < 30; i++ {
			time.Sleep(acmePoll)
			_, ab, err := c.post(az, nil)
			if err != nil {
				return nil, nil, err
			}
			_ = json.Unmarshal(ab, &auth)
			if auth.Status == "valid" {
				ok = true
				break
			}
			if auth.Status == "invalid" {
				return nil, nil, fmt.Errorf("Let's Encrypt не смог проверить сервер (порт 443 закрыт снаружи?): %s", strings.TrimSpace(string(ab)))
			}
		}
		if !ok {
			return nil, nil, errors.New("Let's Encrypt долго не проверяет сервер")
		}
	}
	// ключ сертификата и запрос (CSR)
	ck, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: host}, DNSNames: []string{host}}, ck)
	if err != nil {
		return nil, nil, err
	}
	if _, body, err = c.post(order.Finalize, map[string]string{"csr": b64(csr)}); err != nil {
		return nil, nil, err
	}
	_ = json.Unmarshal(body, &order)
	for i := 0; i < 30 && order.Status != "valid"; i++ {
		if order.Status == "invalid" {
			return nil, nil, errors.New("Let's Encrypt отклонил заказ сертификата")
		}
		time.Sleep(acmePoll)
		if _, body, err = c.post(orderURL, nil); err != nil {
			return nil, nil, err
		}
		_ = json.Unmarshal(body, &order)
	}
	if order.Certificate == "" {
		return nil, nil, errors.New("Let's Encrypt не выдал сертификат")
	}
	_, chain, err := c.post(order.Certificate, nil)
	if err != nil {
		return nil, nil, err
	}
	kb, _ := x509.MarshalECPrivateKey(ck)
	logf("Сертификат Let's Encrypt получен для %s", host)
	return chain, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}

// ---------------------------------------------------------------------------
// Раздача: какой сертификат показывать.

// tlsConfigFor — сертификат по имени, которое спросил клиент: проверка Let's Encrypt,
// настоящий сертификат для «…sslip.io» или самодельный (наши приложения).
func (d *DevServer) tlsConfigFor(base *tls.Config) *tls.Config {
	cfg := base.Clone()
	cfg.GetConfigForClient = func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		st := &d.acme
		st.mu.Lock()
		ch, le, leHost := st.challenge[h.ServerName], st.cert, st.host
		st.mu.Unlock()
		for _, p := range h.SupportedProtos {
			if p == "acme-tls/1" && ch != nil {
				return &tls.Config{Certificates: []tls.Certificate{*ch}, NextProtos: []string{"acme-tls/1"}, MinVersion: tls.VersionTLS12}, nil
			}
		}
		if le != nil && h.ServerName == leHost {
			c := base.Clone()
			c.Certificates = []tls.Certificate{*le}
			// Только HTTP/1.1: подписка отдаётся по HTTP/1.1, а Happ при «h2» ждёт HTTP/2
			// («Required SETTINGS preface not received»). Trojan на это не смотрит.
			c.NextProtos = []string{"http/1.1"}
			return c, nil
		}
		return nil, nil // самодельный сертификат
	}
	return cfg
}

// acmeLoad — сохранённый сертификат Let's Encrypt (если есть и ещё действует).
func (d *DevServer) acmeLoad() {
	st := &d.acme
	cert, err := tls.LoadX509KeyPair(d.path("le.crt"), d.path("le.key"))
	if err != nil {
		return
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().After(leaf.NotAfter) || len(leaf.DNSNames) == 0 {
		return
	}
	st.mu.Lock()
	st.cert, st.host, st.notAfter = &cert, leaf.DNSNames[0], leaf.NotAfter
	st.mu.Unlock()
}

// acmeEnsure — получить или продлить сертификат для текущего IP (в фоне; только порт 443).
func (d *DevServer) acmeEnsure() {
	st := &d.acme
	d.mu.Lock()
	port := d.directPort
	d.mu.Unlock()
	if port != 443 {
		st.mu.Lock()
		st.lastErr = "нужен порт 443 (раздача сейчас на другом порту)"
		st.mu.Unlock()
		return
	}
	ip, _, err := publicIP()
	if err != nil {
		return
	}
	host := sslipHost(ip)
	st.mu.Lock()
	if st.running || (st.cert != nil && st.host == host && time.Until(st.notAfter) > 30*24*time.Hour) {
		st.mu.Unlock()
		return
	}
	st.running = true
	st.mu.Unlock()
	defer func() { st.mu.Lock(); st.running = false; st.mu.Unlock() }()

	key, err := d.acmeAccountKey()
	if err == nil {
		var cp, kp []byte
		if cp, kp, err = st.obtain(key, host, d.a.logf); err == nil {
			_ = os.WriteFile(d.path("le.crt"), cp, 0o600)
			_ = os.WriteFile(d.path("le.key"), kp, 0o600)
			d.acmeLoad()
			d.addJournal(time.Now().Format("02.01 15:04") + " · получен сертификат Let's Encrypt для " + host)
			return
		}
	}
	st.mu.Lock()
	st.lastErr = err.Error()
	st.mu.Unlock()
	d.a.logf("Сертификат Let's Encrypt не получен: %v", err)
}

func (d *DevServer) acmeAccountKey() (*ecdsa.PrivateKey, error) {
	p := d.path("le-account.key")
	if b, err := os.ReadFile(p); err == nil {
		if blk, _ := pem.Decode(b); blk != nil {
			if k, err := x509.ParseECPrivateKey(blk.Bytes); err == nil {
				return k, nil
			}
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	kb, _ := x509.MarshalECPrivateKey(k)
	_ = os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return k, nil
}

// acmeLoop — при включённой раздаче: сразу и затем раз в сутки (продление).
func (d *DevServer) acmeLoop() {
	for d.On() {
		d.acmeEnsure()
		for i := 0; i < 24*60 && d.On(); i++ {
			time.Sleep(time.Minute)
		}
	}
}

// happHost — имя сервера для Happ: «…sslip.io» с настоящим сертификатом, иначе — IP (самодельный).
func (d *DevServer) happHost() (host string, real bool) {
	st := &d.acme
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.cert != nil && time.Now().Before(st.notAfter) {
		return st.host, true
	}
	return "", false
}

// ACMEStatus — для интерфейса.
func (d *DevServer) ACMEStatus() string {
	st := &d.acme
	st.mu.Lock()
	defer st.mu.Unlock()
	switch {
	case st.cert != nil:
		return "сертификат Let's Encrypt для " + st.host + " до " + st.notAfter.Format("02.01.2006")
	case st.running:
		return "получаю сертификат Let's Encrypt…"
	case st.lastErr != "":
		return "сертификата пока нет: " + st.lastErr
	}
	return "сертификата пока нет"
}

var _ crypto.Signer = (*ecdsa.PrivateKey)(nil)

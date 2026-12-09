//go:build dev

package main

import (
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
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Поддельный Let's Encrypt: проверяет подписи JWS, сам подключается к серверу с ALPN acme-tls/1
// (как настоящий) и выдаёт сертификат. Так проверяется весь путь получения сертификата.
func TestACMEObtainTLSALPN(t *testing.T) {
	// сервер раздачи с проверкой tls-alpn-01
	d := &DevServer{a: &App{dir: t.TempDir()}}
	d.acme.challenge = map[string]*tls.Certificate{}
	self, _ := acmeChallengeCert("www.microsoft.com", "x")
	ln, err := tls.Listen("tcp", "127.0.0.1:0", d.tlsConfigFor(&tls.Config{Certificates: []tls.Certificate{*self}}))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { c.(*tls.Conn).Handshake(); c.Close() }()
		}
	}()
	host := "1-2-3-4.sslip.io"

	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var mu sync.Mutex
	var acctKey *ecdsa.PublicKey
	var srv *httptest.Server
	authzStatus, token := "pending", "tok123"
	verify := func(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
		var jws struct{ Protected, Payload, Signature string }
		json.NewDecoder(r.Body).Decode(&jws)
		pb, _ := base64.RawURLEncoding.DecodeString(jws.Protected)
		var prot struct {
			Alg, Nonce, URL, Kid string
			Jwk                  map[string]string
		}
		json.Unmarshal(pb, &prot)
		mu.Lock()
		if prot.Jwk != nil {
			x, _ := base64.RawURLEncoding.DecodeString(prot.Jwk["x"])
			y, _ := base64.RawURLEncoding.DecodeString(prot.Jwk["y"])
			acctKey = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		}
		k := acctKey
		mu.Unlock()
		sig, _ := base64.RawURLEncoding.DecodeString(jws.Signature)
		h := sha256.Sum256([]byte(jws.Protected + "." + jws.Payload))
		if prot.Alg != "ES256" || prot.Nonce == "" || prot.URL != srv.URL+r.URL.Path || k == nil || len(sig) != 64 ||
			!ecdsa.Verify(k, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			http.Error(w, "bad jws", 400)
			return nil, false
		}
		pl, _ := base64.RawURLEncoding.DecodeString(jws.Payload)
		w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano()))
		return pl, true
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/dir", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"newNonce": srv.URL + "/nonce", "newAccount": srv.URL + "/acct", "newOrder": srv.URL + "/order"})
	})
	mux.HandleFunc("/nonce", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Replay-Nonce", "n1") })
	mux.HandleFunc("/acct", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := verify(w, r); ok {
			w.Header().Set("Location", srv.URL+"/acct/1")
			w.WriteHeader(201)
			io.WriteString(w, "{}")
		}
	})
	mux.HandleFunc("/order", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := verify(w, r); ok {
			w.Header().Set("Location", srv.URL+"/order/1")
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]any{"status": "pending", "authorizations": []string{srv.URL + "/authz"}, "finalize": srv.URL + "/finalize"})
		}
	})
	mux.HandleFunc("/authz", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := verify(w, r); ok {
			mu.Lock()
			st := authzStatus
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"status": st, "challenges": []map[string]string{
				{"type": "http-01", "url": srv.URL + "/ch-http", "token": "zzz"},
				{"type": "tls-alpn-01", "url": srv.URL + "/ch", "token": token}}})
		}
	})
	mux.HandleFunc("/ch", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := verify(w, r); !ok {
			return
		}
		io.WriteString(w, "{}")
		go func() { // как Let's Encrypt: подключиться с ALPN acme-tls/1 и проверить расширение
			c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: host, NextProtos: []string{"acme-tls/1"}, InsecureSkipVerify: true})
			res := "invalid"
			if err == nil {
				cs := c.ConnectionState()
				leaf := cs.PeerCertificates[0]
				mu.Lock()
				j := map[string]string{"crv": "P-256", "kty": "EC", "x": base64.RawURLEncoding.EncodeToString(pad32(acctKey.X)), "y": base64.RawURLEncoding.EncodeToString(pad32(acctKey.Y))}
				mu.Unlock()
				tp := sha256.Sum256([]byte(`{"crv":"` + j["crv"] + `","kty":"` + j["kty"] + `","x":"` + j["x"] + `","y":"` + j["y"] + `"}`))
				want := sha256.Sum256([]byte(token + "." + base64.RawURLEncoding.EncodeToString(tp[:])))
				for _, e := range leaf.Extensions {
					var got []byte
					if e.Id.Equal(asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 31}) && e.Critical {
						if _, err := asn1.Unmarshal(e.Value, &got); err == nil && string(got) == string(want[:]) &&
							cs.NegotiatedProtocol == "acme-tls/1" && leaf.DNSNames[0] == host {
							res = "valid"
						}
					}
				}
				c.Close()
			}
			mu.Lock()
			authzStatus = res
			mu.Unlock()
		}()
	})
	var issued []byte
	mux.HandleFunc("/finalize", func(w http.ResponseWriter, r *http.Request) {
		pl, ok := verify(w, r)
		if !ok {
			return
		}
		var f struct{ CSR string }
		json.Unmarshal(pl, &f)
		der, _ := base64.RawURLEncoding.DecodeString(f.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil || csr.CheckSignature() != nil || csr.DNSNames[0] != host {
			http.Error(w, "bad csr", 400)
			return
		}
		tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
			NotBefore: time.Now(), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		cd, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, csr.PublicKey, caKey)
		issued = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cd})
		json.NewEncoder(w).Encode(map[string]any{"status": "valid", "certificate": srv.URL + "/cert"})
	})
	mux.HandleFunc("/cert", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := verify(w, r); ok {
			w.Write(issued)
		}
	})
	srv = httptest.NewTLSServer(mux)
	defer srv.Close()
	oldDir, oldHTTP, oldPoll := acmeDirectoryURL, acmeHTTP, acmePoll
	defer func() { acmeDirectoryURL, acmeHTTP, acmePoll = oldDir, oldHTTP, oldPoll }()
	acmeDirectoryURL, acmeHTTP, acmePoll = srv.URL+"/dir", srv.Client(), 50*time.Millisecond

	key, _ := d.acmeAccountKey()
	certPEM, keyPEM, err := d.acme.obtain(key, host, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	// получив сертификат, сервер показывает его по имени …sslip.io, а наши приложения — самодельный
	d.acme.mu.Lock()
	c, _ := tls.X509KeyPair(certPEM, keyPEM)
	d.acme.cert, d.acme.host, d.acme.notAfter = &c, host, time.Now().Add(80*24*time.Hour)
	d.acme.mu.Unlock()
	for sni, want := range map[string]string{host: host, "www.microsoft.com": "www.microsoft.com"} {
		cc, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: sni, InsecureSkipVerify: true, NextProtos: []string{"h2", "http/1.1"}})
		if err != nil {
			t.Fatal(err)
		}
		if got := cc.ConnectionState().PeerCertificates[0].Subject.CommonName; got != want {
			t.Errorf("SNI %s: сертификат %s", sni, got)
		}
		if p := cc.ConnectionState().NegotiatedProtocol; sni == host && p == "h2" {
			t.Errorf("для Happ согласован HTTP/2 — подписка не загрузится")
		}
		cc.Close()
	}
	if h, real := d.happHost(); !real || h != host {
		t.Fatal("happHost")
	}
	if !strings.HasSuffix(sslipHost("185.73.126.250"), "185-73-126-250.sslip.io") {
		t.Fatal(sslipHost("185.73.126.250"))
	}
	_ = net.IPv4len
}

func pad32(b *big.Int) []byte { out := make([]byte, 32); b.FillBytes(out); return out }

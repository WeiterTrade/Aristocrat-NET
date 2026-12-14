//go:build dev

package main

// ZIP всей папки «на лету» — без сжатия (фильмы и фото всё равно не сжимаются), поэтому размер
// архива известен заранее и любое место архива можно отдать отдельно: работают докачка и
// загрузчики в несколько потоков. Контрольные суммы (CRC32) считаются по ходу скачивания и
// запоминаются; если докачка начинается с середины файла, сервер дочитывает его сам.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type zipEntry struct {
	name  string
	size  int64
	open  func() (io.ReaderAt, error)
	key   string // ключ для запоминания CRC
	hdr   int64  // начало локального заголовка
	data  int64  // начало данных
	desc  int64  // начало дескриптора
	dlen  int64  // длина дескриптора
	zip64 bool
}

type zipCRCs struct {
	mu   sync.Mutex
	m    map[string]uint32
	path string
}

func loadZipCRCs(dir string) *zipCRCs {
	c := &zipCRCs{m: map[string]uint32{}, path: filepath.Join(dir, "zip-crc.json")}
	if b, err := os.ReadFile(c.path); err == nil {
		json.Unmarshal(b, &c.m)
	}
	return c
}

func (c *zipCRCs) get(k string) (uint32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok
}

func (c *zipCRCs) put(k string, v uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.m[k]; ok && old == v {
		return
	}
	c.m[k] = v
	if b, err := json.Marshal(c.m); err == nil {
		tmp := c.path + ".tmp"
		if os.WriteFile(tmp, b, 0600) == nil {
			os.Rename(tmp, c.path)
		}
	}
}

// zipArchive — архив как io.ReaderAt (для http.ServeContent).
type zipArchive struct {
	ents    []*zipEntry
	crcs    *zipCRCs
	dosTime uint16
	dosDate uint16
	cd      []byte // центральный каталог и концовка (строится, когда известны все CRC)
	cdOff   int64
	total   int64

	mu      sync.Mutex
	run     map[int]*zipRun // CRC «по ходу» последовательного чтения
	readers map[int]io.ReaderAt
	cdOnce  sync.Mutex
}

type zipRun struct {
	pos int64
	crc uint32
}

const (
	zipLocalLen = 30
	zipCDLen    = 46
	zipMax32    = 0xFFFFFFFF
)

func newZipArchive(ents []*zipEntry, crcs *zipCRCs, mod time.Time) *zipArchive {
	z := &zipArchive{ents: ents, crcs: crcs, run: map[int]*zipRun{}, readers: map[int]io.ReaderAt{}}
	mod = mod.Local()
	if mod.Year() < 1980 {
		mod = time.Date(1980, 1, 1, 0, 0, 0, 0, time.Local)
	}
	z.dosDate = uint16(mod.Day() + int(mod.Month())<<5 + (mod.Year()-1980)<<9)
	z.dosTime = uint16(mod.Second()/2 + mod.Minute()<<5 + mod.Hour()<<11)
	off := int64(0)
	for _, e := range ents {
		e.hdr = off
		e.data = off + zipLocalLen + int64(len(e.name))
		e.desc = e.data + e.size
		e.zip64 = e.size >= zipMax32
		e.dlen = 16
		if e.zip64 {
			e.dlen = 24
		}
		off = e.desc + e.dlen
	}
	z.cdOff = off
	z.total = off + z.cdSize()
	return z
}

// cdSize — размер центрального каталога и концовки (не зависит от CRC).
func (z *zipArchive) cdSize() int64 {
	n := int64(0)
	for _, e := range z.ents {
		n += zipCDLen + int64(len(e.name))
		if x := z.extraLen(e); x > 0 {
			n += 4 + x
		}
	}
	if z.needZip64(n) {
		n += 56 + 20
	}
	return n + 22
}

func (z *zipArchive) extraLen(e *zipEntry) int64 {
	x := int64(0)
	if e.size >= zipMax32 {
		x += 16 // распакованный и сжатый размер
	}
	if e.hdr >= zipMax32 {
		x += 8
	}
	return x
}

func (z *zipArchive) needZip64(cdLen int64) bool {
	return len(z.ents) >= 0xFFFF || z.cdOff >= zipMax32 || cdLen >= zipMax32
}

func (z *zipArchive) Size() int64 { return z.total }

func (z *zipArchive) local(e *zipEntry) []byte {
	b := make([]byte, 0, zipLocalLen+len(e.name))
	b = binary.LittleEndian.AppendUint32(b, 0x04034b50)
	b = binary.LittleEndian.AppendUint16(b, 45)     // версия
	b = binary.LittleEndian.AppendUint16(b, 0x0808) // дескриптор после данных + имена в UTF-8
	b = binary.LittleEndian.AppendUint16(b, 0)      // без сжатия
	b = binary.LittleEndian.AppendUint16(b, z.dosTime)
	b = binary.LittleEndian.AppendUint16(b, z.dosDate)
	b = append(b, make([]byte, 12)...) // CRC и размеры — в дескрипторе
	b = binary.LittleEndian.AppendUint16(b, uint16(len(e.name)))
	b = binary.LittleEndian.AppendUint16(b, 0)
	return append(b, e.name...)
}

func (z *zipArchive) descriptor(e *zipEntry, crc uint32) []byte {
	b := make([]byte, 0, 24)
	b = binary.LittleEndian.AppendUint32(b, 0x08074b50)
	b = binary.LittleEndian.AppendUint32(b, crc)
	if e.zip64 {
		b = binary.LittleEndian.AppendUint64(b, uint64(e.size))
		b = binary.LittleEndian.AppendUint64(b, uint64(e.size))
	} else {
		b = binary.LittleEndian.AppendUint32(b, uint32(e.size))
		b = binary.LittleEndian.AppendUint32(b, uint32(e.size))
	}
	return b
}

func (z *zipArchive) buildCD(crcs []uint32) []byte {
	var b []byte
	for i, e := range z.ents {
		b = binary.LittleEndian.AppendUint32(b, 0x02014b50)
		b = binary.LittleEndian.AppendUint16(b, 45)
		b = binary.LittleEndian.AppendUint16(b, 45)
		b = binary.LittleEndian.AppendUint16(b, 0x0808)
		b = binary.LittleEndian.AppendUint16(b, 0)
		b = binary.LittleEndian.AppendUint16(b, z.dosTime)
		b = binary.LittleEndian.AppendUint16(b, z.dosDate)
		b = binary.LittleEndian.AppendUint32(b, crcs[i])
		sz := uint32(e.size)
		if e.size >= zipMax32 {
			sz = zipMax32
		}
		b = binary.LittleEndian.AppendUint32(b, sz)
		b = binary.LittleEndian.AppendUint32(b, sz)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(e.name)))
		x := z.extraLen(e)
		if x > 0 {
			x += 4
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(x))
		b = binary.LittleEndian.AppendUint16(b, 0) // комментарий
		b = binary.LittleEndian.AppendUint16(b, 0) // диск
		b = binary.LittleEndian.AppendUint16(b, 0) // внутр. атрибуты
		b = binary.LittleEndian.AppendUint32(b, 0) // внеш. атрибуты
		ho := uint32(e.hdr)
		if e.hdr >= zipMax32 {
			ho = zipMax32
		}
		b = binary.LittleEndian.AppendUint32(b, ho)
		b = append(b, e.name...)
		if x > 0 {
			b = binary.LittleEndian.AppendUint16(b, 0x0001)
			b = binary.LittleEndian.AppendUint16(b, uint16(x-4))
			if e.size >= zipMax32 {
				b = binary.LittleEndian.AppendUint64(b, uint64(e.size))
				b = binary.LittleEndian.AppendUint64(b, uint64(e.size))
			}
			if e.hdr >= zipMax32 {
				b = binary.LittleEndian.AppendUint64(b, uint64(e.hdr))
			}
		}
	}
	cdLen := int64(len(b))
	n := len(z.ents)
	if z.needZip64(cdLen) {
		end64 := z.cdOff + cdLen
		b = binary.LittleEndian.AppendUint32(b, 0x06064b50)
		b = binary.LittleEndian.AppendUint64(b, 44)
		b = binary.LittleEndian.AppendUint16(b, 45)
		b = binary.LittleEndian.AppendUint16(b, 45)
		b = binary.LittleEndian.AppendUint32(b, 0)
		b = binary.LittleEndian.AppendUint32(b, 0)
		b = binary.LittleEndian.AppendUint64(b, uint64(n))
		b = binary.LittleEndian.AppendUint64(b, uint64(n))
		b = binary.LittleEndian.AppendUint64(b, uint64(cdLen))
		b = binary.LittleEndian.AppendUint64(b, uint64(z.cdOff))
		b = binary.LittleEndian.AppendUint32(b, 0x07064b50)
		b = binary.LittleEndian.AppendUint32(b, 0)
		b = binary.LittleEndian.AppendUint64(b, uint64(end64))
		b = binary.LittleEndian.AppendUint32(b, 1)
	}
	b = binary.LittleEndian.AppendUint32(b, 0x06054b50)
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = binary.LittleEndian.AppendUint16(b, 0)
	cnt := uint16(n)
	if n >= 0xFFFF {
		cnt = 0xFFFF
	}
	b = binary.LittleEndian.AppendUint16(b, cnt)
	b = binary.LittleEndian.AppendUint16(b, cnt)
	cl, co := uint32(cdLen), uint32(z.cdOff)
	if cdLen >= zipMax32 {
		cl = zipMax32
	}
	if z.cdOff >= zipMax32 {
		co = zipMax32
	}
	b = binary.LittleEndian.AppendUint32(b, cl)
	b = binary.LittleEndian.AppendUint32(b, co)
	return binary.LittleEndian.AppendUint16(b, 0)
}

func (z *zipArchive) reader(i int) (io.ReaderAt, error) {
	z.mu.Lock()
	r := z.readers[i]
	z.mu.Unlock()
	if r != nil {
		return r, nil
	}
	r, err := z.ents[i].open()
	if err != nil {
		return nil, err
	}
	z.mu.Lock()
	z.readers[i] = r
	z.mu.Unlock()
	return r, nil
}

// crcOf — CRC файла: из памяти или (докачка с середины) прочитав файл целиком.
func (z *zipArchive) crcOf(i int) (uint32, error) {
	e := z.ents[i]
	if v, ok := z.crcs.get(e.key); ok {
		return v, nil
	}
	r, err := z.reader(i)
	if err != nil {
		return 0, err
	}
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, io.NewSectionReader(r, 0, e.size)); err != nil {
		return 0, err
	}
	z.crcs.put(e.key, h.Sum32())
	return h.Sum32(), nil
}

func (z *zipArchive) centralDir() ([]byte, error) {
	z.cdOnce.Lock()
	defer z.cdOnce.Unlock()
	if z.cd != nil {
		return z.cd, nil
	}
	crcs := make([]uint32, len(z.ents))
	for i := range z.ents {
		c, err := z.crcOf(i)
		if err != nil {
			return nil, err
		}
		crcs[i] = c
	}
	z.cd = z.buildCD(crcs)
	if int64(len(z.cd)) != z.total-z.cdOff {
		return nil, errors.New("zip: размер каталога не сошёлся")
	}
	return z.cd, nil
}

func (z *zipArchive) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= z.total {
			return n, io.EOF
		}
		if off >= z.cdOff {
			cd, err := z.centralDir()
			if err != nil {
				return n, err
			}
			c := copy(p[n:], cd[off-z.cdOff:])
			n += c
			off += int64(c)
			continue
		}
		// какой файл
		lo, hi := 0, len(z.ents)-1
		for lo < hi {
			m := (lo + hi + 1) / 2
			if z.ents[m].hdr <= off {
				lo = m
			} else {
				hi = m - 1
			}
		}
		i, e := lo, z.ents[lo]
		switch {
		case off < e.data:
			c := copy(p[n:], z.local(e)[off-e.hdr:])
			n += c
			off += int64(c)
		case off < e.desc:
			r, err := z.reader(i)
			if err != nil {
				return n, err
			}
			want := len(p) - n
			if left := e.desc - off; int64(want) > left {
				want = int(left)
			}
			in := off - e.data
			c, err := r.ReadAt(p[n:n+want], in)
			if c > 0 {
				z.track(i, in, p[n:n+c])
			}
			n += c
			off += int64(c)
			if err != nil && !(err == io.EOF && c == want) {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return n, err
			}
		default:
			crc, err := z.crcOf(i)
			if err != nil {
				return n, err
			}
			c := copy(p[n:], z.descriptor(e, crc)[off-e.desc:])
			n += c
			off += int64(c)
		}
	}
	return n, nil
}

// track — CRC по ходу чтения подряд; в конце файла сумма запоминается.
func (z *zipArchive) track(i int, in int64, b []byte) {
	e := z.ents[i]
	if _, ok := z.crcs.get(e.key); ok {
		return
	}
	z.mu.Lock()
	r := z.run[i]
	if r == nil && in == 0 {
		r = &zipRun{}
		z.run[i] = r
	}
	if r == nil || r.pos != in {
		z.mu.Unlock()
		return
	}
	r.crc = crc32.Update(r.crc, crc32.IEEETable, b)
	r.pos += int64(len(b))
	done := r.pos == e.size
	crc := r.crc
	if done {
		delete(z.run, i)
	}
	z.mu.Unlock()
	if done {
		z.crcs.put(e.key, crc)
	}
}

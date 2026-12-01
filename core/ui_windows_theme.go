//go:build windows

package main

// Темы окна Windows: ночная «Орбита» (по умолчанию) и дневная (слоновая кость, тёмно-синий, золото).
// Кнопка ☀/☾ — на главном экране рядом с «О программе». Тема хранится в настройках (Settings.Theme).
//
// Edward Version: сверху главного экрана — маршрут Телефон → Сервер (Москва) → Старый (Казахстан) → Интернет.

import (
	"image"
	"math"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

type palette struct {
	bg, bgGrad, deep, royal, sky, light, gold, goldLight, steel, darkGray, card, cardHover, line,
	navy, navyHover, text, pillLine, skyCenter, skyEdge, onSky, onSkySub, onSkyWarn, onSkyOk rgb
}

var paletteDark = palette{
	bg: rgb{0x0A, 0x0F, 0x1F}, bgGrad: rgb{0x10, 0x25, 0x42}, deep: rgb{0x0B, 0x2D, 0x6B}, royal: rgb{0x1E, 0x63, 0xD3},
	sky: rgb{0x4D, 0xA8, 0xFF}, light: rgb{0xB7, 0xE0, 0xFF}, gold: rgb{0xD4, 0xAF, 0x37}, goldLight: rgb{0xF7, 0xE7, 0xB8},
	steel: rgb{0x7B, 0x8C, 0xA7}, darkGray: rgb{0x2A, 0x2F, 0x45}, card: rgb{0x11, 0x1A, 0x33}, cardHover: rgb{0x18, 0x26, 0x4A},
	line: rgb{0x22, 0x2E, 0x52}, navy: rgb{0x0A, 0x0F, 0x1F}, navyHover: rgb{0x16, 0x21, 0x3D}, text: rgb{0xEE, 0xF3, 0xFB},
	pillLine: rgb{0xD4, 0xAF, 0x37}, skyCenter: rgb{0x0D, 0x1F, 0x45}, skyEdge: rgb{0x03, 0x06, 0x0F},
	onSky: rgb{0xFF, 0xFF, 0xFF}, onSkySub: rgb{0xB7, 0xE0, 0xFF}, onSkyWarn: rgb{0xF7, 0xE7, 0xB8}, onSkyOk: rgb{0xF7, 0xE7, 0xB8},
}

var paletteLight = palette{
	bg: rgb{0xFB, 0xF7, 0xEE}, bgGrad: rgb{0xEF, 0xE6, 0xD2}, deep: rgb{0x1E, 0x3F, 0x7A}, royal: rgb{0x1E, 0x63, 0xD3},
	sky: rgb{0x1E, 0x63, 0xD3}, light: rgb{0x4A, 0x5A, 0x7A}, gold: rgb{0xC9, 0xA0, 0x32}, goldLight: rgb{0x8A, 0x6A, 0x1A},
	steel: rgb{0x6B, 0x76, 0x90}, darkGray: rgb{0xE9, 0xE2, 0xD0}, card: rgb{0xFF, 0xFF, 0xFF}, cardHover: rgb{0xF1, 0xE8, 0xD2},
	line: rgb{0xE6, 0xDC, 0xC4}, navy: rgb{0xF4, 0xEE, 0xE0}, navyHover: rgb{0xE9, 0xE0, 0xC9}, text: rgb{0x13, 0x25, 0x4A},
	pillLine: rgb{0xE2, 0xD6, 0xB8}, skyCenter: rgb{0xFB, 0xF7, 0xEE}, skyEdge: rgb{0xEF, 0xE6, 0xD2},
	onSky: rgb{0x13, 0x25, 0x4A}, onSkySub: rgb{0x4A, 0x5A, 0x7A}, onSkyWarn: rgb{0x9A, 0x5A, 0x10}, onSkyOk: rgb{0x13, 0x25, 0x4A},
}

var themeLight bool

func applyPalette(light bool) {
	p := paletteDark
	if light {
		p = paletteLight
	}
	themeLight = light
	cBg, cBgGrad, cDeep, cRoyal, cSky, cLight, cGold, cGoldLight = p.bg, p.bgGrad, p.deep, p.royal, p.sky, p.light, p.gold, p.goldLight
	cSteel, cMuted, cDarkGray, cCard, cCardHover, cLine = p.steel, p.steel, p.darkGray, p.card, p.cardHover, p.line
	cNavy, cNavyHover, cText, cPillLine, cSkyCenter, cSkyEdge = p.navy, p.navyHover, p.text, p.pillLine, p.skyCenter, p.skyEdge
	cOnSky, cOnSkySub, cOnSkyWarn, cOnSkyOk = p.onSky, p.onSkySub, p.onSkyWarn, p.onSkyOk
}

// syncTheme — тема окна как в настройках; true — сменилась (картинки нужно перерисовать).
func (u *nativeUI) syncTheme() bool {
	light := u.a.settings().Theme == "light"
	if light == themeLight && u.themeInit {
		return false
	}
	u.themeInit = true
	applyPalette(light)
	u.skyImg, u.sceneImg = nil, nil
	u.logoBmp = map[string]*walk.Bitmap{}
	return true
}

func (u *nativeUI) toggleTheme() {
	st := u.a.settings()
	if st.Theme == "light" {
		st.Theme = ""
	} else {
		st.Theme = "light"
	}
	if err := u.a.applySettings(st); err != nil {
		return
	}
	u.syncTheme()
	u.home.Invalidate()
	u.title.Invalidate()
	u.setPane.Invalidate()
}

// themeRect — круглая кнопка ☀/☾ слева от «О программе».
func (u *nativeUI) themeRect() walk.Rectangle {
	s := u.dpiScale()
	d := int(32 * s)
	// «О программе» прижато вправо и занимает около 92 точек — кнопка сразу слева от надписи
	return walk.Rectangle{X: u.rAbout.X + u.rAbout.Width - int(92*s) - d - int(8*s), Y: u.rAbout.Y + (u.rAbout.Height-d)/2, Width: d, Height: d}
}

func (u *nativeUI) drawThemeButton(img *image.RGBA) {
	r := u.themeRect()
	if themeLight {
		circleShape(img, r, rgb{0xFF, 0xFF, 0xFF}, rgb{0xE2, 0xD6, 0xB8})
	} else {
		circleShape(img, r, rgb{0x13, 0x26, 0x4A}, cSky)
	}
}

func (u *nativeUI) drawThemeGlyph(hdc win.HDC, s float64) {
	g, col := "☀", cGoldLight
	if themeLight {
		g, col = "☾", cText
	}
	u.txt.draw(hdc, g, u.txt.font("Segoe UI Symbol", int(16*s), false), col, u.themeRect(), dtCenter|dtVCenter|dtSingle)
}

// skyDay — дневной фон: слоновая кость и песочные волны внизу.
func skyDay(img *image.RGBA) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	wave := func(x, top, amp1, amp2 float64) float64 {
		t := x / w
		return top + amp1*math.Sin(t*math.Pi*2+0.6) + amp2*math.Sin(t*math.Pi*4+1.7)
	}
	c1, c2 := rgb{0xE6, 0xD9, 0xBB}, rgb{0xDC, 0xCC, 0xA6}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		base := lerp(cSkyCenter, cSkyEdge, float64(y)/h)
		for x := b.Min.X; x < b.Max.X; x++ {
			col := base
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if a := clamp01(fy - wave(fx, h*0.78, h*0.03, h*0.012) + 0.5); a > 0 {
				col = lerp(col, c1, a)
			}
			if a := clamp01(fy - wave(fx+w*0.3, h*0.88, h*0.025, h*0.01) + 0.5); a > 0 {
				col = lerp(col, c2, a)
			}
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = col.r, col.g, col.b, 255
		}
	}
}

// dayButton — дневная кнопка: тень, золотое кольцо, белый ободок, тёмно-синий круг.
func dayButton(img *image.RGBA, r walk.Rectangle, vivid, busy bool) {
	cx := float64(r.X) + float64(r.Width)/2
	cy := float64(r.Y) + float64(r.Height)/2
	R := float64(r.Width) * 0.40
	ring := R + float64(r.Width)*0.055
	b := img.Bounds()
	gold := rgb{0xD4, 0xAF, 0x37}
	if !vivid {
		gold = rgb{0xB9, 0xB2, 0xA0}
	}
	top, bot := rgb{0x2A, 0x55, 0xA0}, rgb{0x0B, 0x20, 0x49}
	if !vivid {
		top, bot = rgb{0x8E, 0x9A, 0xB2}, rgb{0x4A, 0x58, 0x74}
	}
	if busy {
		top = lerp(top, rgb{0x4D, 0xA8, 0xFF}, 0.3)
	}
	ext := ring + float64(r.Width)*0.12
	for y := int(cy - ext); y <= int(cy+ext+R*0.3); y++ { // тень уходит ниже кнопки
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := int(cx - ext); x <= int(cx+ext); x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			fx, fy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(fx, fy)
			// мягкая тень снизу
			if d > ring {
				sd := math.Hypot(fx, fy-R*0.18)
				fillPx(img, x, y, rgb{0x0B, 0x20, 0x49}, 0.2*math.Pow(1-clamp01((sd-ring*0.85)/(R*0.45)), 2))
			}
			fillPx(img, x, y, gold, clamp01(ring+1.5-d+0.5))
			fillPx(img, x, y, rgb{0xFF, 0xFF, 0xFF}, clamp01(ring-d+0.5))
			if cov := clamp01(R - d + 0.5); cov > 0 {
				t := clamp01((fy/R+1)/2*0.8 + (fx/R+1)/2*0.2)
				fillPx(img, x, y, lerp(top, bot, t), cov)
			}
		}
	}
}

// orbitRing — кольцо орбиты вокруг планеты (наклон −18°); front — передняя половина (поверх планеты).
func orbitRing(img *image.RGBA, r walk.Rectangle, vivid, front bool, s float64) {
	cx := float64(r.X) + float64(r.Width)/2
	cy := float64(r.Y) + float64(r.Height)/2
	R := float64(r.Width)/2 - 16*s
	a, bb := R*1.55, R*0.5
	ang := -18 * math.Pi / 180
	ca, sa := math.Cos(ang), math.Sin(ang)
	col, wdt := rgb{0x00, 0xE5, 0xFF}, 1.8*s
	alpha := 0.8
	if !vivid {
		col, alpha = rgb{0x7B, 0x8C, 0xA7}, 0.55
	}
	b := img.Bounds()
	if !front { // пунктирная золотая орбита — позади всего
		dc := rgb{0xD4, 0xAF, 0x37}
		da := 0.5
		if !vivid {
			dc, da = rgb{0x7B, 0x8C, 0xA7}, 0.35
		}
		rr := R * 1.38
		for i := 0; i < 64; i += 2 {
			a0 := float64(i)/64*2*math.Pi - math.Pi
			drawRingA(img, cx, cy, rr, 1.2*s, a0, a0+2*math.Pi/64, dc, da)
		}
	}
	for y := int(cy - a - 4); y <= int(cy+a+4); y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := int(cx - a - 4); x <= int(cx+a+4); x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			px, py := float64(x)+0.5-cx, float64(y)+0.5-cy
			ex, ey := px*ca+py*sa, -px*sa+py*ca // в осях эллипса
			if (ey > 0) != front {
				continue
			}
			F := ex*ex/(a*a) + ey*ey/(bb*bb) - 1
			gx, gy := 2*ex/(a*a), 2*ey/(bb*bb)
			d := math.Abs(F) / math.Max(1e-9, math.Hypot(gx, gy))
			if cov := clamp01(wdt/2 + 0.5 - d); cov > 0 {
				fillPx(img, x, y, col, cov*alpha)
			}
		}
	}
	if front { // спутники на концах кольца
		for _, sat := range []struct {
			ex  float64
			col rgb
		}{{-a, rgb{0x00, 0xE5, 0xFF}}, {a, rgb{0xD4, 0xAF, 0x37}}} {
			c := sat.col
			if !vivid {
				c = rgb{0x7B, 0x8C, 0xA7}
			}
			sx, sy := cx+sat.ex*ca, cy+sat.ex*sa
			drawRingA(img, sx, sy, 0, 9*s, 0, 0, c, 0.25)
			drawRingA(img, sx, sy, 0, 4.5*s, 0, 0, c, 1)
		}
	}
}

// drawRingA — как drawRing, но с прозрачностью.
func drawRingA(img *image.RGBA, cx, cy, r, w, a0, a1 float64, col rgb, alpha float64) {
	ext := r + w
	b := img.Bounds()
	for y := int(cy - ext - 1); y <= int(cy+ext+1); y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := int(cx - ext - 1); x <= int(cx+ext+1); x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(dx, dy)
			var cov float64
			if r == 0 {
				cov = clamp01(w + 0.5 - d)
			} else {
				cov = clamp01(w/2 + 0.5 - math.Abs(d-r))
				ang := math.Atan2(dy, dx)
				if !((ang >= a0 && ang <= a1) || (ang+2*math.Pi >= a0 && ang+2*math.Pi <= a1)) {
					continue
				}
			}
			fillPx(img, x, y, col, cov*alpha)
		}
	}
}

// lineAA — сглаженная линия толщиной w.
func lineAA(img *image.RGBA, x1, y1, x2, y2, w float64, col rgb) {
	b := img.Bounds()
	minX, maxX := math.Min(x1, x2)-w-1, math.Max(x1, x2)+w+1
	minY, maxY := math.Min(y1, y2)-w-1, math.Max(y1, y2)+w+1
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	for y := int(minY); y <= int(maxY); y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := int(minX); x <= int(maxX); x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			t := 0.0
			if l2 > 0 {
				t = clamp01(((px-x1)*dx + (py-y1)*dy) / l2)
			}
			d := math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
			fillPx(img, x, y, col, clamp01(w/2+0.5-d))
		}
	}
}

// ---------------------------------------------------------------------------
// Маршрут Edward Version.

type routeView struct {
	on, server, exit    bool
	left, center, right string
}

func (u *nativeUI) routeInfo() (routeView, bool) {
	if edition != "edward" {
		return routeView{}, false
	}
	u.a.mu.Lock()
	m := u.a.routeState()
	u.a.mu.Unlock()
	rv := routeView{on: m["on"] == true}
	moscow := m["moscow"] == true
	srv, _ := m["server"].(string)
	cc, _ := m["exit_cc"].(string)
	rtt, _ := m["rtt"].(int64)
	rv.server = rv.on && moscow && srv == "ready"
	rv.exit = rv.server && cc == "KZ"
	switch {
	case !rv.on:
		rv.center = "обход выключен"
	case !moscow:
		rv.center = "маршрут не «Ебаная Чукотка»"
	case srv == "down":
		rv.center = "сервер недоступен"
	case !rv.server:
		rv.center = "подключаюсь к серверу…"
	case cc == "":
		rv.center = "проверяю выход…"
	case rv.exit:
		rv.center = "все узлы на связи"
	default:
		rv.center = "Старый не на связи — выход через сервер"
	}
	if rv.server && rtt > 0 {
		rv.left = itoa(int(rtt)) + " мс"
	}
	if rv.server && cc != "" {
		rv.right = "IP: " + cc
	}
	return rv, true
}

// routeRect — карточка маршрута под шапкой.
func (u *nativeUI) routeRect(w int) walk.Rectangle {
	s := u.dpiScale()
	return walk.Rectangle{X: int(14 * s), Y: int(46 * s), Width: w - int(28*s), Height: int(150 * s)}
}

func routeNodesX(r walk.Rectangle) [4]float64 {
	w := float64(r.Width)
	return [4]float64{float64(r.X) + w*0.13, float64(r.X) + w*0.38, float64(r.X) + w*0.63, float64(r.X) + w*0.88}
}

func (u *nativeUI) drawRoute(img *image.RGBA, r walk.Rectangle, rv routeView) {
	s := u.dpiScale()
	cardFill, cardLine := rgb{0x11, 0x1A, 0x33}, cLine
	fill, req, off := rgb{0x0F, 0x1B, 0x36}, rgb{0x00, 0xE5, 0xFF}, rgb{0x4A, 0x55, 0x70}
	if themeLight {
		cardFill, fill, req, off = rgb{0xFF, 0xFF, 0xFF}, rgb{0xFF, 0xFF, 0xFF}, rgb{0x1E, 0x63, 0xD3}, rgb{0xC4, 0xC0, 0xB4}
	}
	gold, ok := rgb{0xD4, 0xAF, 0x37}, rgb{0x3D, 0xDC, 0x84}
	roundRect(img, r, 18*s, cardFill, cardLine)
	x := routeNodesX(r)
	iy := float64(r.Y) + 46*s
	sOk, eOk := rv.server, rv.exit
	arrows := func(x1, x2 float64, good bool) {
		c1, c2 := req, gold
		if !good {
			c1, c2 = off, off
		}
		dash := func(xa, xb, y float64, c rgb) {
			if good {
				lineAA(img, xa, y, xb, y, 2*s, c)
				return
			}
			for p := xa; p < xb; p += 8 * s {
				lineAA(img, p, y, math.Min(p+4*s, xb), y, 2*s, c)
			}
		}
		dash(x1, x2-6*s, iy-7*s, c1)
		for k := 0.0; k < 4*s; k += 0.5 { // наконечник вправо
			lineAA(img, x2-7*s+k, iy-7*s-(4*s-k), x2-7*s+k, iy-7*s+(4*s-k), 1, c1)
		}
		dash(x1+6*s, x2, iy+7*s, c2)
		for k := 0.0; k < 4*s; k += 0.5 { // наконечник влево
			lineAA(img, x1+7*s-k, iy+7*s-(4*s-k), x1+7*s-k, iy+7*s+(4*s-k), 1, c2)
		}
	}
	arrows(x[0]+27*s, x[1]-26*s, sOk)
	arrows(x[1]+26*s, x[2]-20*s, eOk)
	arrows(x[2]+20*s, x[3]-26*s, eOk)
	// Чукотка: айсберг под северным сиянием (вместо телефона — Edward Version бывает и на компьютере)
	chukotkaIcon(img, x[0], iy, rv.on, s)
	// сервер
	sc, led := cText, ok
	if !sOk {
		sc, led = off, off
	}
	for i := 0; i < 3; i++ {
		top := iy - 29*s + float64(i)*20*s
		rr := walk.Rectangle{X: int(x[1] - 23*s), Y: int(top), Width: int(46 * s), Height: int(17 * s)}
		roundRect(img, rr, 4*s, fill, sc)
		cyy := top + 8.5*s
		drawRingA(img, x[1]-14*s, cyy, 0, 2.5*s, 0, 0, led, 1)
		lineAA(img, x[1]-4*s, cyy, x[1]+15*s, cyy, 1.5*s, sc)
	}
	// роутер Старого — Tele2 5G
	body := rgb{0xF4, 0xF4, 0xF2}
	if !eOk {
		body = rgb{0x3A, 0x42, 0x58}
		if themeLight {
			body = rgb{0xE4, 0xE0, 0xD6}
		}
	}
	rt := walk.Rectangle{X: int(x[2] - 17*s), Y: int(iy - 32*s), Width: int(34 * s), Height: int(64 * s)}
	roundRect(img, rt, 9*s, body, rgb{0xC8, 0xCC, 0xD4})
	drawRingA(img, x[2], iy-3*s, 6*s, 1*s, -math.Pi, math.Pi, rgb{0xBB, 0xBB, 0xBB}, 1)
	lc := rgb{0x19, 0xD3, 0xE6}
	if !eOk {
		lc = rgb{0x9A, 0xA3, 0xB5}
	}
	for i := 0; i < 3; i++ {
		drawRingA(img, x[2], iy+12*s+float64(i)*7*s, 0, 2*s, 0, 0, lc, 1)
	}
	// интернет
	gc := cText
	if !sOk {
		gc = off
	}
	R := 24 * s
	drawRingA(img, x[3], iy, 0, R, 0, 0, fill, 1)
	drawRingA(img, x[3], iy, R, 1.8*s, -math.Pi, math.Pi, gc, 1)
	lineAA(img, x[3]-R, iy, x[3]+R, iy, 1.3*s, gc)
	for t := -math.Pi; t < math.Pi; t += 0.02 { // меридиан-эллипс
		lineAA(img, x[3]+10*s*math.Cos(t), iy+R*math.Sin(t), x[3]+10*s*math.Cos(t+0.02), iy+R*math.Sin(t+0.02), 1.3*s, gc)
	}
	lineAA(img, x[3]-20*s, iy-12*s, x[3]+20*s, iy-12*s, 1.1*s, gc)
	lineAA(img, x[3]-20*s, iy+12*s, x[3]+20*s, iy+12*s, 1.1*s, gc)
}

func (u *nativeUI) drawRouteText(hdc win.HDC, r walk.Rectangle, rv routeView) {
	s := u.dpiScale()
	x := routeNodesX(r)
	fB := u.txt.font("Segoe UI Semibold", int(12.5*s), false)
	fS := u.txt.font("Segoe UI", int(10.5*s), false)
	gold := rgb{0xF7, 0xE7, 0xB8}
	if themeLight {
		gold = rgb{0x9A, 0x74, 0x20}
	}
	names := [4][2]string{{"Вы", "Чукотка"}, {"Сервер", "Москва"}, {"Старый", "Казахстан"}, {"Интернет", "сайты"}}
	for i, n := range names {
		col := cText
		if i == 2 {
			col = gold
		}
		box := walk.Rectangle{X: int(x[i] - 50*s), Y: r.Y + int(86*s), Width: int(100 * s), Height: int(18 * s)}
		u.txt.draw(hdc, n[0], fB, col, box, dtCenter|dtSingle)
		box.Y += int(16 * s)
		u.txt.draw(hdc, n[1], fS, cSteel, box, dtCenter|dtSingle)
	}
	// «TELE2» и «5G» на роутере
	u.txt.draw(hdc, "TELE2", u.txt.font("Segoe UI Semibold", int(6.5*s), false), rgb{0x55, 0x55, 0x55},
		walk.Rectangle{X: int(x[2] - 17*s), Y: r.Y + int(16*s), Width: int(34 * s), Height: int(10 * s)}, dtCenter|dtSingle)
	u.txt.draw(hdc, "5G", u.txt.font("Segoe UI", int(5.5*s), false), rgb{0x99, 0x99, 0x99},
		walk.Rectangle{X: int(x[2] - 8*s), Y: r.Y + int(38*s), Width: int(16 * s), Height: int(9 * s)}, dtCenter|dtSingle)
	fb := u.txt.font("Segoe UI", int(11.5*s), false)
	by := walk.Rectangle{X: r.X + int(14*s), Y: r.Y + r.Height - int(24*s), Width: r.Width - int(28*s), Height: int(16 * s)}
	u.txt.draw(hdc, rv.left, fb, cSteel, by, dtLeft|dtSingle)
	u.txt.draw(hdc, rv.center, fb, cSteel, by, dtCenter|dtSingle)
	u.txt.draw(hdc, rv.right, fb, cSteel, by, dtRight|dtSingle)
}

// chukotkaIcon — айсберг под северным сиянием; координаты рисунка 50×64 с центром (45;46).
func chukotkaIcon(img *image.RGBA, cx, cy float64, ok bool, s float64) {
	P := func(x, y float64) (float64, float64) { return cx + (x-45)*s, cy + (y-46)*s }
	gray := rgb{0x5A, 0x65, 0x80} // как остальные узлы не на связи
	if themeLight {
		gray = rgb{0xC4, 0xC0, 0xB4}
	}
	pick := func(c rgb) rgb {
		if ok {
			return c
		}
		return gray
	}
	quad := func(pts [][2]float64, w float64, colAt func(t float64) rgb) { // цепочка квадратичных кривых
		for i := 0; i+2 < len(pts); i += 2 {
			x0, y0 := P(pts[i][0], pts[i][1])
			qx, qy := P(pts[i+1][0], pts[i+1][1])
			x1, y1 := P(pts[i+2][0], pts[i+2][1])
			px, py := x0, y0
			for k := 1; k <= 16; k++ {
				t := float64(k) / 16
				nx := (1-t)*(1-t)*x0 + 2*(1-t)*t*qx + t*t*x1
				ny := (1-t)*(1-t)*y0 + 2*(1-t)*t*qy + t*t*y1
				lineAA(img, px, py, nx, ny, w*s, colAt((float64(i)+t*2)/float64(len(pts)-1)))
				px, py = nx, ny
			}
		}
	}
	// северное сияние
	quad([][2]float64{{21, 31}, {30, 19}, {40, 27}, {50, 35}, {60, 22}, {70, 9}, {70, 25}}, 4, func(t float64) rgb {
		return pick(lerp(rgb{0x3D, 0xFF, 0xB0}, rgb{0x00, 0xE5, 0xFF}, t))
	})
	quad([][2]float64{{23, 38}, {33, 28}, {43, 34}, {53, 40}, {69, 31}}, 2, func(float64) rgb {
		return pick(rgb{0x5C, 0xB8, 0xA8})
	})
	// айсберг
	ice := [][2]float64{{25, 64}, {32, 47}, {37, 52}, {45, 36}, {53, 49}, {58, 44}, {66, 64}}
	pts := make([][2]float64, len(ice))
	for i, p := range ice {
		pts[i][0], pts[i][1] = P(p[0], p[1])
	}
	polyFill(img, pts, func(y float64) rgb {
		t := clamp01((y - (cy - 10*s)) / (28 * s))
		return pick(lerp(rgb{0xFF, 0xFF, 0xFF}, rgb{0xCF, 0xEA, 0xFF}, t))
	})
	face := [][2]float64{{45, 36}, {53, 49}, {49, 64}, {44, 64}}
	fp := make([][2]float64, len(face))
	for i, p := range face {
		fp[i][0], fp[i][1] = P(p[0], p[1])
	}
	polyFill(img, fp, func(float64) rgb { return pick(rgb{0xBF, 0xE3, 0xFF}) })
	edge := rgb{0x9F, 0xD3, 0xFF}
	if themeLight {
		edge = rgb{0x6F, 0xA8, 0xD8}
	}
	for i := range pts {
		j := (i + 1) % len(pts)
		lineAA(img, pts[i][0], pts[i][1], pts[j][0], pts[j][1], 1.2*s, pick(edge))
	}
	// вода
	quad([][2]float64{{21, 66}, {26, 63}, {31, 66}, {36, 69}, {41, 66}, {46, 63}, {51, 66}, {56, 69}, {61, 66}, {66, 63}, {70, 66}}, 2,
		func(float64) rgb { return pick(rgb{0x4D, 0xA8, 0xFF}) })
	quad([][2]float64{{25, 71}, {30, 68}, {35, 71}, {40, 74}, {45, 71}, {50, 68}, {55, 71}, {60, 74}, {66, 71}}, 1.5,
		func(float64) rgb { return pick(rgb{0x4D, 0x90, 0xD8}) })
}

// polyFill — сглаженная заливка многоугольника (цвет может зависеть от высоты).
func polyFill(img *image.RGBA, pts [][2]float64, colAt func(y float64) rgb) {
	minX, minY, maxX, maxY := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
	for _, p := range pts {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
	}
	b := img.Bounds()
	for y := int(minY) - 1; y <= int(maxY)+1; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := int(minX) - 1; x <= int(maxX)+1; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			in := false
			dmin := math.MaxFloat64
			for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
				xi, yi, xj, yj := pts[i][0], pts[i][1], pts[j][0], pts[j][1]
				if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
					in = !in
				}
				dx, dy := xj-xi, yj-yi
				t := clamp01(((px-xi)*dx + (py-yi)*dy) / math.Max(1e-9, dx*dx+dy*dy))
				dmin = math.Min(dmin, math.Hypot(px-(xi+t*dx), py-(yi+t*dy)))
			}
			cov := 0.5 - dmin
			if in {
				cov = 0.5 + dmin
			}
			if c := clamp01(cov); c > 0 {
				fillPx(img, x, y, colAt(py), c)
			}
		}
	}
}

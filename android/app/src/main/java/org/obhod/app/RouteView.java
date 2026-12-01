package org.obhod.app;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.DashPathEffect;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.view.View;

/**
 * Маршрут Edward Version (только в ней): Вы (Чукотка) → Сервер (Москва) → Старый (Казахстан) → Интернет.
 * Первый значок — Чукотка (айсберг под северным сиянием): Edward Version бывает и на телефоне, и на компьютере.
 * Верхние стрелки — запрос, нижние — ответ. Узел, который сейчас не на связи, серый,
 * а стрелки к нему пунктирные: сразу видно, где обрыв.
 */
final class RouteView extends View {
    private final float d;
    private final boolean dark;
    private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final int cText, cMuted, cLine, cCard, cGold, cReq, cOk, cOff;
    private boolean on, server, exit;
    private String bottomL = "", bottomC = "", bottomR = "";

    RouteView(Context c) {
        super(c);
        d = c.getResources().getDisplayMetrics().density;
        dark = BaseActivity.dark(c);
        cText = c.getColor(R.color.text);
        cMuted = c.getColor(R.color.muted);
        cLine = c.getColor(R.color.line);
        cCard = dark ? 0xB3111A33 : 0xD9FFFFFF;
        cGold = 0xFFD4AF37;
        cReq = dark ? 0xFF00E5FF : 0xFF1E63D3;
        cOk = c.getColor(R.color.ok);
        cOff = dark ? 0xFF4A5570 : 0xFFC4C0B4;
    }

    /** on — обход включён; server — сервер на связи; exit — сайты видят IP Старого (Казахстан). */
    void set(boolean on, boolean server, boolean exit, String left, String center, String right) {
        if (this.on == on && this.server == server && this.exit == exit && left.equals(bottomL)
                && center.equals(bottomC) && right.equals(bottomR)) return;
        this.on = on;
        this.server = server;
        this.exit = exit;
        bottomL = left;
        bottomC = center;
        bottomR = right;
        invalidate();
    }

    @Override
    protected void onMeasure(int w, int h) {
        setMeasuredDimension(MeasureSpec.getSize(w), Math.round(140 * d));
    }

    @Override
    protected void onDraw(Canvas c) {
        float w = getWidth(), h = getHeight();
        RectF card = new RectF(d, d, w - d, h - d);
        p.setStyle(Paint.Style.FILL);
        p.setColor(cCard);
        c.drawRoundRect(card, 18 * d, 18 * d, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(d);
        p.setColor(cLine);
        c.drawRoundRect(card, 18 * d, 18 * d, p);

        boolean sOk = on && server, eOk = sOk && exit, nOk = sOk;
        float[] x = {w * 0.13f, w * 0.38f, w * 0.63f, w * 0.88f};
        float iy = 46 * d; // центр значков
        arrows(c, x[0] + 27 * d, x[1] - 26 * d, iy, sOk);
        arrows(c, x[1] + 26 * d, x[2] - 20 * d, iy, eOk);
        arrows(c, x[2] + 20 * d, x[3] - 26 * d, iy, eOk);
        chukotka(c, x[0], iy, on);
        server(c, x[1], iy, sOk);
        router(c, x[2], iy, eOk);
        globe(c, x[3], iy, nOk);

        p.setStyle(Paint.Style.FILL);
        p.setTextAlign(Paint.Align.CENTER);
        label(c, x[0], "Вы", "Чукотка", false);
        label(c, x[1], "Сервер", "Москва", false);
        label(c, x[2], "Старый", "Казахстан", true);
        label(c, x[3], "Интернет", "сайты", false);

        p.setTypeface(Typeface.DEFAULT);
        p.setTextSize(11.5f * d);
        p.setColor(cMuted);
        float by = h - 12 * d;
        p.setTextAlign(Paint.Align.LEFT);
        c.drawText(bottomL, 14 * d, by, p);
        p.setTextAlign(Paint.Align.CENTER);
        c.drawText(bottomC, w / 2, by, p);
        p.setTextAlign(Paint.Align.RIGHT);
        c.drawText(bottomR, w - 14 * d, by, p);
    }

    private void label(Canvas c, float x, String a, String b, boolean gold) {
        p.setTypeface(Typeface.DEFAULT_BOLD);
        p.setTextSize(12.5f * d);
        p.setColor(gold ? (dark ? 0xFFF7E7B8 : 0xFF9A7420) : cText);
        c.drawText(a, x, 98 * d, p);
        p.setTypeface(Typeface.DEFAULT);
        p.setTextSize(10.5f * d);
        p.setColor(cMuted);
        c.drawText(b, x, 112 * d, p);
    }

    /** Две стрелки: вправо (запрос) и влево (ответ). */
    private void arrows(Canvas c, float x1, float x2, float y, boolean ok) {
        if (x2 - x1 < 12 * d) return;
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(2 * d);
        p.setPathEffect(ok ? null : new DashPathEffect(new float[]{4 * d, 4 * d}, 0));
        p.setColor(ok ? cReq : cOff);
        c.drawLine(x1, y - 7 * d, x2 - 6 * d, y - 7 * d, p);
        p.setColor(ok ? cGold : cOff);
        c.drawLine(x1 + 6 * d, y + 7 * d, x2, y + 7 * d, p);
        p.setPathEffect(null);
        p.setStyle(Paint.Style.FILL);
        Path a = new Path();
        a.moveTo(x2, y - 7 * d);
        a.lineTo(x2 - 7 * d, y - 11 * d);
        a.lineTo(x2 - 7 * d, y - 3 * d);
        a.close();
        p.setColor(ok ? cReq : cOff);
        c.drawPath(a, p);
        a.reset();
        a.moveTo(x1, y + 7 * d);
        a.lineTo(x1 + 7 * d, y + 3 * d);
        a.lineTo(x1 + 7 * d, y + 11 * d);
        a.close();
        p.setColor(ok ? cGold : cOff);
        c.drawPath(a, p);
    }

    private int fill() {
        return dark ? 0xFF0F1B36 : 0xFFFFFFFF;
    }

    /** Чукотка: айсберг под северным сиянием (координаты — из рисунка 50×64, центр 45;46). */
    private void chukotka(Canvas c, float cx, float cy, boolean ok) {
        c.save();
        c.translate(cx - 45 * d, cy - 46 * d);
        c.scale(d, d);
        if (!ok) c.saveLayerAlpha(0, 0, 100, 100, 110);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeCap(Paint.Cap.ROUND);
        p.setStrokeJoin(Paint.Join.ROUND);
        // северное сияние
        Path au = new Path();
        au.moveTo(21, 31);
        au.quadTo(30, 19, 40, 27);
        au.quadTo(50, 35, 60, 22);
        au.quadTo(70, 9, 70, 25);
        p.setStrokeWidth(4);
        p.setShader(ok ? new android.graphics.LinearGradient(21, 0, 70, 0, 0xBF3DFFB0, 0xBF00E5FF, android.graphics.Shader.TileMode.CLAMP) : null);
        if (!ok) p.setColor(0xFF8A94A8);
        c.drawPath(au, p);
        p.setShader(null);
        Path au2 = new Path();
        au2.moveTo(23, 38);
        au2.quadTo(33, 28, 43, 34);
        au2.quadTo(53, 40, 69, 31);
        p.setStrokeWidth(2);
        p.setColor(ok ? 0x737CFFD4 : 0x808A94A8);
        c.drawPath(au2, p);
        // айсберг
        Path ice = new Path();
        ice.moveTo(25, 64);
        ice.lineTo(32, 47);
        ice.lineTo(37, 52);
        ice.lineTo(45, 36);
        ice.lineTo(53, 49);
        ice.lineTo(58, 44);
        ice.lineTo(66, 64);
        ice.close();
        p.setStyle(Paint.Style.FILL);
        p.setShader(ok ? new android.graphics.LinearGradient(0, 36, 0, 64, 0xFFFFFFFF, 0xFFCFEAFF, android.graphics.Shader.TileMode.CLAMP) : null);
        if (!ok) p.setColor(0xFFB8BEC8);
        c.drawPath(ice, p);
        p.setShader(null);
        Path f1 = new Path();
        f1.moveTo(45, 36);
        f1.lineTo(53, 49);
        f1.lineTo(49, 64);
        f1.lineTo(44, 64);
        f1.close();
        p.setColor(ok ? 0xFFBFE3FF : 0xFFA4AAB4);
        c.drawPath(f1, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(1.2f);
        p.setColor(ok ? (dark ? 0xFF9FD3FF : 0xFF6FA8D8) : 0xFF8A94A8);
        c.drawPath(ice, p);
        // вода
        Path w = new Path();
        w.moveTo(21, 66);
        w.quadTo(26, 63, 31, 66);
        w.quadTo(36, 69, 41, 66);
        w.quadTo(46, 63, 51, 66);
        w.quadTo(56, 69, 61, 66);
        w.quadTo(66, 63, 70, 66);
        p.setStrokeWidth(2);
        p.setColor(ok ? 0xFF4DA8FF : 0xFF8A94A8);
        c.drawPath(w, p);
        Path w2 = new Path();
        w2.moveTo(25, 71);
        w2.quadTo(30, 68, 35, 71);
        w2.quadTo(40, 74, 45, 71);
        w2.quadTo(50, 68, 55, 71);
        w2.quadTo(60, 74, 66, 71);
        p.setStrokeWidth(1.5f);
        p.setColor(ok ? 0x994DA8FF : 0x808A94A8);
        c.drawPath(w2, p);
        p.setStrokeCap(Paint.Cap.BUTT);
        if (!ok) c.restore();
        c.restore();
    }

    private void server(Canvas c, float x, float y, boolean ok) {
        int col = ok ? cText : cOff;
        for (int i = 0; i < 3; i++) {
            float top = y - 29 * d + i * 20 * d;
            RectF r = new RectF(x - 23 * d, top, x + 23 * d, top + 17 * d);
            p.setStyle(Paint.Style.FILL);
            p.setColor(fill());
            c.drawRoundRect(r, 4 * d, 4 * d, p);
            p.setStyle(Paint.Style.STROKE);
            p.setStrokeWidth(1.8f * d);
            p.setColor(col);
            c.drawRoundRect(r, 4 * d, 4 * d, p);
            c.drawLine(x - 4 * d, r.centerY(), x + 15 * d, r.centerY(), p);
            p.setStyle(Paint.Style.FILL);
            p.setColor(ok ? cOk : cOff);
            c.drawCircle(x - 14 * d, r.centerY(), 2.5f * d, p);
        }
    }

    /** Роутер Старого — Tele2 5G: высокий белый корпус, «5G» в круге и три голубых огонька. */
    private void router(Canvas c, float x, float y, boolean ok) {
        RectF r = new RectF(x - 17 * d, y - 32 * d, x + 17 * d, y + 32 * d);
        p.setStyle(Paint.Style.FILL);
        p.setColor(ok ? 0xFFF4F4F2 : (dark ? 0xFF3A4258 : 0xFFE4E0D6));
        c.drawRoundRect(r, 9 * d, 9 * d, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(1.5f * d);
        p.setColor(dark ? 0xFF9AA3B5 : 0xFFD6D6D2);
        c.drawRoundRect(r, 9 * d, 9 * d, p);
        p.setStyle(Paint.Style.FILL);
        p.setTextAlign(Paint.Align.CENTER);
        p.setTypeface(Typeface.DEFAULT_BOLD);
        p.setTextSize(6.5f * d);
        p.setColor(0xFF555555);
        c.drawText("TELE2", x, y - 18 * d, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(d);
        p.setColor(0xFFBBBBBB);
        c.drawCircle(x, y - 3 * d, 6 * d, p);
        p.setStyle(Paint.Style.FILL);
        p.setTypeface(Typeface.DEFAULT);
        p.setTextSize(5.5f * d);
        p.setColor(0xFF999999);
        c.drawText("5G", x, y - 0.5f * d, p);
        p.setColor(ok ? 0xFF19D3E6 : 0xFF9AA3B5);
        for (int i = 0; i < 3; i++) c.drawCircle(x, y + 12 * d + i * 7 * d, 2 * d, p);
    }

    private void globe(Canvas c, float x, float y, boolean ok) {
        int col = ok ? cText : cOff;
        float r = 24 * d;
        p.setStyle(Paint.Style.FILL);
        p.setColor(fill());
        c.drawCircle(x, y, r, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(1.8f * d);
        p.setColor(col);
        c.drawCircle(x, y, r, p);
        p.setStrokeWidth(1.3f * d);
        c.drawOval(new RectF(x - 10 * d, y - r, x + 10 * d, y + r), p);
        c.drawLine(x - r, y, x + r, y, p);
        Path q = new Path();
        q.moveTo(x - 20 * d, y - 12 * d);
        q.quadTo(x, y - 6 * d, x + 20 * d, y - 12 * d);
        q.moveTo(x - 20 * d, y + 12 * d);
        q.quadTo(x, y + 6 * d, x + 20 * d, y + 12 * d);
        c.drawPath(q, p);
    }
}

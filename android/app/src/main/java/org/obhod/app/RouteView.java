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
 * Маршрут Edward Version (только в ней): Телефон (Чукотка) → Сервер (Москва) → Старый (Казахстан) → Интернет.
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
        arrows(c, x[0] + 20 * d, x[1] - 26 * d, iy, sOk);
        arrows(c, x[1] + 26 * d, x[2] - 20 * d, iy, eOk);
        arrows(c, x[2] + 20 * d, x[3] - 26 * d, iy, eOk);
        phone(c, x[0], iy, on);
        server(c, x[1], iy, sOk);
        router(c, x[2], iy, eOk);
        globe(c, x[3], iy, nOk);

        p.setStyle(Paint.Style.FILL);
        p.setTextAlign(Paint.Align.CENTER);
        label(c, x[0], "Телефон", "Чукотка", false);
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

    private void phone(Canvas c, float x, float y, boolean ok) {
        int col = ok ? cReq : cOff;
        RectF r = new RectF(x - 15 * d, y - 26 * d, x + 15 * d, y + 26 * d);
        p.setStyle(Paint.Style.FILL);
        p.setColor(fill());
        c.drawRoundRect(r, 6 * d, 6 * d, p);
        p.setColor((col & 0x00FFFFFF) | 0x59000000);
        c.drawRoundRect(new RectF(x - 11 * d, y - 19 * d, x + 11 * d, y + 15 * d), 2 * d, 2 * d, p);
        p.setColor(col);
        c.drawCircle(x, y + 20.5f * d, 2.2f * d, p);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(2 * d);
        c.drawRoundRect(r, 6 * d, 6 * d, p);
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

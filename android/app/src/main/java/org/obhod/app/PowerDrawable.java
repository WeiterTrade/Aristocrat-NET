package org.obhod.app;

import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.DashPathEffect;
import android.graphics.Paint;
import android.graphics.PixelFormat;
import android.graphics.RadialGradient;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;

/**
 * Большая кнопка главного экрана.
 * Ночь («Орбита»): планета с кольцом орбиты, двумя спутниками и пунктирной золотой орбитой.
 * День: тёмно-синяя кнопка в белом ободке с золотым кольцом.
 * Выключено — приглушённые цвета; фокус пульта (Android TV) и нажатие — светлая обводка.
 */
final class PowerDrawable extends Drawable {
    private final boolean dark, on;
    private final float d;
    private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
    private boolean focused;

    PowerDrawable(boolean dark, boolean on, float density) {
        this.dark = dark;
        this.on = on;
        this.d = density;
    }

    @Override
    public boolean isStateful() {
        return true;
    }

    @Override
    protected boolean onStateChange(int[] state) {
        boolean f = false;
        for (int s : state)
            if (s == android.R.attr.state_focused || s == android.R.attr.state_pressed) f = true;
        if (f == focused) return false;
        focused = f;
        invalidateSelf();
        return true;
    }

    @Override
    public void draw(Canvas c) {
        Rect b = getBounds();
        float cx = b.exactCenterX(), cy = b.exactCenterY(), size = Math.min(b.width(), b.height());
        if (dark) drawOrbit(c, cx, cy, size);
        else drawDay(c, cx, cy, size);
    }

    private void drawOrbit(Canvas c, float cx, float cy, float size) {
        float r = size * 0.33f;
        // свечение
        if (on) {
            p.setStyle(Paint.Style.FILL);
            // всё рисуется в пределах кнопки — иначе на части телефонов остаются следы прежнего кадра
            float g = size * 0.5f;
            p.setShader(new RadialGradient(cx, cy, g, new int[]{0x704DA8FF, 0x004DA8FF}, null, Shader.TileMode.CLAMP));
            c.drawCircle(cx, cy, g, p);
            p.setShader(null);
        }
        // пунктирная золотая орбита
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(1.2f * d);
        p.setColor(on ? 0x80D4AF37 : 0x407B8CA7);
        p.setPathEffect(new DashPathEffect(new float[]{4 * d, 4 * d}, 0));
        c.drawCircle(cx, cy, size * 0.45f, p);
        p.setPathEffect(null);
        // задняя половина кольца — под планетой
        RectF ring = new RectF(cx - size * 0.46f, cy - size * 0.15f, cx + size * 0.46f, cy + size * 0.15f);
        c.save();
        c.rotate(-18, cx, cy);
        p.setColor(on ? 0x9900E5FF : 0x557B8CA7);
        p.setStrokeWidth(1.6f * d);
        c.drawArc(ring, 180, 180, false, p);
        c.restore();
        // планета
        p.setStyle(Paint.Style.FILL);
        int[] cols = on ? new int[]{0xFF7CC4FF, 0xFF1E63D3, 0xFF0B2D6B} : new int[]{0xFF5A6B8A, 0xFF2A3A5E, 0xFF141B2E};
        p.setShader(new RadialGradient(cx - r * 0.3f, cy - r * 0.4f, r * 1.5f, cols, new float[]{0, 0.45f, 1}, Shader.TileMode.CLAMP));
        c.drawCircle(cx, cy, r, p);
        p.setShader(new RadialGradient(cx + r * 0.4f, cy + r * 0.4f, r * 1.1f, new int[]{0x00000000, 0x80000000}, null, Shader.TileMode.CLAMP));
        c.drawCircle(cx, cy, r, p);
        p.setShader(null);
        // передняя половина кольца — поверх планеты
        c.save();
        c.rotate(-18, cx, cy);
        p.setStyle(Paint.Style.STROKE);
        p.setColor(on ? 0xCC00E5FF : 0x777B8CA7);
        p.setStrokeWidth(1.8f * d);
        c.drawArc(ring, 0, 180, false, p);
        // спутники
        p.setStyle(Paint.Style.FILL);
        satellite(c, ring.left + 2 * d, ring.centerY(), on ? 0xFF00E5FF : 0xFF7B8CA7);
        satellite(c, ring.right - 2 * d, ring.centerY(), on ? 0xFFD4AF37 : 0xFF7B8CA7);
        c.restore();
        if (focused) {
            p.setStyle(Paint.Style.STROKE);
            p.setStrokeWidth(3 * d);
            p.setColor(0xFFFFFFFF);
            c.drawCircle(cx, cy, r + 3 * d, p);
        }
    }

    private void satellite(Canvas c, float x, float y, int col) {
        p.setShader(new RadialGradient(x, y, 7 * d, new int[]{col, col & 0x00FFFFFF}, null, Shader.TileMode.CLAMP));
        c.drawCircle(x, y, 7 * d, p);
        p.setShader(null);
        p.setColor(col);
        c.drawCircle(x, y, 4.5f * d, p);
    }

    private void drawDay(Canvas c, float cx, float cy, float size) {
        float r = size * 0.38f;
        p.setStyle(Paint.Style.FILL);
        // тень
        float sh = Math.min(r * 1.25f, size * 0.5f - r * 0.1f); // мягкая тень — в пределах кнопки
        p.setShader(new RadialGradient(cx, cy + r * 0.1f, sh, new int[]{0x400B2049, 0x000B2049}, null, Shader.TileMode.CLAMP));
        c.drawCircle(cx, cy + r * 0.1f, sh, p);
        p.setShader(null);
        // золотое кольцо и белый ободок
        p.setColor(on ? 0xFFD4AF37 : 0xFFB9B2A0);
        c.drawCircle(cx, cy, r + 12 * d, p);
        p.setColor(0xFFFFFFFF);
        c.drawCircle(cx, cy, r + 10 * d, p);
        // кнопка
        int[] cols = on ? new int[]{0xFF2A55A0, 0xFF1E3F7A, 0xFF0B2049} : new int[]{0xFF8E9AB2, 0xFF667592, 0xFF4A5874};
        p.setShader(new RadialGradient(cx - r * 0.35f, cy - r * 0.45f, r * 1.7f, cols, new float[]{0, 0.5f, 1}, Shader.TileMode.CLAMP));
        c.drawCircle(cx, cy, r, p);
        p.setShader(null);
        if (focused) {
            p.setStyle(Paint.Style.STROKE);
            p.setStrokeWidth(3 * d);
            p.setColor(0xFFD4AF37);
            c.drawCircle(cx, cy, r + 15 * d, p);
        }
    }

    @Override
    public void setAlpha(int a) {
    }

    @Override
    public void setColorFilter(ColorFilter f) {
    }

    @Override
    public int getOpacity() {
        return PixelFormat.TRANSLUCENT;
    }
}

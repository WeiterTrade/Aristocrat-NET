package org.obhod.app;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PixelFormat;
import android.graphics.RadialGradient;
import android.graphics.Rect;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;

import java.util.Random;

/**
 * Фон экранов. Ночью — космос «Орбиты»: тёмно-синее сияние и звёзды.
 * Днём — слоновая кость с мягкими песочными волнами внизу.
 */
final class SkyDrawable extends Drawable {
    private final boolean dark;
    private final float density;
    private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);

    SkyDrawable(Context c, boolean dark) {
        this.dark = dark;
        this.density = c.getResources().getDisplayMetrics().density;
    }

    @Override
    public void draw(Canvas c) {
        Rect b = getBounds();
        float w = b.width(), h = b.height();
        p.setStyle(Paint.Style.FILL);
        if (dark) {
            p.setShader(new RadialGradient(w / 2, h * 0.45f, Math.max(w, h) * 0.75f,
                    new int[]{0xFF0D1F45, 0xFF070E22, 0xFF03060F}, new float[]{0, 0.55f, 1}, Shader.TileMode.CLAMP));
            c.drawRect(b, p);
            p.setShader(null);
            Random r = new Random(7); // звёзды всегда на тех же местах
            int n = (int) (w * h / (density * density * 2600));
            for (int i = 0; i < n; i++) {
                float x = r.nextFloat() * w, y = r.nextFloat() * h;
                float s = (0.5f + r.nextFloat() * (r.nextInt(9) == 0 ? 1.4f : 0.6f)) * density;
                p.setColor(r.nextInt(5) == 0 ? 0xCCBFE8FF : 0x99FFFFFF);
                c.drawCircle(x, y, s, p);
            }
        } else {
            p.setShader(new LinearGradient(0, 0, 0, h, 0xFFFBF7EE, 0xFFEFE6D2, Shader.TileMode.CLAMP));
            c.drawRect(b, p);
            p.setShader(null);
            Path wv = new Path();
            float top = h * 0.74f;
            wv.moveTo(0, top + h * 0.05f);
            wv.quadTo(w * 0.25f, top - h * 0.02f, w * 0.5f, top + h * 0.035f);
            wv.quadTo(w * 0.75f, top + h * 0.08f, w, top + h * 0.02f);
            wv.lineTo(w, h);
            wv.lineTo(0, h);
            wv.close();
            p.setColor(0xFFE6D9BB);
            c.drawPath(wv, p);
            wv.reset();
            top = h * 0.84f;
            wv.moveTo(0, top + h * 0.03f);
            wv.quadTo(w * 0.3f, top - h * 0.03f, w * 0.55f, top + h * 0.03f);
            wv.quadTo(w * 0.8f, top + h * 0.08f, w, top + h * 0.02f);
            wv.lineTo(w, h);
            wv.lineTo(0, h);
            wv.close();
            p.setColor(0xFFDCCCA6);
            c.drawPath(wv, p);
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
        return PixelFormat.OPAQUE;
    }
}

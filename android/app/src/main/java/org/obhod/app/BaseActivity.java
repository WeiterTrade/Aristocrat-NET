package org.obhod.app;

import android.app.Activity;
import android.content.Context;
import android.content.res.Configuration;
import android.graphics.Typeface;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * Общее для экранов приложения: тема (ночная «Орбита» или дневная — по кнопке ☀/☾ на главном
 * экране), фон в стиле программы и своя верхняя панель вместо системной: «‹» и название экрана.
 */
public class BaseActivity extends Activity {
    static boolean dark(Context c) {
        return !"light".equals(Prefs.get(c).getString("theme", "dark"));
    }

    static void setDark(Context c, boolean dark) {
        Prefs.get(c).edit().putString("theme", dark ? "dark" : "light").apply();
    }

    @Override
    protected void attachBaseContext(Context base) {
        Configuration cfg = new Configuration(base.getResources().getConfiguration());
        cfg.uiMode = (cfg.uiMode & ~Configuration.UI_MODE_NIGHT_MASK)
                | (dark(base) ? Configuration.UI_MODE_NIGHT_YES : Configuration.UI_MODE_NIGHT_NO);
        super.attachBaseContext(base.createConfigurationContext(cfg));
    }

    /** Своя верхняя панель (у главного экрана её нет — там шапка программы). */
    protected boolean topBar() {
        return true;
    }

    private String themeAtCreate;

    @Override
    protected void onResume() {
        super.onResume();
        String t = Prefs.get(this).getString("theme", "dark");
        if (themeAtCreate == null) themeAtCreate = t;
        else if (!t.equals(themeAtCreate)) recreate(); // тему сменили на другом экране
    }

    @Override
    public void setContentView(int layout) {
        setContentView(getLayoutInflater().inflate(layout, null));
    }

    @Override
    public void setContentView(View content) {
        themeAtCreate = Prefs.get(this).getString("theme", "dark");
        // Фон — у самого экрана, а не у окна: при перерисовке он закрашивается вместе с содержимым
        // (на некоторых телефонах фон окна не перерисовывался, и оставались «тени» прежнего кадра).
        getWindow().setBackgroundDrawable(new android.graphics.drawable.ColorDrawable(getColor(R.color.bg)));
        if (!topBar()) {
            content.setBackground(new SkyDrawable(this, dark(this)));
            super.setContentView(content);
            return;
        }
        content.setBackground(null);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackground(new SkyDrawable(this, dark(this)));
        root.addView(header(), new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(56)));
        View line = new View(this);
        line.setBackgroundColor(getColor(R.color.line));
        root.addView(line, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1) / 2)));
        root.addView(content, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1));
        super.setContentView(root);
    }

    private View header() {
        LinearLayout h = new LinearLayout(this);
        h.setGravity(Gravity.CENTER_VERTICAL);
        h.setPadding(dp(6), 0, dp(16), 0);
        TextView back = new TextView(this);
        back.setText("‹");
        back.setTextSize(30);
        back.setTextColor(getColor(R.color.gold));
        back.setGravity(Gravity.CENTER);
        back.setFocusable(true);
        back.setBackgroundResource(R.drawable.link_bg);
        back.setContentDescription("Назад");
        back.setOnClickListener(v -> finish());
        h.addView(back, new LinearLayout.LayoutParams(dp(44), dp(44)));
        TextView title = new TextView(this);
        title.setText(getTitle());
        title.setTextSize(19);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        title.setTextColor(getColor(R.color.text));
        title.setSingleLine(true);
        title.setPadding(dp(8), 0, 0, 0);
        h.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        return h;
    }

    int dp(float v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    static FrameLayout.LayoutParams frame(int w, int h, int gravity) {
        FrameLayout.LayoutParams p = new FrameLayout.LayoutParams(w, h);
        p.gravity = gravity;
        return p;
    }
}

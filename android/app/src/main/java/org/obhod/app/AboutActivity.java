package org.obhod.app;

import android.content.Intent;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

/** «О программе»: версия, разработчик, журнал, обновления — в стиле программы. */
public class AboutActivity extends BaseActivity {
    private LinearLayout rows;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setContentView(R.layout.activity_about);
        String ver = "";
        try {
            ver = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
        }
        ((TextView) findViewById(R.id.aboutName)).setText("Aristocrat NET");
        ((TextView) findViewById(R.id.aboutVer)).setText("Версия " + ver + (Prefs.edward() ? " · Privat Version" : ""));
        ((TextView) findViewById(R.id.aboutDev)).setText(Prefs.edward()
                ? "Разработчик: Старый (Aristocrat TEAM)" : "Разработчик: Aristocrat TEAM");
        ((TextView) findViewById(R.id.aboutText)).setText(R.string.about_text);
        findViewById(R.id.aboutClose).setOnClickListener(v -> finish());
        rows = findViewById(R.id.aboutRows);
        fill();
    }

    private void fill() {
        rows.removeAllViews();
        if (Prefs.edward()) {
            boolean have = Prefs.devRoutes(this).contains("moscow");
            row("Маршрут", have ? getString(R.string.route_moscow) : "нет в этой сборке", null);
            row("Устройство", android.os.Build.MANUFACTURER + " " + android.os.Build.MODEL, null);
        }
        row("Журнал", "Открыть ›", v -> startActivity(new Intent(this, LogActivity.class)));
        String upd = Updater.available(this);
        row("Обновления", upd != null ? "Установить " + upd + " ›" : "Проверить ›", v -> {
            if (Updater.available(this) != null) {
                startActivity(new Intent(this, MainActivity.class).putExtra("update", true)
                        .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
                return;
            }
            Toast.makeText(this, "Проверяю обновления…", Toast.LENGTH_SHORT).show();
            Updater.check(this, (nv, err) -> {
                if (nv != null) {
                    new android.app.AlertDialog.Builder(this)
                            .setTitle("Доступно обновление")
                            .setMessage("Вышла версия " + nv + " (у вас " + BuildConfig.VERSION_NAME + "). Обновить сейчас?")
                            .setPositiveButton("Обновить", (d, w) -> startActivity(new Intent(this, MainActivity.class).putExtra("update", true)
                                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP)))
                            .setNegativeButton("Позже", null)
                            .show();
                }
                if (err != null) Toast.makeText(this, "Не удалось проверить: " + err, Toast.LENGTH_LONG).show();
                else if (nv == null) Toast.makeText(this, "Установлена последняя версия: " + BuildConfig.VERSION_NAME + (Updater.lastSeen.isEmpty() ? "" : " (на GitHub — " + Updater.lastSeen + ")"), Toast.LENGTH_LONG).show();
                fill();
            });
        });
    }

    private void row(String title, String value, View.OnClickListener click) {
        if (rows.getChildCount() > 0) {
            View line = new View(this);
            line.setBackgroundColor(getColor(R.color.line));
            rows.addView(line, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1))));
        }
        LinearLayout r = new LinearLayout(this);
        r.setGravity(Gravity.CENTER_VERTICAL);
        r.setPadding(dp(16), dp(14), dp(16), dp(14));
        TextView t = new TextView(this);
        t.setText(title);
        t.setTextColor(getColor(R.color.muted));
        t.setTextSize(15);
        r.addView(t, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        TextView v = new TextView(this);
        v.setText(value);
        v.setTextColor(getColor(R.color.gold_light));
        v.setTextSize(15);
        r.addView(v);
        if (click != null) {
            r.setFocusable(true);
            r.setBackgroundResource(R.drawable.link_bg);
            r.setOnClickListener(click);
        }
        rows.addView(r);
    }
}

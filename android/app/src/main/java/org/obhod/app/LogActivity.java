package org.obhod.app;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.content.Intent;
import android.os.Build;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

/** Журнал отдельным экраном: текст, «Копировать», «Отправить» (файл разработчику) и подробный журнал. */
public class LogActivity extends BaseActivity {
    private TextView log;
    private ScrollView scroll;
    private String last = "";
    private final Handler ui = new Handler(Looper.getMainLooper());

    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            String t = ObhodVpnService.logTail(200);
            if (!t.equals(last)) {
                boolean atEnd = scroll.getScrollY() + scroll.getHeight() >= log.getHeight() - 20;
                last = t;
                log.setText(t.isEmpty() ? "Журнал пуст" : t);
                if (atEnd) scroll.post(() -> scroll.fullScroll(ScrollView.FOCUS_DOWN));
            }
            ui.postDelayed(this, 1000);
        }
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setContentView(R.layout.activity_log);
        log = findViewById(R.id.log);
        scroll = findViewById(R.id.logScroll);
        findViewById(R.id.copyLog).setOnClickListener(v -> {
            ClipboardManager cm = (ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
            if (cm != null) {
                cm.setPrimaryClip(ClipData.newPlainText("Aristocrat NET", ObhodVpnService.logTail(1000)));
                Toast.makeText(this, R.string.copied, Toast.LENGTH_SHORT).show();
            }
        });
        findViewById(R.id.sendLog).setOnClickListener(v -> send());
        Switch detail = findViewById(R.id.detailLog);
        detail.setChecked(Prefs.detailLog(this));
        detail.setOnCheckedChangeListener((b2, on) -> {
            Prefs.get(this).edit().putBoolean("detail_log", on).apply();
            ObhodVpnService.restartIfRunning(this); // ядро читает настройку при запуске
        });
        findViewById(R.id.sendLog).requestFocus();
    }

    /** Собрать файл (сведения об устройстве и режиме, журнал приложения и ядра) и открыть «Поделиться». */
    private void send() {
        new Thread(() -> {
            try {
                java.io.File dir = new java.io.File(getCacheDir(), "logs");
                //noinspection ResultOfMethodCallIgnored
                dir.mkdirs();
                java.io.File[] old = dir.listFiles();
                if (old != null) for (java.io.File f : old) //noinspection ResultOfMethodCallIgnored
                    f.delete();
                String stamp = new java.text.SimpleDateFormat("yyyyMMdd-HHmm", java.util.Locale.ROOT).format(new java.util.Date());
                java.io.File out = new java.io.File(dir, "AristocratNET-log-" + stamp + ".txt");
                try (java.io.Writer w = new java.io.OutputStreamWriter(new java.io.FileOutputStream(out), java.nio.charset.StandardCharsets.UTF_8)) {
                    w.write(report());
                    w.write("\n=== Журнал ядра (журнал соединений) ===\n");
                    java.io.File core = new java.io.File(getFilesDir(), "core");
                    copyTail(new java.io.File(core, "journal.1.txt"), w, 3 << 20);
                    copyTail(new java.io.File(core, "journal.txt"), w, 3 << 20);
                }
                Intent i = new Intent(Intent.ACTION_SEND)
                        .setType("text/plain")
                        .putExtra(Intent.EXTRA_STREAM, LogProvider.uriFor(this, out))
                        .putExtra(Intent.EXTRA_SUBJECT, "Журнал Aristocrat NET " + stamp)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                ui.post(() -> startActivity(Intent.createChooser(i, getString(R.string.log_send_title))));
            } catch (Exception e) {
                ui.post(() -> Toast.makeText(this, getString(R.string.log_send_fail) + ": " + e.getMessage(), Toast.LENGTH_LONG).show());
            }
        }, "obhod-log-send").start();
    }

    private String report() {
        String ver = "";
        try {
            ver = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
        }
        StringBuilder sb = new StringBuilder();
        sb.append("Журнал Aristocrat NET ").append(ver).append(Prefs.edward() ? " Privat Version" : "").append('\n');
        sb.append("Устройство: ").append(Build.MANUFACTURER).append(' ').append(Build.MODEL)
                .append(", Android ").append(Build.VERSION.RELEASE).append(" (API ").append(Build.VERSION.SDK_INT).append(")\n");
        sb.append("Время: ").append(new java.util.Date()).append('\n');
        sb.append("Состояние: ").append(ObhodVpnService.state)
                .append(" · обход: ").append(ObhodVpnService.runVpn)
                .append(" · раздача: ").append(ObhodVpnService.runShare)
                .append(" · подключение к раздаче: ").append(ObhodVpnService.runRecv).append('\n');
        sb.append("Режим: ").append(Prefs.route(this)).append(" · запасной путь: ").append(Prefs.heavy(this))
                .append(" · реклама: ").append(Prefs.adBlock(this))
                .append(" · местные сайты напрямую: ").append(Prefs.keepLocal(this))
                .append(" · подробный журнал: ").append(Prefs.detailLog(this)).append('\n');
        if (!ObhodVpnService.error.isEmpty()) sb.append("Ошибка: ").append(ObhodVpnService.error).append('\n');
        if (!ObhodVpnService.torState.isEmpty()) sb.append("Tor: ").append(ObhodVpnService.torState).append('\n');
        if (!ObhodVpnService.warpState.isEmpty()) sb.append("WARP: ").append(ObhodVpnService.warpState).append('\n');
        sb.append("\n=== Журнал приложения ===\n").append(ObhodVpnService.logTail(1000));
        return sb.toString();
    }

    /** Дописать в w последние max байт файла f (если он есть). */
    private static void copyTail(java.io.File f, java.io.Writer w, long max) throws java.io.IOException {
        if (!f.isFile()) return;
        try (java.io.RandomAccessFile r = new java.io.RandomAccessFile(f, "r")) {
            long from = Math.max(0, r.length() - max);
            r.seek(from);
            byte[] buf = new byte[(int) (r.length() - from)];
            r.readFully(buf);
            w.write(new String(buf, java.nio.charset.StandardCharsets.UTF_8));
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        BridgeShare.resume(this);
        ui.post(tick);
    }

    @Override
    protected void onPause() {
        super.onPause();
        BridgeShare.pause(this);
        ui.removeCallbacks(tick);
    }
}

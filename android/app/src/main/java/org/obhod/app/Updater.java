package org.obhod.app;

import android.app.Activity;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.regex.Pattern;

/**
 * Автообновление через релизы GitHub.
 * Обычная версия — публичный репозиторий; Edward Version — приватный, по ключу только для чтения,
 * который вшивается в эту сборку (BuildConfig.UPDATE_TOKEN из секрета EDWARD_READ_TOKEN).
 * Проверка — раз в 12 часов (при открытии приложения и пока работает обход). Новая версия —
 * уведомление; «Обновить» — APK скачивается и открывается системная установка (Android просит
 * подтвердить сам: без нажатия приложения не ставятся).
 */
final class Updater {
    static final String REPO_PUBLIC = "WeiterTrade/Aristocrat-NET";
    static final String REPO_PRIVATE = "WeiterTrade/Aristocrat-NET-Edward";
    private static final String CHANNEL = "updates";
    private static final long PERIOD = 12 * 3600 * 1000L;
    private static final Handler MAIN = new Handler(Looper.getMainLooper());
    private static volatile boolean busy;

    interface Result {
        /** version — новая версия (null — нет), error — ошибка проверки (null — нет). */
        void done(String version, String error);
    }

    private Updater() {
    }

    private static boolean priv() {
        return Prefs.edward();
    }

    private static SharedPreferences sp(Context c) {
        return Prefs.get(c);
    }

    /** Новая версия, о которой уже известно (null — нет). */
    static String available(Context c) {
        String v = sp(c).getString("upd_version", null);
        return v != null && newer(v, BuildConfig.VERSION_NAME) ? v : null;
    }

    static boolean newer(String a, String b) {
        String[] x = a.replaceFirst("^v", "").split("\\."), y = b.replaceFirst("^v", "").split("\\.");
        for (int i = 0; i < Math.max(x.length, y.length); i++) {
            int p = i < x.length ? num(x[i]) : 0, q = i < y.length ? num(y[i]) : 0;
            if (p != q) return p > q;
        }
        return false;
    }

    private static int num(String s) {
        try {
            return Integer.parseInt(s);
        } catch (NumberFormatException e) {
            return 0;
        }
    }

    /** Файл под это устройство: 64-битный ARM — «смартфон» (arm64-v8a), иначе — «Android TV» (armeabi-v7a). */
    private static Pattern assetPattern() {
        boolean arm64 = java.util.Arrays.asList(Build.SUPPORTED_64_BIT_ABIS).contains("arm64-v8a");
        String abi = arm64 ? "arm64-v8a" : "armeabi-v7a";
        return Pattern.compile("^AristocratNET-" + (priv() ? "Edward-" : "") + "[0-9.]+-android-" + abi + "\\.apk$");
    }

    /** Проверить, если с прошлой проверки прошло 12 часов. */
    static void maybeCheck(Context c) {
        if (System.currentTimeMillis() - sp(c).getLong("upd_checked", 0) < PERIOD) return;
        check(c, null);
    }

    static void check(Context ctx, Result r) {
        Context c = ctx.getApplicationContext();
        new Thread(() -> {
            String ver = null, err = null;
            try {
                ver = query(c);
            } catch (Exception e) {
                err = e.getMessage() != null ? e.getMessage() : e.toString();
            }
            sp(c).edit().putLong("upd_checked", System.currentTimeMillis()).apply();
            if (ver != null) notifyOnce(c, ver);
            final String v = ver, e = err;
            if (r != null) MAIN.post(() -> r.done(v, e));
        }, "update-check").start();
    }

    private static HttpURLConnection open(String url, String accept, boolean auth) throws Exception {
        HttpURLConnection h = (HttpURLConnection) new URL(url).openConnection();
        h.setConnectTimeout(15000);
        h.setReadTimeout(30000);
        h.setInstanceFollowRedirects(false);
        h.setRequestProperty("Accept", accept);
        h.setRequestProperty("User-Agent", "AristocratNET/" + BuildConfig.VERSION_NAME);
        if (auth && priv() && !BuildConfig.UPDATE_TOKEN.isEmpty())
            h.setRequestProperty("Authorization", "Bearer " + BuildConfig.UPDATE_TOKEN);
        return h;
    }

    /** Новая версия (null — нет). Запоминает адрес файла. */
    private static String query(Context c) throws Exception {
        if (!BuildConfig.VERSION_NAME.matches("\\d+(\\.\\d+)+")) return null;
        if (priv() && BuildConfig.UPDATE_TOKEN.isEmpty())
            throw new Exception("в сборке нет ключа обновлений");
        HttpURLConnection h = open("https://api.github.com/repos/" + (priv() ? REPO_PRIVATE : REPO_PUBLIC)
                + "/releases/latest", "application/vnd.github+json", true);
        int code = h.getResponseCode();
        if (code == 404) throw new Exception("в репозитории пока нет ни одного релиза");
        if (code == 401 || code == 403) throw new Exception("GitHub не пустил (код " + code + ") — ключ обновлений недействителен");
        if (code != 200) throw new Exception("GitHub ответил кодом " + code);
        JSONObject rel = new JSONObject(readAll(h.getInputStream()));
        String tag = rel.optString("tag_name").replaceFirst("^v", "");
        lastSeen = tag;
        if (!newer(tag, BuildConfig.VERSION_NAME)) {
            sp(c).edit().remove("upd_version").apply();
            return null;
        }
        JSONArray as = rel.optJSONArray("assets");
        // Сначала файл под это устройство, иначе — универсальный (если он есть в релизе).
        Pattern[] ps = {assetPattern(), Pattern.compile("^AristocratNET-" + (priv() ? "Edward-" : "") + "[0-9.]+-android-universal\\.apk$")};
        for (Pattern p : ps) {
            for (int i = 0; as != null && i < as.length(); i++) {
                JSONObject a = as.getJSONObject(i);
                if (p.matcher(a.optString("name")).matches()) {
                    sp(c).edit().putString("upd_version", tag)
                            .putString("upd_url", priv() ? a.optString("url") : a.optString("browser_download_url"))
                            .putLong("upd_size", a.optLong("size")).apply();
                    return tag;
                }
            }
        }
        throw new Exception("вышла версия " + tag + ", но файла для Android в ней пока нет — сборка, возможно, ещё идёт");
    }

    /** Последняя версия на GitHub, которую видела проверка ("" — ещё не проверяли). */
    static volatile String lastSeen = "";

    private static String readAll(InputStream in) throws Exception {
        try (InputStream i = in) {
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            byte[] b = new byte[16384];
            int n;
            while ((n = i.read(b)) > 0) o.write(b, 0, n);
            return o.toString("UTF-8");
        }
    }

    private static void notifyOnce(Context c, String ver) {
        if (ver.equals(sp(c).getString("upd_notified", ""))) return;
        sp(c).edit().putString("upd_notified", ver).apply();
        NotificationManager nm = (NotificationManager) c.getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm == null) return;
        Notification.Builder b;
        if (Build.VERSION.SDK_INT >= 26) {
            nm.createNotificationChannel(new NotificationChannel(CHANNEL, "Обновления", NotificationManager.IMPORTANCE_DEFAULT));
            b = new Notification.Builder(c, CHANNEL);
        } else {
            b = new Notification.Builder(c);
        }
        Intent open = new Intent(c, MainActivity.class).putExtra("update", true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent pi = PendingIntent.getActivity(c, 7, open, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        b.setSmallIcon(R.drawable.ic_tile)
                .setContentTitle("Доступно обновление " + ver)
                .setContentText("Нажмите, чтобы обновить " + c.getString(R.string.app_name))
                .setContentIntent(pi)
                .setAutoCancel(true);
        try {
            nm.notify(7, b.build());
        } catch (SecurityException ignored) { // нет разрешения на уведомления
        }
    }

    interface Progress {
        void step(String text);
    }

    /** Через сколько после выхода новой версии она ставится сама, если её не обновили вручную. */
    private static final long AUTO_AFTER = 24 * 3600 * 1000L;

    /** Скачать APK и установить (кнопка «Обновить»). */
    static void install(Activity a, Progress pr) {
        start(a.getApplicationContext(), pr, false);
    }

    /**
     * Обновиться самому, если новая версия ждёт дольше суток. На Android 12+ — без вопросов (после
     * первого обновления через само приложение), на старых Android система всё равно спросит —
     * тогда остаётся уведомление.
     */
    static void autoInstall(Context c) {
        String v = available(c);
        if (v == null || busy || !Prefs.get(c).getBoolean("auto_update", true)) return;
        long first = sp(c).getLong("upd_first_" + v, 0);
        if (first == 0) {
            sp(c).edit().putLong("upd_first_" + v, System.currentTimeMillis()).apply();
            return;
        }
        // Сразу, если обновлялись так раньше (Android больше не спрашивает); иначе — через сутки.
        boolean trusted = Prefs.get(c).getBoolean("upd_trusted", false);
        if ((!trusted && System.currentTimeMillis() - first < AUTO_AFTER) || Build.VERSION.SDK_INT < 31) return;
        ObhodVpnService.log("Автообновление: ставлю версию " + v);
        start(c.getApplicationContext(), t -> {
            if (t.startsWith("Не удалось")) ObhodVpnService.log("Автообновление: " + t);
        }, true);
    }

    private static void start(Context c, Progress pr, boolean silent) {
        if (busy) return;
        busy = true;
        String url = sp(c).getString("upd_url", null);
        long size = sp(c).getLong("upd_size", 0);
        new Thread(() -> {
            String err = null;
            File f = new File(new File(c.getCacheDir(), "updates"), "update.apk");
            try {
                if (url == null) throw new Exception("нет адреса обновления");
                //noinspection ResultOfMethodCallIgnored
                f.getParentFile().mkdirs();
                // Приватный репозиторий: API отвечает переадресацией на хранилище — туда без ключа.
                HttpURLConnection h = open(url, "application/octet-stream", true);
                int code = h.getResponseCode();
                for (int i = 0; i < 5 && code / 100 == 3; i++) {
                    String loc = h.getHeaderField("Location");
                    h.disconnect();
                    h = open(loc, "application/octet-stream", false);
                    code = h.getResponseCode();
                }
                if (code != 200) throw new Exception("GitHub ответил кодом " + code);
                long got = 0, last = 0;
                try (InputStream in = h.getInputStream(); OutputStream out = new FileOutputStream(f)) {
                    byte[] b = new byte[65536];
                    int n;
                    while ((n = in.read(b)) > 0) {
                        out.write(b, 0, n);
                        got += n;
                        if (size > 0 && System.currentTimeMillis() - last > 300) {
                            last = System.currentTimeMillis();
                            final long pct = got * 100 / size;
                            MAIN.post(() -> pr.step("Скачиваю обновление: " + pct + "%"));
                        }
                    }
                }
                if (size > 0 && got != size) throw new Exception("файл скачался не полностью");
                MAIN.post(() -> pr.step("Устанавливаю…"));
                commit(c, f, silent);
            } catch (Exception e) {
                err = e.getMessage() != null ? e.getMessage() : e.toString();
            }
            busy = false;
            final String e = err;
            MAIN.post(() -> pr.step(e != null ? "Не удалось обновить: " + e : ""));
        }, "update-download").start();
    }

    /**
     * Установка через системный установщик (сеанс PackageInstaller). Android 12+: если прошлую версию
     * тоже ставило само приложение, обновление ставится без вопросов; иначе система один раз спросит.
     * Результат приходит в UpdateReceiver. После установки обход запускается снова сам.
     */
    private static void commit(Context c, File apk, boolean silent) throws Exception {
        android.content.pm.PackageInstaller pi = c.getPackageManager().getPackageInstaller();
        android.content.pm.PackageInstaller.SessionParams sp =
                new android.content.pm.PackageInstaller.SessionParams(android.content.pm.PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        if (Build.VERSION.SDK_INT >= 31)
            sp.setRequireUserAction(android.content.pm.PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED);
        sp.setAppPackageName(c.getPackageName());
        int id = pi.createSession(sp);
        try (android.content.pm.PackageInstaller.Session s = pi.openSession(id)) {
            try (OutputStream out = s.openWrite("base.apk", 0, apk.length());
                 InputStream in = new java.io.FileInputStream(apk)) {
                byte[] b = new byte[65536];
                int n;
                while ((n = in.read(b)) > 0) out.write(b, 0, n);
                s.fsync(out);
            }
            Prefs.get(c).edit().putBoolean("upd_silent", silent).putBoolean("upd_session", true).apply();
            Intent cb = new Intent(c, UpdateReceiver.class).setAction(UpdateReceiver.ACTION_RESULT);
            int fl = PendingIntent.FLAG_UPDATE_CURRENT | (Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0);
            s.commit(PendingIntent.getBroadcast(c, id, cb, fl).getIntentSender());
        }
    }
}

package org.obhod.app;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.webkit.MimeTypeMap;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.List;

/**
 * Privat Version: входящие файлы. Ядро скачивает файл с сервера в свою папку и сообщает строкой
 * «@file», здесь он переносится в «Загрузки» и показывается уведомление. Домашняя сеть разработчика
 * («@home») запоминается и добавляется в маршруты VPN (перезапуск один раз, когда она изменилась).
 */
final class FileInbox {
    private FileInbox() {}

    private static final String CHANNEL = "files";

    static final class Item {
        String name, from, uri;
        long size, time;
    }

    static synchronized void received(Context c, String path, String name, String from) {
        File src = new File(path);
        if (!src.isFile()) return;
        long size = src.length();
        String uri = null;
        try {
            uri = save(c, src, name);
            ObhodVpnService.log("Файл «" + name + "» от " + from + " сохранён в «Загрузки»");
        } catch (Exception e) {
            ObhodVpnService.log("Файл «" + name + "» от " + from + " не сохранён: " + e.getMessage());
            return;
        } finally {
            //noinspection ResultOfMethodCallIgnored
            src.delete();
        }
        remember(c, name, from, uri, size);
        notifyFile(c, name, from, uri);
    }

    private static String mime(String name) {
        int dot = name.lastIndexOf('.');
        String m = dot > 0 ? MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase()) : null;
        return m != null ? m : "application/octet-stream";
    }

    /** Копирует в «Загрузки»; возвращает адрес для открытия (content://) или null. */
    private static String save(Context c, File src, String name) throws Exception {
        if (Build.VERSION.SDK_INT >= 29) {
            ContentValues v = new ContentValues();
            v.put(MediaStore.Downloads.DISPLAY_NAME, name);
            v.put(MediaStore.Downloads.MIME_TYPE, mime(name));
            v.put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS);
            v.put(MediaStore.Downloads.IS_PENDING, 1);
            Uri u = c.getContentResolver().insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
            if (u == null) throw new Exception("нет доступа к «Загрузкам»");
            try (InputStream in = new FileInputStream(src); OutputStream out = c.getContentResolver().openOutputStream(u)) {
                if (out == null) throw new Exception("нет доступа к «Загрузкам»");
                copy(in, out);
            } catch (Exception e) {
                c.getContentResolver().delete(u, null, null);
                throw e;
            }
            v.clear();
            v.put(MediaStore.Downloads.IS_PENDING, 0);
            c.getContentResolver().update(u, v, null, null);
            return u.toString();
        }
        // Android 7–9: общая папка «Загрузки» — с разрешением на запись, иначе папка приложения.
        File dir = c.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) == PackageManager.PERMISSION_GRANTED
                ? Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
                : c.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS);
        if (dir == null) throw new Exception("нет памяти для файлов");
        //noinspection ResultOfMethodCallIgnored
        dir.mkdirs();
        File dst = new File(dir, name);
        int dot = name.lastIndexOf('.');
        String base = dot > 0 ? name.substring(0, dot) : name, ext = dot > 0 ? name.substring(dot) : "";
        for (int i = 2; dst.exists(); i++) dst = new File(dir, base + " (" + i + ")" + ext);
        try (InputStream in = new FileInputStream(src); OutputStream out = new FileOutputStream(dst)) {
            copy(in, out);
        }
        return null;
    }

    private static void copy(InputStream in, OutputStream out) throws java.io.IOException {
        byte[] b = new byte[256 * 1024];
        int n;
        while ((n = in.read(b)) > 0) out.write(b, 0, n);
    }

    private static void remember(Context c, String name, String from, String uri, long size) {
        try {
            JSONArray old = new JSONArray(Prefs.get(c).getString("files_recv", "[]"));
            JSONArray a = new JSONArray();
            int start = Math.max(0, old.length() - 19);
            for (int i = start; i < old.length(); i++) a.put(old.get(i));
            a.put(new JSONObject().put("name", name).put("from", from).put("uri", uri == null ? "" : uri)
                    .put("size", size).put("time", System.currentTimeMillis()));
            Prefs.get(c).edit().putString("files_recv", a.toString()).apply();
        } catch (Exception ignored) {
        }
    }

    /** Полученные файлы (новые — первыми). */
    static List<Item> recent(Context c) {
        List<Item> out = new ArrayList<>();
        try {
            JSONArray a = new JSONArray(Prefs.get(c).getString("files_recv", "[]"));
            for (int i = a.length() - 1; i >= 0; i--) {
                JSONObject o = a.getJSONObject(i);
                Item it = new Item();
                it.name = o.optString("name");
                it.from = o.optString("from");
                it.uri = o.optString("uri");
                it.size = o.optLong("size");
                it.time = o.optLong("time");
                out.add(it);
            }
        } catch (Exception ignored) {
        }
        return out;
    }

    /** Открыть полученный файл (или экран «Передача файлов», если открыть нечем). */
    static Intent openIntent(Context c, String uri, String name) {
        if (uri != null && !uri.isEmpty()) {
            return new Intent(Intent.ACTION_VIEW).setDataAndType(Uri.parse(uri), mime(name))
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_ACTIVITY_NEW_TASK);
        }
        return new Intent(c, FilesActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
    }

    private static void notifyFile(Context c, String name, String from, String uri) {
        NotificationManager nm = (NotificationManager) c.getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm == null) return;
        Notification.Builder b;
        if (Build.VERSION.SDK_INT >= 26) {
            nm.createNotificationChannel(new NotificationChannel(CHANNEL, "Полученные файлы", NotificationManager.IMPORTANCE_HIGH));
            b = new Notification.Builder(c, CHANNEL);
        } else {
            b = new Notification.Builder(c);
        }
        int id = 100 + (int) (System.currentTimeMillis() / 1000 % 10000);
        PendingIntent pi = PendingIntent.getActivity(c, id, openIntent(c, uri, name),
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        b.setSmallIcon(R.drawable.ic_send)
                .setContentTitle("Получен файл от " + from)
                .setContentText(name + " — в папке «Загрузки»")
                .setContentIntent(pi)
                .setAutoCancel(true);
        try {
            nm.notify(id, b.build());
        } catch (SecurityException ignored) { // нет разрешения на уведомления
        }
    }

    /** Домашняя сеть разработчика от ядра; изменилась — VPN перезапускается с новыми маршрутами. */
    static void homeNets(Context c, String nets) {
        if (nets == null || nets.trim().isEmpty()) return;
        String old = Prefs.get(c).getString("home_nets", "");
        if (nets.equals(old)) return;
        Prefs.get(c).edit().putString("home_nets", nets).apply();
        ObhodVpnService.log("Домашняя сеть разработчика: " + nets);
        if ("moscow".equals(Prefs.route(c))) {
            new android.os.Handler(android.os.Looper.getMainLooper()).postDelayed(() -> ObhodVpnService.restartIfRunning(c), 1500);
        }
    }
}

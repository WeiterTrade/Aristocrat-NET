package org.obhod.app;

import android.Manifest;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.InetSocketAddress;
import java.net.Proxy;
import java.net.URL;
import java.net.URLEncoder;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;

/**
 * Privat Version: передача файлов (как LocalSend, но через сервер «Ебаной Чукотки» — между
 * городами и странами). Отправка — через ядро (прокси 127.0.0.1:8881 → files.aristonet на сервере),
 * входящие ядро забирает само, а FileInbox кладёт их в «Загрузки».
 * Сюда же попадает «Поделиться → Aristocrat NET» из других приложений.
 */
public class FilesActivity extends BaseActivity {
    private static final int PICK = 41;
    private static final String BASE = "http://files.aristonet";

    private final Handler ui = new Handler(Looper.getMainLooper());
    private LinearLayout box, recvList;
    private TextView status;
    private Button sendBtn;
    private static volatile String sending = ""; // идёт отправка (переживает поворот экрана)
    private static volatile long sent, total;
    private static volatile String lastResult = "";

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle("Передача файлов");
        ScrollView sv = new ScrollView(this);
        sv.setFillViewport(true);
        box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(18), dp(14), dp(18), dp(18));
        sv.addView(box);
        setContentView(sv);

        TextView note = text("Как LocalSend, только через сервер: файл можно отправить любому, у кого Privat Version, "
                + "даже в другом городе. У получателя он сразу появится в «Загрузках». Размер — до 2 ГБ.", 14, R.color.muted);
        box.addView(note);
        status = text("", 15, R.color.gold_light);
        status.setPadding(0, dp(12), 0, 0);
        box.addView(status);

        sendBtn = button("Отправить файл…", true);
        sendBtn.setOnClickListener(v -> pick());
        box.addView(sendBtn, btnParams());
        Button dl = button("Открыть «Загрузки»", false);
        dl.setOnClickListener(v -> {
            try {
                startActivity(new Intent(android.app.DownloadManager.ACTION_VIEW_DOWNLOADS));
            } catch (Exception e) {
                Toast.makeText(this, "Откройте «Загрузки» в приложении «Файлы»", Toast.LENGTH_LONG).show();
            }
        });
        box.addView(dl, btnParams());

        TextView h = text("Получено", 13, R.color.muted);
        h.setPadding(dp(4), dp(22), 0, dp(6));
        box.addView(h);
        recvList = new LinearLayout(this);
        recvList.setOrientation(LinearLayout.VERTICAL);
        recvList.setBackgroundResource(R.drawable.card);
        box.addView(recvList, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        String home = Prefs.get(this).getString("home_nets", "");
        if (!home.isEmpty()) {
            String ip = home.split(",")[0].split("/")[0];
            TextView hn = text("Домашняя сеть разработчика: " + home + ". В режиме «Ебаная Чукотка» она открывается "
                    + "через сервер — например, роутер: http://" + ip.replaceAll("\\.\\d+$", ".1"), 14, R.color.muted);
            hn.setPadding(dp(4), dp(18), 0, 0);
            box.addView(hn);
        }
        // Android 7–9: разрешение на запись в общую папку «Загрузки»
        if (Build.VERSION.SDK_INT < 29 && checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.WRITE_EXTERNAL_STORAGE}, 5);
        }
        handleShare(getIntent());
        tick();
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        handleShare(i);
    }

    /** «Поделиться» из другого приложения: файл уже выбран — остаётся выбрать получателя. */
    private void handleShare(Intent i) {
        if (i == null || !Intent.ACTION_SEND.equals(i.getAction())) return;
        Uri u = i.getParcelableExtra(Intent.EXTRA_STREAM);
        if (u != null) choosePeer(u);
        setIntent(new Intent());
    }

    @Override
    protected void onResume() {
        super.onResume();
        fillRecv();
    }

    private void tick() {
        if (isFinishing() || isDestroyed()) return;
        String s;
        if (!sending.isEmpty()) {
            int pct = total > 0 ? (int) (sent * 100 / total) : 0;
            s = "Отправляется «" + sending + "»: " + pct + "% (" + human(sent) + " из " + human(total) + ")";
        } else if (!ObhodVpnService.active()) {
            s = "Сначала включите защиту: файлы идут через подключение к серверу.";
        } else {
            s = lastResult;
        }
        status.setText(s);
        status.setVisibility(s.isEmpty() ? View.GONE : View.VISIBLE);
        sendBtn.setEnabled(sending.isEmpty());
        sendBtn.setAlpha(sending.isEmpty() ? 1f : 0.5f);
        ui.postDelayed(this::tick, 700);
    }

    private void fillRecv() {
        recvList.removeAllViews();
        java.util.List<FileInbox.Item> items = FileInbox.recent(this);
        if (items.isEmpty()) {
            TextView t = text("Пока ничего. Входящие файлы сохраняются сами — придёт уведомление.", 14, R.color.muted);
            t.setPadding(dp(16), dp(14), dp(16), dp(14));
            recvList.addView(t);
            return;
        }
        SimpleDateFormat f = new SimpleDateFormat("dd.MM HH:mm", Locale.getDefault());
        for (FileInbox.Item it : items) {
            if (recvList.getChildCount() > 0) {
                View line = new View(this);
                line.setBackgroundColor(getColor(R.color.line));
                recvList.addView(line, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1))));
            }
            LinearLayout r = new LinearLayout(this);
            r.setOrientation(LinearLayout.VERTICAL);
            r.setPadding(dp(16), dp(12), dp(16), dp(12));
            r.setFocusable(true);
            r.addView(text(it.name, 15, R.color.text));
            r.addView(text("от " + it.from + " · " + f.format(new Date(it.time)) + " · " + human(it.size), 12, R.color.muted));
            final FileInbox.Item x = it;
            r.setOnClickListener(v -> {
                try {
                    startActivity(FileInbox.openIntent(this, x.uri, x.name));
                } catch (Exception e) {
                    Toast.makeText(this, "Файл в папке «Загрузки»", Toast.LENGTH_SHORT).show();
                }
            });
            recvList.addView(r);
        }
    }

    // ---------------------------------------------------------------------------------------

    private void pick() {
        if (!ObhodVpnService.active()) {
            Toast.makeText(this, "Сначала включите защиту", Toast.LENGTH_LONG).show();
            return;
        }
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        try {
            startActivityForResult(i, PICK);
        } catch (Exception e) {
            Toast.makeText(this, "Нет приложения для выбора файла", Toast.LENGTH_LONG).show();
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req == PICK && res == RESULT_OK && data != null && data.getData() != null) choosePeer(data.getData());
    }

    private static HttpURLConnection open(String path) throws Exception {
        Proxy p = new Proxy(Proxy.Type.HTTP, new InetSocketAddress("127.0.0.1", ObhodVpnService.CORE_PORT));
        HttpURLConnection c = (HttpURLConnection) new URL(BASE + path).openConnection(p);
        c.setConnectTimeout(15000);
        c.setReadTimeout(60000);
        c.setUseCaches(false);
        return c;
    }

    private static String readAll(InputStream in) throws Exception {
        if (in == null) return "";
        java.io.ByteArrayOutputStream o = new java.io.ByteArrayOutputStream();
        byte[] b = new byte[8192];
        int n;
        while ((n = in.read(b)) > 0) o.write(b, 0, n);
        return o.toString("UTF-8");
    }

    private void choosePeer(Uri file) {
        if (!ObhodVpnService.active()) {
            Toast.makeText(this, "Сначала включите защиту", Toast.LENGTH_LONG).show();
            return;
        }
        Toast.makeText(this, "Получаю список с сервера…", Toast.LENGTH_SHORT).show();
        new Thread(() -> {
            String err = null;
            JSONArray peers = null;
            try {
                HttpURLConnection c = open("/peers");
                int code = c.getResponseCode();
                String body = readAll(code == 200 ? c.getInputStream() : c.getErrorStream());
                c.disconnect();
                if (code != 200) err = body.isEmpty() ? "сервер ответил " + code : body;
                else peers = new JSONArray(body);
            } catch (Exception e) {
                err = e.getMessage();
            }
            final String ferr = err;
            final JSONArray fp = peers;
            ui.post(() -> {
                if (isFinishing()) return;
                if (ferr != null) {
                    new AlertDialog.Builder(this).setTitle("Не удалось получить список").setMessage(ferr)
                            .setPositiveButton("OK", null).show();
                    return;
                }
                showPeers(file, fp);
            });
        }, "files-peers").start();
    }

    private void showPeers(Uri file, JSONArray peers) {
        if (peers.length() == 0) {
            new AlertDialog.Builder(this).setMessage("Пока никого нет: получатели появляются в списке, когда включают Privat Version.")
                    .setPositiveButton("OK", null).show();
            return;
        }
        String[] names = new String[peers.length()];
        String[] ids = new String[peers.length()];
        for (int i = 0; i < peers.length(); i++) {
            JSONObject p = peers.optJSONObject(i);
            ids[i] = p.optString("id");
            String place = p.optString("place");
            names[i] = p.optString("name") + (place.isEmpty() ? "" : " · " + place) + (p.optBoolean("online") ? " · на связи" : "");
        }
        new AlertDialog.Builder(this).setTitle("Кому отправить «" + displayName(file) + "»?")
                .setItems(names, (d, w) -> send(file, ids[w]))
                .setNegativeButton("Отмена", null).show();
    }

    private String displayName(Uri u) {
        try (Cursor c = getContentResolver().query(u, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst() && !c.isNull(0)) return c.getString(0);
        } catch (Exception ignored) {
        }
        String p = u.getLastPathSegment();
        return p == null ? "файл" : p.substring(p.lastIndexOf('/') + 1);
    }

    private long size(Uri u) {
        try (Cursor c = getContentResolver().query(u, new String[]{OpenableColumns.SIZE}, null, null, null)) {
            if (c != null && c.moveToFirst() && !c.isNull(0)) return c.getLong(0);
        } catch (Exception ignored) {
        }
        try (android.content.res.AssetFileDescriptor fd = getContentResolver().openAssetFileDescriptor(u, "r")) {
            if (fd != null && fd.getLength() >= 0) return fd.getLength();
        } catch (Exception ignored) {
        }
        return -1;
    }

    private void send(Uri file, String to) {
        if (!sending.isEmpty()) return;
        final String name = displayName(file);
        final long len = size(file);
        if (len <= 0) {
            Toast.makeText(this, "Не удалось узнать размер файла", Toast.LENGTH_LONG).show();
            return;
        }
        final android.content.ContentResolver cr = getContentResolver();
        sending = name;
        sent = 0;
        total = len;
        lastResult = "";
        new Thread(() -> {
            String res;
            try (InputStream in = cr.openInputStream(file)) {
                if (in == null) throw new Exception("файл недоступен");
                HttpURLConnection c = open("/send?to=" + URLEncoder.encode(to, "UTF-8") + "&name=" + URLEncoder.encode(name, "UTF-8"));
                c.setDoOutput(true);
                c.setRequestMethod("POST");
                c.setReadTimeout(120000);
                c.setRequestProperty("Content-Type", "application/octet-stream");
                c.setFixedLengthStreamingMode(len);
                try (OutputStream out = c.getOutputStream()) {
                    byte[] b = new byte[64 * 1024];
                    int n;
                    while ((n = in.read(b)) > 0) {
                        out.write(b, 0, n);
                        sent += n;
                    }
                }
                int code = c.getResponseCode();
                String body = readAll(code == 200 ? c.getInputStream() : c.getErrorStream());
                c.disconnect();
                res = code == 200 ? "«" + name + "» отправлен ✓" : "«" + name + "» не отправлен: " + (body.isEmpty() ? "сервер ответил " + code : body);
            } catch (Exception e) {
                res = "«" + name + "» не отправлен: " + e.getMessage();
            }
            lastResult = res;
            sending = "";
            ObhodVpnService.log(res);
        }, "files-send").start();
    }

    // ---------------------------------------------------------------------------------------

    private TextView text(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(getColor(color));
        return t;
    }

    private Button button(String label, boolean primary) {
        Button b = new Button(this, null, 0, R.style.FlatButton);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextSize(16);
        b.setBackgroundResource(primary ? R.drawable.btn_primary : R.drawable.btn_ghost);
        b.setTextColor(primary ? 0xFFFFFFFF : getColor(R.color.gold_light));
        b.setGravity(Gravity.CENTER);
        return b;
    }

    private LinearLayout.LayoutParams btnParams() {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(50));
        p.topMargin = dp(12);
        return p;
    }

    private static String human(long n) {
        if (n >= 1L << 30) return String.format(Locale.US, "%.1f ГБ", n / (double) (1L << 30));
        if (n >= 1L << 20) return String.format(Locale.US, "%.1f МБ", n / (double) (1L << 20));
        if (n >= 1024) return (n / 1024) + " КБ";
        return n + " Б";
    }
}

package org.obhod.app;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.widget.Button;
import android.widget.TextView;
import android.widget.Toast;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/**
 * Главный экран: большая кнопка, состояние, реальный IP.
 * «О программе» — справа сверху, настройки — шестерёнка слева снизу.
 * Работает с сенсорным экраном и с пультом Android TV.
 */
public class MainActivity extends BaseActivity {
    private static final int REQ_VPN = 1;

    private Button power;
    private TextView status, torStatus, ip, shareBtn, recvBtn;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private String lastState = "";
    private long lastIpAt = 0;

    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            render();
            ui.postDelayed(this, 1000);
        }
    };

    @Override
    protected boolean topBar() {
        return false;
    }

    private boolean dark;
    private RouteView route;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setContentView(R.layout.activity_main);
        dark = dark(this);
        TextView themeBtn = findViewById(R.id.themeBtn);
        themeBtn.setText(dark ? "☀" : "☾");
        themeBtn.setOnClickListener(v -> {
            setDark(this, !dark);
            recreate();
        });
        if (!dark) ((TextView) findViewById(R.id.brandNet)).setTextColor(0xFFB8902A);
        if (Prefs.edward()) {
            // Маршрут сверху, кнопка поменьше — чтобы всё поместилось
            route = new RouteView(this);
            android.widget.FrameLayout box = findViewById(R.id.routeBox);
            box.setVisibility(android.view.View.VISIBLE);
            box.addView(route);
            Button pw = findViewById(R.id.power);
            pw.getLayoutParams().width = pw.getLayoutParams().height = dp(180);
        }
        if (Prefs.edward()) findViewById(R.id.edition).setVisibility(android.view.View.VISIBLE);
        power = findViewById(R.id.power);
        status = findViewById(R.id.status);
        torStatus = findViewById(R.id.torStatus);
        ip = findViewById(R.id.ip);

        power.setOnClickListener(v -> toggle());
        findViewById(R.id.gear).setOnClickListener(v -> startActivity(new Intent(this, SettingsActivity.class)));
        findViewById(R.id.about).setOnClickListener(v -> startActivity(new Intent(this, AboutActivity.class)));
        updateBar = findViewById(R.id.updateBar);
        updateBar.setOnClickListener(v -> startUpdate());
        shareBtn = findViewById(R.id.shareBtn);
        shareBtn.setOnClickListener(v -> startActivity(new Intent(this, ShareActivity.class)));
        ip.setFocusable(true); // на телевизоре — пультом
        ip.setOnClickListener(v -> {
            if (ipV4 != null && ipV6 != null) {
                showV6 = !showV6;
                showIp();
            }
        });
        if (Prefs.edward()) {
            android.view.View fb = findViewById(R.id.filesBtn);
            fb.setVisibility(android.view.View.VISIBLE);
            fb.setOnClickListener(v -> startActivity(new Intent(this, FilesActivity.class)));
        }
        recvBtn = findViewById(R.id.recvBtn);
        recvBtn.setOnClickListener(v -> {
            if (ObhodVpnService.recvActive()) {
                ObhodVpnService.run(this, false, false, false);
            } else {
                startActivity(StartActivity.intent(this, false, false, true));
            }
        });
        power.requestFocus();

        if (Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 2);
        }
        if (b == null) askBridgesOnce();
        if (b == null) showNewsOnce();
    }

    private static final String NEWS_ID = "2026-12-chai";
    private static final String NEWS_TEXT = "Дорогие Бездельники, Никого ебать не надо. (Ты знаешь, кому это адресовано.) "
            + "Эдик хорошей работы. В январе тебя хотят, позвать на чай!";

    /** Сообщение для своих (Privat Version) — один раз после обновления. Новое — новый NEWS_ID. */
    private void showNewsOnce() {
        if (!Prefs.edward() || NEWS_ID.equals(Prefs.get(this).getString("news_seen", ""))) return;
        Prefs.get(this).edit().putString("news_seen", NEWS_ID).apply();
        new AlertDialog.Builder(this)
                .setTitle("Сообщение")
                .setMessage(NEWS_TEXT)
                .setPositiveButton("Понятно", null)
                .show();
    }

    /** Первый запуск: предложить получить мосты Tor (в России без них Tor не подключится). */
    private void askBridgesOnce() {
        if (Prefs.get(this).getBoolean("bridges_asked", false)) return;
        if (BridgesActivity.count(Prefs.custom(this)) > 0) { // мосты уже есть (обновление)
            Prefs.get(this).edit().putBoolean("bridges_asked", true).apply();
            return;
        }
        new AlertDialog.Builder(this)
                .setTitle(R.string.ask_bridges_title)
                .setMessage(R.string.ask_bridges_text)
                .setCancelable(false)
                .setPositiveButton(R.string.ask_bridges_get, (d, w) -> {
                    Prefs.get(this).edit().putBoolean("bridges_asked", true).apply();
                    // Сначала экран «Свои мосты» — на него человек вернётся из Telegram и вставит мосты.
                    startActivity(new Intent(this, BridgesActivity.class));
                    try {
                        startActivity(new Intent(Intent.ACTION_VIEW, android.net.Uri.parse("tg://resolve?domain=GetBridgesBot")));
                    } catch (Exception e) {
                        try {
                            startActivity(new Intent(Intent.ACTION_VIEW, android.net.Uri.parse("https://t.me/GetBridgesBot")));
                        } catch (Exception e2) {
                            Toast.makeText(this, R.string.ask_bridges_no_tg, Toast.LENGTH_LONG).show();
                        }
                    }
                })
                .setNegativeButton(R.string.ask_bridges_kz, (d, w) ->
                        Prefs.get(this).edit().putBoolean("bridges_asked", true).apply())
                .show();
    }

    /** Большая кнопка — обход блокировок; раздача Wi-Fi (если включена) при этом сохраняется. */
    private void toggle() {
        boolean share = ObhodVpnService.shareActive();
        if (ObhodVpnService.vpnActive()) {
            ObhodVpnService.run(this, false, share);
            return;
        }
        startActivity(StartActivity.intent(this, true, share));
    }

    private void render() {
        String st = ObhodVpnService.state;
        boolean shareOnly = ObhodVpnService.active() && !ObhodVpnService.runVpn; // раздача или приём без обхода
        if (shareOnly) st = "off"; // обход выключен, работает только раздача
        boolean on = "on".equals(st);
        boolean starting = "starting".equals(st);
        recvBtn.setText(ObhodVpnService.recvActive() ? R.string.recv_btn_on : R.string.recv_btn);
        if (ObhodVpnService.recvActive()) {
            shareBtn.setText(R.string.share_btn_recv);
        } else if (ObhodVpnService.shareActive()) {
            shareBtn.setText(getString(R.string.share_btn_on) + (ObhodVpnService.runVpn ? " (с обходом)" : ""));
        } else {
            shareBtn.setText(R.string.share_btn);
        }
        if (!st.equals(lastState)) {
            power.setBackground(new PowerDrawable(dark, on, getResources().getDisplayMetrics().density));
            lastState = st;
            loadIp();
        } else if (System.currentTimeMillis() - lastIpAt > 120_000) {
            loadIp();
        }
        power.setText(starting ? "…" : on ? getString(R.string.disconnect) : getString(R.string.connect));
        switch (st) {
            case "on":
                status.setText(R.string.status_on);
                status.setTextColor(getColor(R.color.status_on));
                break;
            case "starting":
                status.setText(R.string.status_starting);
                status.setTextColor(getColor(R.color.text));
                break;
            case "error":
                status.setText("Ошибка: " + ObhodVpnService.error);
                status.setTextColor(getColor(R.color.status_err));
                break;
            default:
                status.setText(R.string.status_off);
                status.setTextColor(getColor(R.color.text));
        }
        if (on || starting) {
            String route = Prefs.route(this);
            String heavy = Prefs.heavy(this);
            String mode;
            switch (route) {
                case "dpi": mode = "Обход блокировок"; break;
                case "tor": mode = "Весь трафик через Tor"; break;
                case "warp": mode = "Весь трафик через WARP (другой IP)"; break;
                default:
                    mode = "warp".equals(heavy) ? "Обход блокировок + WARP при необходимости"
                            : "tor".equals(heavy) ? "Обход блокировок + Tor при необходимости"
                            : "Обход блокировок + WARP/Tor при необходимости";
            }
            StringBuilder sb = new StringBuilder(mode);
            boolean warp = "warp".equals(route) || ("auto".equals(route) && !"tor".equals(heavy));
            if (warp && !ObhodVpnService.warpState.isEmpty()) sb.append('\n').append(ObhodVpnService.warpState);
            if (Prefs.needTor(this) && !ObhodVpnService.torState.isEmpty()) {
                sb.append('\n').append(ObhodVpnService.torState);
            }
            torStatus.setText(sb.toString());
        } else {
            torStatus.setText(R.string.sub_off);
        }
        renderRoute(on);
    }

    private volatile String exitCc = "";
    private volatile String lastExitErr = "";
    private long exitAt = 0;

    /** Маршрут Edward Version: кто на связи и какую страну видят сайты. */
    private void renderRoute(boolean on) {
        if (route == null) return;
        boolean moscow = on && "moscow".equals(Prefs.route(this));
        String ds = ObhodVpnService.devState;
        boolean server = moscow && "up".equals(ds);
        if (server && System.currentTimeMillis() - exitAt > 60_000) checkExit();
        if (!server) exitCc = "";
        boolean exit = server && "KZ".equalsIgnoreCase(exitCc);
        String center;
        if (!on) center = "обход выключен";
        else if (!"moscow".equals(Prefs.route(this))) center = "маршрут не «Ебаная Чукотка»";
        else if ("connecting".equals(ds) || ds.isEmpty()) center = "подключаюсь к серверу…";
        else if ("down".equals(ds)) center = "сервер недоступен";
        else if (exitCc.isEmpty()) center = "проверяю выход…";
        else if (exit) center = "все узлы на связи";
        else center = "Старый не на связи — выход через сервер";
        String left = server && ObhodVpnService.devRtt > 0 ? ObhodVpnService.devRtt + " мс" : "";
        String right = server && !exitCc.isEmpty() ? "IP: " + exitCc.toUpperCase() : "";
        route.set(on, server, exit, left, center, right);
    }

    /** Страна IP, который видят сайты, — запрос через само ядро (как трафик приложений). */
    private void checkExit() {
        exitAt = System.currentTimeMillis();
        new Thread(() -> {
            // HTTP-прокси ядра (CONNECT) — так же, как ходят браузеры. Несколько сервисов: если один
            // недоступен или попал в список блокировки рекламы — следующий.
            String[][] svc = {{"https://api.country.is/", "country"}, {"https://ipwho.is/", "country_code"},
                    {"https://ipinfo.io/json", "country"}};
            java.net.Proxy px = new java.net.Proxy(java.net.Proxy.Type.HTTP,
                    new java.net.InetSocketAddress("127.0.0.1", ObhodVpnService.CORE_PORT));
            String cc = "", err = "";
            for (String[] sv : svc) {
                try {
                    HttpURLConnection c = (HttpURLConnection) new URL(sv[0]).openConnection(px);
                    c.setConnectTimeout(15000);
                    c.setReadTimeout(15000);
                    c.setRequestProperty("Accept", "application/json");
                    try (BufferedReader r = new BufferedReader(new InputStreamReader(c.getInputStream(), StandardCharsets.UTF_8))) {
                        StringBuilder sb = new StringBuilder();
                        String l;
                        while ((l = r.readLine()) != null) sb.append(l);
                        String v = new org.json.JSONObject(sb.toString()).optString(sv[1], "");
                        if (v.matches("[A-Za-z]{2}")) {
                            cc = v;
                            break;
                        }
                    } finally {
                        c.disconnect();
                    }
                } catch (Exception e) {
                    err = sv[0] + ": " + e;
                }
            }
            if (cc.isEmpty()) {
                exitAt = System.currentTimeMillis() - 45_000; // не вышло — повторить через 15 с
                if (!err.equals(lastExitErr)) { // в журнал — без повторов
                    lastExitErr = err;
                    ObhodVpnService.log("Маршрут: не удалось проверить выход — " + err);
                }
            }
            exitCc = cc;
        }, "obhod-exit").start();
    }

    /** Реальный внешний IP и страна. Приложение исключено из VPN, поэтому запрос идёт напрямую. */
    private void loadIp() {
        lastIpAt = System.currentTimeMillis();
        ip.setText("Ваш IP: …");
        new Thread(() -> {
            // Отдельно IPv4 и IPv6: эти сервисы отвечают только по своему виду адреса.
            String v4 = ipOnly("https://api4.ipify.org", false);
            String v6 = ipOnly("https://api6.ipify.org", true);
            String main = v4 != null ? v4 : v6;
            String cc = null;
            if (main != null) {
                String[][] services = {
                        {"https://api.country.is/" + main, "country"},
                        {"https://ipwho.is/" + main, "country_code"},
                };
                for (String[] svc : services) {
                    try {
                        String v = new org.json.JSONObject(httpGet(svc[0])).optString(svc[1], "");
                        if (v.matches("[A-Za-z]{2}")) {
                            cc = v;
                            break;
                        }
                    } catch (Exception ignored) {
                    }
                }
            }
            final String f4 = v4, f6 = v6, fcc = cc, fmain = main;
            ui.post(() -> {
                ipV4 = f4;
                ipV6 = f6;
                ipCc = fcc;
                ipKnown = fmain != null;
                showIp();
            });
        }, "obhod-ip").start();
    }

    private String ipV4, ipV6, ipCc;
    private boolean ipKnown, showV6;

    /** IPv4 и под ним IPv6: длинный адрес IPv6 свёрнут («Показать»), нажатие на плашку — показать или скрыть. */
    private void showIp() {
        if (!ipKnown) {
            ip.setText(R.string.ip_unknown);
            return;
        }
        if (ipV4 == null) {
            ip.setText(flagEmoji(ipCc) + "IPv6  " + ipV6);
            return;
        }
        String t = flagEmoji(ipCc) + "IPv4  " + ipV4;
        if (ipV6 != null) t += "\nIPv6  " + (showV6 ? ipV6 : "· Показать");
        ip.setText(t);
    }

    /** Адрес из сервиса, который отвечает только по IPv4 (или только по IPv6). null — нет такого адреса. */
    private static String ipOnly(String url, boolean v6) {
        try {
            String v = httpGet(url).trim();
            boolean isV6 = v.contains(":");
            if (v.matches("[0-9a-fA-F:.]{3,45}") && isV6 == v6) return v;
        } catch (Exception ignored) {
        }
        return null;
    }

    private static String httpGet(String u) throws Exception {
        HttpURLConnection c = (HttpURLConnection) new URL(u).openConnection();
        c.setConnectTimeout(6000);
        c.setReadTimeout(6000);
        c.setRequestProperty("Accept", "application/json");
        try (BufferedReader r = new BufferedReader(new InputStreamReader(c.getInputStream(), StandardCharsets.UTF_8))) {
            StringBuilder sb = new StringBuilder();
            String l;
            while ((l = r.readLine()) != null) sb.append(l);
            return sb.toString();
        } finally {
            c.disconnect();
        }
    }

    /** «KZ» → 🇰🇿 (флаг из двух региональных символов Unicode). */
    static String flagEmoji(String cc) {
        if (cc == null || !cc.matches("[A-Za-z]{2}")) return "";
        cc = cc.toUpperCase();
        int a = 0x1F1E6 + (cc.charAt(0) - 'A');
        int b = 0x1F1E6 + (cc.charAt(1) - 'A');
        return new String(Character.toChars(a)) + new String(Character.toChars(b)) + " ";
    }

    @Override
    protected void onResume() {
        super.onResume();
        BridgeShare.resume(this);
        ui.post(tick);
        showUpdateBar();
        // при открытии (не чаще раза в 10 минут) — сразу видно новую версию
        if (System.currentTimeMillis() - Prefs.get(this).getLong("upd_checked", 0) > 10 * 60 * 1000L)
            Updater.check(this, (v, err) -> showUpdateBar());
        if (getIntent().getBooleanExtra("update", false)) {
            getIntent().removeExtra("update");
            startUpdate();
        }
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
    }

    private TextView updateBar;
    private boolean updating;

    private static String askedFor = ""; // о какой версии уже спросили (до перезапуска приложения)

    private void showUpdateBar() {
        String v = Updater.available(this);
        if (updating) return;
        if (v == null) {
            updateBar.setVisibility(android.view.View.GONE);
        } else {
            updateBar.setText("Доступно обновление " + v + " — обновить");
            updateBar.setVisibility(android.view.View.VISIBLE);
            if (!v.equals(askedFor)) {
                askedFor = v;
                askUpdate(v);
            }
        }
    }

    /** Окно в приложении: «Доступна версия … — Обновить / Позже». */
    void askUpdate(String v) {
        new AlertDialog.Builder(this)
                .setTitle("Доступно обновление")
                .setMessage("Вышла версия " + v + " (у вас " + BuildConfig.VERSION_NAME + ").\n\nОбновить сейчас? "
                        + "Если не обновить, через сутки программа обновится сама.")
                .setPositiveButton("Обновить", (d, w) -> startUpdate())
                .setNegativeButton("Позже", null)
                .show();
    }

    private void startUpdate() {
        if (Updater.available(this) == null || updating) return;
        updating = true;
        updateBar.setVisibility(android.view.View.VISIBLE);
        updateBar.setText("Скачиваю обновление…");
        Updater.install(this, t -> {
            if (t.isEmpty() || t.startsWith("Не удалось")) {
                updating = false;
                if (!t.isEmpty()) Toast.makeText(this, t, Toast.LENGTH_LONG).show();
                showUpdateBar();
            } else {
                updateBar.setText(t);
            }
        });
    }

    @Override
    protected void onPause() {
        super.onPause();
        BridgeShare.pause(this);
        ui.removeCallbacks(tick);
    }
}

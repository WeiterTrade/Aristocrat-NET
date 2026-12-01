package org.obhod.app;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.net.VpnService;
import android.os.Build;

/**
 * 1) Итог установки обновления: система просит подтверждения — показать её окно (или, если
 *    обновление ставилось само в фоне, оставить уведомление); ошибка — в журнал.
 * 2) Приложение обновилось — снова включить обход, если он работал до обновления
 *    (при установке система останавливает приложение, и VPN выключается).
 */
public class UpdateReceiver extends BroadcastReceiver {
    static final String ACTION_RESULT = "org.obhod.app.UPDATE_RESULT";

    @Override
    public void onReceive(Context c, Intent i) {
        if (Intent.ACTION_MY_PACKAGE_REPLACED.equals(i.getAction())) {
            // Обновление поставило само приложение — дальше Android 12+ не будет спрашивать подтверждения.
            if (Prefs.get(c).getBoolean("upd_session", false))
                Prefs.get(c).edit().putBoolean("upd_trusted", true).putBoolean("upd_session", false).apply();
            if (Prefs.get(c).getBoolean("running", false) && VpnService.prepare(c) == null) {
                Intent s = new Intent(c, ObhodVpnService.class);
                try {
                    if (Build.VERSION.SDK_INT >= 26) c.startForegroundService(s);
                    else c.startService(s);
                } catch (Exception e) {
                    ObhodVpnService.log("После обновления не удалось включить обход: " + e.getMessage());
                }
            }
            return;
        }
        if (!ACTION_RESULT.equals(i.getAction())) return;
        int st = i.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        if (st == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent confirm = i.getParcelableExtra(Intent.EXTRA_INTENT);
            if (confirm == null) return;
            if (Prefs.get(c).getBoolean("upd_silent", false)) {
                ObhodVpnService.log("Автообновление: Android просит подтвердить установку — нажмите «Обновить» в приложении");
                return;
            }
            confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            try {
                c.startActivity(confirm);
            } catch (Exception e) {
                ObhodVpnService.log("Обновление: не удалось открыть подтверждение: " + e.getMessage());
            }
        } else if (st != PackageInstaller.STATUS_SUCCESS) {
            ObhodVpnService.log("Обновление не установлено: " + i.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE));
        }
    }
}

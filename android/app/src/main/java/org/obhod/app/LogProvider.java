package org.obhod.app;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileNotFoundException;

/**
 * Отдаёт файл журнала другому приложению (Telegram и т. п.) по кнопке «Отправить».
 * Только файлы из папки cache/logs (и скачанное обновление из cache/updates — для установки),
 * только чтение и только по выданному разрешению.
 */
public class LogProvider extends ContentProvider {
    static String authority(android.content.Context c) {
        return c.getPackageName() + ".logs";
    }

    static Uri uriFor(android.content.Context c, File f) {
        return Uri.parse("content://" + authority(c) + "/" + Uri.encode(f.getName()));
    }

    /** Скачанное обновление (cache/updates) — для системной установки. */
    static Uri updateUri(android.content.Context c, File f) {
        return Uri.parse("content://" + authority(c) + "/u/" + Uri.encode(f.getName()));
    }

    private static boolean isUpdate(Uri uri) {
        java.util.List<String> p = uri.getPathSegments();
        return p.size() == 2 && "u".equals(p.get(0));
    }

    private File fileFor(Uri uri) throws FileNotFoundException {
        String name = uri.getLastPathSegment();
        if (name == null || name.contains("/") || name.contains("..")) throw new FileNotFoundException();
        File f = new File(new File(getContext().getCacheDir(), isUpdate(uri) ? "updates" : "logs"), name);
        if (!f.isFile()) throw new FileNotFoundException(name);
        return f;
    }

    @Override
    public boolean onCreate() {
        return true;
    }

    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        return ParcelFileDescriptor.open(fileFor(uri), ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sort) {
        try {
            File f = fileFor(uri);
            MatrixCursor c = new MatrixCursor(new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
            c.addRow(new Object[]{f.getName(), f.length()});
            return c;
        } catch (FileNotFoundException e) {
            return null;
        }
    }

    @Override
    public String getType(Uri uri) {
        if (isUpdate(uri)) return "application/vnd.android.package-archive";
        return "text/plain";
    }

    @Override
    public Uri insert(Uri uri, ContentValues values) {
        return null;
    }

    @Override
    public int delete(Uri uri, String selection, String[] args) {
        return 0;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection, String[] args) {
        return 0;
    }
}

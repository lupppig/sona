package io.github.lupppig.sona.helper;

import android.content.Context;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * The apps a user can open, as the shell user sees them, which is all of
 * them. Labels are slow to load, so they are kept until an app changes.
 */
final class Apps {
    static final class App {
        final String pkg, label;
        final int uid;
        final boolean likely;

        App(String pkg, String label, int uid, boolean likely) {
            this.pkg = pkg;
            this.label = label;
            this.uid = uid;
            this.likely = likely;
        }
    }

    private final PackageManager pm;
    private final Map<String, String> labels = new HashMap<>(); // by package and lastUpdateTime

    Apps(Context context) {
        pm = context.getPackageManager();
    }

    List<App> list() {
        Set<String> launchable = new LinkedHashSet<>();
        for (ResolveInfo r : pm.queryIntentActivities(
                new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)) {
            launchable.add(r.activityInfo.packageName);
        }
        // Media players offer a MediaBrowserService, for headphone controls
        // and Android Auto.
        Set<String> players = new HashSet<>();
        for (ResolveInfo r : pm.queryIntentServices(new Intent("android.media.browse.MediaBrowserService"), 0)) {
            players.add(r.serviceInfo.packageName);
        }
        List<App> out = new ArrayList<>();
        for (String pkg : launchable) {
            PackageInfo info;
            try {
                info = pm.getPackageInfo(pkg, 0);
            } catch (PackageManager.NameNotFoundException e) {
                continue; // uninstalled meanwhile
            }
            ApplicationInfo a = info.applicationInfo;
            if (a == null) continue;
            String key = pkg + "@" + info.lastUpdateTime;
            String label = labels.get(key);
            if (label == null) {
                label = pm.getApplicationLabel(a).toString();
                labels.put(key, label);
            }
            boolean likely = players.contains(pkg) || a.category == ApplicationInfo.CATEGORY_AUDIO
                    || a.category == ApplicationInfo.CATEGORY_VIDEO || a.category == ApplicationInfo.CATEGORY_GAME;
            out.add(new App(pkg, label, a.uid, likely));
        }
        return out;
    }

    /** The UID of pkg, or -1 if it isn't installed. */
    int uid(String pkg) {
        try {
            return pm.getApplicationInfo(pkg, 0).uid;
        } catch (PackageManager.NameNotFoundException e) {
            return -1;
        }
    }
}

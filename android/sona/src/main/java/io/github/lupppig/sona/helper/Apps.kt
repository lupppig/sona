package io.github.lupppig.sona.helper

import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager

/**
 * The apps a user can open, as the shell user sees them, which is all of
 * them. Labels are slow to load, so they are kept until an app changes.
 */
internal class Apps(context: Context) {
    data class App(val pkg: String, val label: String, val uid: Int, val likely: Boolean)

    private val pm: PackageManager = context.packageManager
    private val labels = mutableMapOf<String, Pair<Long, String>>() // by package: (lastUpdateTime, label)

    fun list(): List<App> {
        val launchable = pm.queryIntentActivities(
            Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0,
        ).map { it.activityInfo.packageName }.distinct()
        // Media players offer a MediaBrowserService, for headphone controls
        // and Android Auto.
        val players = pm.queryIntentServices(Intent("android.media.browse.MediaBrowserService"), 0)
            .map { it.serviceInfo.packageName }.toSet()
        return launchable.mapNotNull { pkg ->
            val info = try {
                pm.getPackageInfo(pkg, 0)
            } catch (_: PackageManager.NameNotFoundException) {
                return@mapNotNull null // uninstalled meanwhile
            }
            val a = info.applicationInfo ?: return@mapNotNull null
            val label = labels[pkg]?.takeIf { it.first == info.lastUpdateTime }?.second
                ?: pm.getApplicationLabel(a).toString().also { labels[pkg] = info.lastUpdateTime to it }
            val likely = pkg in players || a.category == ApplicationInfo.CATEGORY_AUDIO ||
                a.category == ApplicationInfo.CATEGORY_VIDEO || a.category == ApplicationInfo.CATEGORY_GAME
            App(pkg, label, a.uid, likely)
        }
    }
}

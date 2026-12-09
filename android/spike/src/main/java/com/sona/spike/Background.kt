package com.sona.spike

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.service.quicksettings.TileService

/**
 * The Quick Settings tile: opens the output picker over the app on
 * screen, so the user can move YouTube without leaving it.
 */
class SonaTileService : TileService() {
    override fun onClick() {
        val intent = Intent(this, PickerActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        } else {
            @Suppress("DEPRECATION")
            startActivityAndCollapse(intent)
        }
    }
}

/** A quiet, ongoing notification that opens the output picker. */
object PickerNotification {
    private const val CHANNEL = "picker"
    private const val ID = 1

    fun show(context: Context) {
        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL, "Choose where apps play", NotificationManager.IMPORTANCE_LOW),
        )
        val open = PendingIntent.getActivity(
            context, 0,
            Intent(context, PickerActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE,
        )
        val n = Notification.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_sona)
            .setContentTitle("Sona")
            .setContentText("Tap to choose where apps play")
            .setContentIntent(open)
            .setOngoing(true)
            .build()
        nm.notify(ID, n)
    }
}

package io.github.lupppig.sona

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.RemoteInput
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.provider.Settings
import android.util.Log
import io.github.lupppig.sona.mobile.Mobile
import kotlin.concurrent.thread

/**
 * Starting the helper on the phone itself, through Wireless debugging,
 * without a computer. The user pairs once, typing the code Android shows
 * into Sona's notification; from then on [startHelper] starts the helper,
 * and after a reboot the library does it by itself once the phone is on
 * Wi-Fi. The protocol is Go, in android/wireless.
 */
object SonaWireless {
    private const val TAG = "Sona"

    private fun ready(context: Context) {
        Mobile.setPortFinder(NsdPorts(context.applicationContext))
    }

    /** Whether the app has paired with the phone's Wireless debugging. */
    @JvmStatic
    fun isPaired(context: Context): Boolean = Mobile.wirelessPaired(Sona.dir(context))

    /**
     * Pairs with the code "Pair device with pairing code" shows, while it
     * shows it. Blocks: call it off the main thread. Errors start with one
     * of Mobile's ErrWirelessOff, ErrNoDialog or ErrWrongCode codes.
     */
    @JvmStatic
    fun pair(context: Context, code: String) {
        ready(context)
        Mobile.pairWireless(Sona.dir(context), code)
    }

    /**
     * Starts the helper through Wireless debugging, turning it on first
     * if the app may. Blocks for up to half a minute: call it off the
     * main thread.
     */
    @JvmStatic
    fun startHelper(context: Context) {
        if (turnOnWirelessDebugging(context)) {
            // Android takes a moment to start listening and advertise it.
            Thread.sleep(1500)
        }
        ready(context)
        Mobile.startHelperWireless(Sona.dir(context), context.packageName)
    }

    /**
     * Turns Wireless debugging on, which Android turns off at every
     * reboot. Needs WRITE_SECURE_SETTINGS, which the helper grants the
     * app the first time it starts. Returns whether it turned it on.
     */
    @JvmStatic
    fun turnOnWirelessDebugging(context: Context): Boolean {
        if (context.checkSelfPermission(Manifest.permission.WRITE_SECURE_SETTINGS) != PackageManager.PERMISSION_GRANTED) {
            return false
        }
        val cr = context.contentResolver
        if (Settings.Global.getInt(cr, "adb_wifi_enabled", 0) == 1) return false
        Settings.Global.putInt(cr, "adb_wifi_enabled", 1)
        Log.i(TAG, "turned Wireless debugging on")
        return true
    }

    /** Opens the Developer options screen, where Wireless debugging is. */
    @JvmStatic
    fun openDeveloperOptions(context: Context) {
        context.startActivity(
            // Fresh, not wherever Settings was left.
            Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK),
        )
    }

    // --- The pairing notification -------------------------------------------

    internal const val CHANNEL = "sona-setup"
    internal const val NOTIFICATION = 0x50a1
    internal const val KEY_CODE = "code"

    /**
     * Shows a notification the user can type the pairing code into
     * without leaving Settings, then pairs and starts the helper when
     * they do, reporting the outcome in the same notification. Needs
     * POST_NOTIFICATIONS, which the app asks for.
     */
    @JvmStatic
    fun askForPairingCode(context: Context) =
        notify(context, "Pair Sona with this phone", "In Wireless debugging, tap Pair device with pairing code, then enter the code here.", askCode = true)

    internal fun notify(context: Context, title: String, text: String, askCode: Boolean = false) {
        context.getSystemService(NotificationManager::class.java).notify(NOTIFICATION, build(context, title, text, askCode))
    }

    internal fun build(context: Context, title: String, text: String, askCode: Boolean = false): Notification {
        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CHANNEL, "Setting up Sona", NotificationManager.IMPORTANCE_HIGH))
        val b = Notification.Builder(context, CHANNEL)
            // Its own group, so it isn't folded under the app's others
            // with its code field hidden.
            .setGroup(CHANNEL)
            .setSmallIcon(android.R.drawable.stat_sys_data_bluetooth)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setOnlyAlertOnce(true)
        if (askCode) {
            val reply = PendingIntent.getBroadcast(
                context, 0,
                Intent(context, PairingReceiver::class.java),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE,
            )
            val input = RemoteInput.Builder(KEY_CODE).setLabel("Pairing code").build()
            b.addAction(Notification.Action.Builder(null, "Enter code", reply).addRemoteInput(input).build())
            b.setOngoing(true)
        } else {
            b.setAutoCancel(true)
        }
        return b.build()
    }

    // --- After a reboot ------------------------------------------------------

    private const val JOB = 0x50a2

    /**
     * Starts the helper once the phone is on Wi-Fi, if the app has paired
     * and the helper isn't running. Called after a reboot; apps may call
     * it when they open.
     */
    @JvmStatic
    fun startWhenOnWifi(context: Context) {
        if (!isPaired(context)) return
        val job = JobInfo.Builder(JOB, ComponentName(context, StartJob::class.java))
            .setRequiredNetworkType(JobInfo.NETWORK_TYPE_UNMETERED)
            .build()
        context.getSystemService(JobScheduler::class.java).schedule(job)
    }
}

/** Receives the pairing code typed into the notification. */
internal class PairingReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val code = RemoteInput.getResultsFromIntent(intent)?.getCharSequence(SonaWireless.KEY_CODE)?.toString() ?: return
        // A foreground service: phones freeze apps working in the
        // background (Infinix did, mid-pairing). The notification's reply
        // lets the app start one.
        context.startForegroundService(Intent(context, SetupService::class.java).putExtra(SonaWireless.KEY_CODE, code))
    }
}

/** Pairs with the code it is given, then starts the helper, in the foreground. */
internal class SetupService : android.app.Service() {
    override fun onBind(intent: Intent?) = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val code = intent?.getStringExtra(SonaWireless.KEY_CODE)
        val n = SonaWireless.build(this, "Pairing…", "Pairing Sona with this phone.")
        if (android.os.Build.VERSION.SDK_INT >= 34) {
            startForeground(SonaWireless.NOTIFICATION, n, android.content.pm.ServiceInfo.FOREGROUND_SERVICE_TYPE_SHORT_SERVICE)
        } else {
            startForeground(SonaWireless.NOTIFICATION, n)
        }
        thread(name = "sona-setup") {
            val (title, text, again) = setUp(code)
            stopForeground(STOP_FOREGROUND_DETACH)
            SonaWireless.notify(this, title, text, askCode = again)
            stopSelf(startId)
        }
        return START_NOT_STICKY
    }

    override fun onTimeout(startId: Int, fgsType: Int) = stopSelf(startId)

    private fun setUp(code: String?): Triple<String, String, Boolean> {
        try {
            if (code != null) {
                Log.i("Sona", "pairing")
                SonaWireless.pair(this, code)
                SonaWireless.notify(this, "Starting Sona…", "Paired. Starting Sona's helper.")
            }
            SonaWireless.startHelper(this)
            return Triple("Sona is ready", "Sona will start by itself after a restart, once the phone is on Wi-Fi.", false)
        } catch (e: Exception) {
            Log.w("Sona", "setting up failed", e)
            val msg = e.message ?: e.toString()
            val detail = msg.substringAfter(": ")
            return when {
                msg.startsWith(Mobile.ErrWrongCode) ->
                    Triple("Wrong code", "Check the code and enter it again, while the pairing dialog is open.", true)
                msg.startsWith(Mobile.ErrNoDialog) ->
                    Triple("Open the pairing dialog", "In Wireless debugging, tap Pair device with pairing code, then enter the code here. ($detail)", true)
                msg.startsWith(Mobile.ErrWirelessOff) ->
                    Triple("Turn on Wireless debugging", "Connect to Wi-Fi and turn on Wireless debugging in Developer options, then enter the code here.", true)
                else -> Triple("Setup failed", detail, true)
            }
        }
    }
}

/** Starts the helper after a reboot. */
internal class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_BOOT_COMPLETED) SonaWireless.startWhenOnWifi(context)
    }
}

/** Runs once the phone is on Wi-Fi: turns on Wireless debugging and starts the helper. */
internal class StartJob : JobService() {
    override fun onStartJob(params: JobParameters): Boolean {
        thread(name = "sona-start") {
            var retry = false
            try {
                val router = Sona.router(this)
                val running = try { router.helperRunning() } finally { router.close() }
                if (!running) {
                    SonaWireless.startHelper(this)
                    Log.i("Sona", "started the helper through Wireless debugging")
                }
            } catch (e: Exception) {
                Log.w("Sona", "starting the helper failed", e)
                val msg = e.message ?: ""
                if (msg.startsWith(Mobile.ErrNotPaired)) {
                    SonaWireless.notify(this, "Pair Sona again", "This phone no longer accepts Sona. Pair it again from Sona.")
                } else {
                    retry = true
                }
            }
            jobFinished(params, retry)
        }
        return true
    }

    override fun onStopJob(params: JobParameters) = true
}

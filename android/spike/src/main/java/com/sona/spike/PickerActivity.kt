package com.sona.spike

import android.app.Activity
import android.graphics.Typeface
import android.os.Bundle
import android.util.Log
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import io.github.lupppig.sona.Sona
import io.github.lupppig.sona.mobile.Listener
import io.github.lupppig.sona.mobile.Router
import io.github.lupppig.sona.mobile.Subscription
import java.util.concurrent.Executors

/**
 * The output picker, opened from the Quick Settings tile or the
 * notification. It is a dialog over whatever is on screen, so the app
 * the user is in (YouTube, which stops playing when it is hidden) stays
 * visible and keeps playing. Choosing for an app that is playing closes
 * it, back to that app; choosing ahead for others keeps it open.
 */
class PickerActivity : Activity() {
    private lateinit var router: Router
    private lateinit var appList: AppList
    private lateinit var list: LinearLayout
    private val worker = Executors.newSingleThreadExecutor()
    private var subscription: Subscription? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        router = Sona.router(this)
        appList = AppList(this, router, worker) { if (it.playing) finish() else load() }
        list = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(40, 32, 40, 24)
        }
        list.addView(TextView(this).apply {
            text = "Where should it play?"
            textSize = 18f
            setTypeface(null, Typeface.BOLD)
        })
        list.addView(TextView(this).apply { text = "Loading…" })
        setContentView(ScrollView(this).apply { addView(list) }, LinearLayout.LayoutParams(MATCH_PARENT, WRAP_CONTENT))
    }

    override fun onStart() {
        super.onStart()
        subscription = router.listen(object : Listener {
            override fun changed() = runOnUiThread { if (Faders.held == 0) load() }
        })
        load()
    }

    override fun onStop() {
        subscription?.stop()
        super.onStop()
    }

    override fun onDestroy() {
        router.close()
        worker.shutdown()
        super.onDestroy()
    }

    private fun load(): Unit = worker.execute {
        if (!router.helperRunning()) {
            runOnUiThread { message("Sona's helper isn't running. Start it from the PC with make android-spike.") }
            return@execute
        }
        try {
            val apps = router.apps().toList()
            val devices = router.devices().toList()
            runOnUiThread {
                clear()
                appList.show(list, apps, devices)
            }
        } catch (e: Exception) {
            Log.e("SonaSpike", "the picker couldn't list apps", e)
            runOnUiThread { message("Couldn't list apps: ${e.message}") }
        }
    }

    private fun clear() = list.removeViews(1, list.childCount - 1)

    private fun message(text: String) {
        clear()
        list.addView(TextView(this).apply { this.text = text })
    }
}

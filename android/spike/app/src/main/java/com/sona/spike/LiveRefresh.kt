package com.sona.spike

import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioManager
import android.media.AudioPlaybackConfiguration
import android.os.Handler
import android.os.Looper

/**
 * Calls refresh when outputs connect or disconnect, or an app starts or
 * stops playing, so screens stay current without a Refresh button.
 * Playback events reach normal apps anonymised, which is enough to know
 * when to ask the helper again. Bursts of events become one refresh.
 */
class LiveRefresh(private val am: AudioManager, private val refresh: () -> Unit) {
    private val handler = Handler(Looper.getMainLooper())
    private val run: Runnable = Runnable {
        // Rebuilding the screen would end a fader's drag: wait for it.
        if (Faders.held > 0) handler.postDelayed(run, 400) else refresh()
    }

    private val devices = object : AudioDeviceCallback() {
        override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>) = soon()
        override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>) = soon()
    }
    private val playback = object : AudioManager.AudioPlaybackCallback() {
        override fun onPlaybackConfigChanged(configs: MutableList<AudioPlaybackConfiguration>) = soon()
    }

    private fun soon() {
        handler.removeCallbacks(run)
        handler.postDelayed(run, 400)
    }

    fun start() {
        am.registerAudioDeviceCallback(devices, handler)
        am.registerAudioPlaybackCallback(playback, handler)
    }

    fun stop() {
        handler.removeCallbacks(run)
        am.unregisterAudioDeviceCallback(devices)
        am.unregisterAudioPlaybackCallback(playback)
    }
}

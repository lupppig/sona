package io.github.lupppig.sona

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.util.Log
import io.github.lupppig.sona.mobile.PortFinder
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Finds Wireless debugging's services with Android's NsdManager: the
 * pairing service is advertised by Android's own responder, which
 * answers only by multicast, where Go's query may not hear it.
 */
internal class NsdPorts(context: Context) : PortFinder {
    private val nsd = context.getSystemService(NsdManager::class.java)

    override fun find(service: String): String {
        val addrs = mutableSetOf<String>()
        val found = mutableListOf<NsdServiceInfo>()
        val first = CountDownLatch(1)
        val listener = object : NsdManager.DiscoveryListener {
            override fun onServiceFound(info: NsdServiceInfo) {
                synchronized(found) { found += info }
                first.countDown()
            }
            override fun onServiceLost(info: NsdServiceInfo) {}
            override fun onDiscoveryStarted(type: String) {}
            override fun onDiscoveryStopped(type: String) {}
            override fun onStartDiscoveryFailed(type: String, code: Int) { first.countDown() }
            override fun onStopDiscoveryFailed(type: String, code: Int) {}
        }
        Log.i("Sona", "looking for $service")
        try {
            nsd.discoverServices(service, NsdManager.PROTOCOL_DNS_SD, listener)
            first.await(3, TimeUnit.SECONDS)
            Thread.sleep(300) // others answer at about the same time
        } finally {
            runCatching { nsd.stopServiceDiscovery(listener) }
        }
        Log.i("Sona", "found ${found.size} of $service; resolving")
        for (info in synchronized(found) { found.toList() }) {
            addrs += resolve(info)
        }
        Log.i("Sona", "$service at $addrs")
        return addrs.joinToString(",")
    }

    /** The service's addresses, as host:port. */
    private fun resolve(info: NsdServiceInfo): List<String> {
        var out = emptyList<String>()
        val done = CountDownLatch(1)
        val callback = object : NsdManager.ServiceInfoCallback {
            override fun onServiceInfoCallbackRegistrationFailed(code: Int) { done.countDown() }
            override fun onServiceUpdated(resolved: NsdServiceInfo) {
                out = resolved.hostAddresses.map { java.net.InetSocketAddress(it, resolved.port).let { a -> "${hostString(a)}:${a.port}" } }
                done.countDown()
            }
            override fun onServiceLost() { done.countDown() }
            override fun onServiceInfoCallbackUnregistered() {}
        }
        // Callbacks run on NsdManager's own thread. It still calls after
        // unregistering, so the executor must outlive this call: one shut
        // down here crashed the app.
        nsd.registerServiceInfoCallback(info, Runnable::run, callback)
        try {
            done.await(3, TimeUnit.SECONDS)
        } finally {
            runCatching { nsd.unregisterServiceInfoCallback(callback) }
        }
        return out
    }

    private fun hostString(a: java.net.InetSocketAddress): String {
        val h = a.address.hostAddress ?: return a.hostString
        return if (':' in h) "[${h.substringBefore('%')}]" else h
    }
}

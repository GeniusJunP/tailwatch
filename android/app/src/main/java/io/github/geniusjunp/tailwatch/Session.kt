package io.github.geniusjunp.tailwatch

import android.annotation.SuppressLint
import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Handler
import android.os.PowerManager
import android.util.Log
import io.github.geniusjunp.tailwatch.tsbridge.Tsbridge
import java.io.File
import java.net.Inet4Address

/**
 * One bridge session: the Go bridge, a partial wake lock, and network tracking.
 * Created by [start] and ended by [close]; every method runs on [handler]'s thread.
 */
class Session private constructor(
    context: Context,
    private val handler: Handler,
    val hostname: String,
) {
    private val cm = context.getSystemService(ConnectivityManager::class.java)
    private val wakeLock = context.getSystemService(PowerManager::class.java)
        .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "$TAG:session")
        .apply { setReferenceCounted(false) }
    private val registeredCallbacks = mutableListOf<ConnectivityManager.NetworkCallback>()
    private var wifiNetwork: Network? = null
    private var defaultNetwork: Network? = null

    // Requesting Wi-Fi makes Wear OS bring it up instead of staying on the Bluetooth
    // proxy; the process is bound to it while available.
    private val wifiCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            wifiNetwork = network
            cm.bindProcessToNetwork(network)
            publishNetwork()
        }

        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            if (network == wifiNetwork) publishNetwork()
        }

        override fun onLost(network: Network) {
            if (network != wifiNetwork) return
            wifiNetwork = null
            cm.bindProcessToNetwork(null)
            publishNetwork()
        }
    }

    private val defaultCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            defaultNetwork = network
            publishNetwork()
        }

        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            if (network == defaultNetwork) publishNetwork()
        }

        override fun onLost(network: Network) {
            if (network != defaultNetwork) return
            defaultNetwork = null
            publishNetwork()
        }
    }

    // The session lasts until the user stops it, so the wake lock has no timeout.
    @SuppressLint("WakelockTimeout")
    private fun open() {
        wakeLock.acquire()
        cm.registerDefaultNetworkCallback(defaultCallback, handler)
        registeredCallbacks += defaultCallback
        val wifi = NetworkRequest.Builder()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .build()
        cm.requestNetwork(wifi, wifiCallback, handler)
        registeredCallbacks += wifiCallback
    }

    fun close() {
        // Callbacks already queued on handler are dropped by ConnectivityManager once unregistered.
        registeredCallbacks.forEach(cm::unregisterNetworkCallback)
        registeredCallbacks.clear()
        if (wifiNetwork != null) cm.bindProcessToNetwork(null)
        try {
            Tsbridge.stop()
        } catch (e: Exception) {
            Log.e(TAG, "Bridge stop failed", e)
        }
        if (wakeLock.isHeld) wakeLock.release()
    }

    private fun publishNetwork() {
        val lp = (wifiNetwork ?: defaultNetwork)?.let(cm::getLinkProperties)
        val gateway = lp?.routes
            ?.firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }
            ?.gateway?.hostAddress
        Tsbridge.networkChanged(lp?.interfaceName.orEmpty(), gateway.orEmpty())
    }

    companion object {
        private const val TAG = "Session"

        /** Starts the Go bridge and network tracking; throws if either fails. */
        fun start(context: Context, handler: Handler, hostname: String, authKey: String): Session {
            val stateDir = File(context.filesDir, "tsnet").absolutePath
            Tsbridge.start(stateDir, hostname, authKey, BridgeStatusStore)
            val session = Session(context, handler, hostname)
            try {
                session.open()
            } catch (e: Exception) {
                session.close()
                throw e
            }
            return session
        }
    }
}

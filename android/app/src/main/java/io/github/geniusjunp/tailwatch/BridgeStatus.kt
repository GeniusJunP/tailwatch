package io.github.geniusjunp.tailwatch

import io.github.geniusjunp.tailwatch.tsbridge.Status
import io.github.geniusjunp.tailwatch.tsbridge.StatusListener
import io.github.geniusjunp.tailwatch.tsbridge.Tsbridge
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

data class PeerConn(val peer: String, val path: String)

/** Kotlin copy of a Go `tsbridge.Status` snapshot. */
data class BridgeStatus(
    val state: String,
    val hostname: String = "",
    val tailnet: String = "",
    val endpoint: String = "",
    val ipv6: String = "",
    val homeDerp: String = "",
    val iface: String = "",
    val authUrl: String = "",
    val conns: List<PeerConn> = emptyList(),
    val txBytes: Long = 0,
    val rxBytes: Long = 0,
    val txBitrate: Long = 0,
    val rxBitrate: Long = 0,
    val lastError: String = "",
) {
    /** Whether a bridge session exists (Start succeeded and Stop has not run). */
    val isActive: Boolean
        get() = state != Tsbridge.StateStopped && state != Tsbridge.StateError

    companion object {
        val STOPPED = BridgeStatus(state = Tsbridge.StateStopped)

        fun from(s: Status) = BridgeStatus(
            state = s.state(),
            hostname = s.hostname(),
            tailnet = s.tailnet(),
            endpoint = s.endpoint(),
            ipv6 = s.ipv6(),
            homeDerp = s.homeDERP(),
            iface = s.iface(),
            authUrl = s.authURL(),
            conns = (0 until s.connCount()).map { PeerConn(s.connPeer(it), s.connPath(it)) },
            txBytes = s.txBytes(),
            rxBytes = s.rxBytes(),
            txBitrate = s.txBitrate(),
            rxBitrate = s.rxBitrate(),
            lastError = s.lastError(),
        )
    }
}

/** Process-wide status, written by the Go bridge through [StatusListener]. */
object BridgeStatusStore : StatusListener {
    private val _status = MutableStateFlow(BridgeStatus.STOPPED)
    val status: StateFlow<BridgeStatus> = _status.asStateFlow()

    override fun onStatus(s: Status) {
        _status.value = BridgeStatus.from(s)
    }

    /** Records a start failure raised on the Kotlin side, before or after the Go bridge started. */
    fun onStartFailed(e: Exception) {
        _status.value = BridgeStatus(state = Tsbridge.StateError, lastError = e.message ?: e.toString())
    }
}

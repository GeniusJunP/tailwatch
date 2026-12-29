package io.github.geniusjunp.tailwatch

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.content.edit
import androidx.lifecycle.LifecycleService
import androidx.lifecycle.lifecycleScope
import androidx.wear.ongoing.OngoingActivity
import androidx.wear.ongoing.Status
import io.github.geniusjunp.tailwatch.tsbridge.Tsbridge
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/** Foreground service that owns at most one [Session]. */
class BridgeService : LifecycleService() {
    private val sessionThread = HandlerThread("BridgeSession")
    private lateinit var handler: Handler

    // Accessed only on sessionThread.
    private var session: Session? = null

    // Set on the main thread in onStartCommand so a queued STOP can tell whether a newer START follows it.
    private val latestStartId = AtomicInteger(-1)

    override fun onCreate() {
        super.onCreate()
        sessionThread.start()
        handler = Handler(sessionThread.looper)
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_ID, getString(R.string.app_name), NotificationManager.IMPORTANCE_LOW),
        )
        lifecycleScope.launch {
            BridgeStatusStore.status
                .filter { it.isActive }
                .map { it.notificationContent() }
                .distinctUntilChanged()
                .collect { nm.notify(NOTIFICATION_ID, buildNotification(it)) }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        super.onStartCommand(intent, flags, startId)
        latestStartId.set(startId)
        if (intent?.action == ACTION_STOP) {
            handler.post { stopSession(startId) }
            return START_NOT_STICKY
        }

        val prefs = getSharedPreferences(PREFS_NAME, MODE_PRIVATE)
        val hostname = intent?.getStringExtra(EXTRA_HOSTNAME)?.takeIf { it.isNotBlank() }
            ?: prefs.getString(KEY_HOSTNAME, null)
            ?: Tsbridge.hostnameFromModel(Build.MODEL)
        prefs.edit { putString(KEY_HOSTNAME, hostname) }
        val authKey = intent?.getStringExtra(EXTRA_AUTHKEY).orEmpty()

        // A repeated START keeps the running session, so show its current status rather than "Starting".
        val current = BridgeStatusStore.status.value.takeIf { it.isActive }
        // The specialUse type exists from API 34; older releases take no type for this service.
        val fgsType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }
        startForeground(
            NOTIFICATION_ID,
            buildNotification((current ?: BridgeStatus(state = Tsbridge.StateStarting)).notificationContent()),
            fgsType,
        )
        handler.post { startSession(startId, hostname, authKey) }
        return START_STICKY
    }

    private fun startSession(startId: Int, hostname: String, authKey: String) {
        val current = session
        if (current != null && authKey.isEmpty() && current.hostname == hostname) return
        current?.close()
        session = null
        try {
            session = Session.start(this, handler, hostname, authKey)
        } catch (e: Exception) {
            Log.e(TAG, "Bridge start failed", e)
            BridgeStatusStore.onStartFailed(e)
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelfResult(startId)
        }
    }

    private fun stopSession(stopStartId: Int) {
        if (latestStartId.get() > stopStartId) return
        session?.close()
        session = null
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelfResult(stopStartId)
    }

    /**
     * What the notification and the watch-face Ongoing Activity chip show. Bitrates are left out because they
     * change every second and would re-post the notification each time.
     */
    private data class NotificationContent(val title: String, val text: String, val chip: String, val clients: Int)

    private fun BridgeStatus.notificationContent(): NotificationContent {
        val title = stateLabel()
        val clients = conns.size
        // The watch-face indicator stays badge-sized: icon only, plus the client count while someone is connected.
        val chip = if (clients > 0) clients.toString() else ""
        return NotificationContent(title, endpoint, chip, clients)
    }

    /**
     * Builds the foreground notification with Ongoing Activity data attached, so the bridge shows on the
     * watch face and in Recents and returns to the app in one tap.
     */
    private fun buildNotification(content: NotificationContent): Notification {
        val open = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val builder = NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle(content.title)
            .setContentText(content.text)
            .setSmallIcon(R.drawable.ic_stat_bridge)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setContentIntent(open)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setOngoing(true)
        if (content.clients > 0) {
            builder.setColor(getColor(R.color.connected)).setColorized(true)
        }
        OngoingActivity.Builder(applicationContext, NOTIFICATION_ID, builder)
            .setStaticIcon(R.drawable.ic_stat_bridge)
            .setAnimatedIcon(R.drawable.ic_stat_bridge)
            .setTouchIntent(open)
            // An empty status renders as an icon-only badge; leaving the status unset would instead show
            // the notification text in a full-width chip.
            .setStatus(Status.forPart(Status.TextPart(content.chip)))
            .build()
            .apply(applicationContext)
        return builder.build()
    }

    private fun BridgeStatus.stateLabel(): String = getString(stateLabelRes(state))

    override fun onDestroy() {
        handler.post {
            session?.close()
            session = null
        }
        sessionThread.quitSafely()
        // A status emitted just before Stop may have re-posted the notification after stopForeground.
        getSystemService(NotificationManager::class.java).cancel(NOTIFICATION_ID)
        super.onDestroy()
    }

    companion object {
        private const val TAG = "BridgeService"
        private const val CHANNEL_ID = "adb_tailnet_bridge"
        private const val NOTIFICATION_ID = 1
        private const val PREFS_NAME = "tailwatch"
        private const val KEY_HOSTNAME = "hostname"

        const val ACTION_START = "io.github.geniusjunp.tailwatch.START"
        const val ACTION_STOP = "io.github.geniusjunp.tailwatch.STOP"
        const val EXTRA_HOSTNAME = "hostname"
        const val EXTRA_AUTHKEY = "authkey"

        fun start(context: Context, hostname: String? = null, authKey: String? = null) {
            val i = Intent(context, BridgeService::class.java).apply {
                action = ACTION_START
                if (!hostname.isNullOrBlank()) putExtra(EXTRA_HOSTNAME, hostname)
                if (!authKey.isNullOrBlank()) putExtra(EXTRA_AUTHKEY, authKey)
            }
            context.startForegroundService(i)
        }

        fun stop(context: Context) {
            context.startService(Intent(context, BridgeService::class.java).setAction(ACTION_STOP))
        }
    }
}

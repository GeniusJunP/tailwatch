package io.github.geniusjunp.tailwatch

import android.app.Activity
import android.app.ForegroundServiceStartNotAllowedException
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import android.util.Log

/**
 * ADB-shell-only receiver (guarded by android.permission.DUMP) that supplies the auth key
 * and hostname without typing on the watch. The result is visible in `am broadcast` output.
 */
class ProvisionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != ACTION_PROVISION) return
        val authKey = intent.getStringExtra(BridgeService.EXTRA_AUTHKEY).orEmpty()
        val hostname = intent.getStringExtra(BridgeService.EXTRA_HOSTNAME)
        try {
            BridgeService.start(context, hostname = hostname, authKey = authKey)
            setResultCode(Activity.RESULT_OK)
            setResultData("started")
        } catch (e: IllegalStateException) {
            // ForegroundServiceStartNotAllowedException (API 31+) extends IllegalStateException;
            // catching it directly would not verify on API 30.
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S || e !is ForegroundServiceStartNotAllowedException) {
                throw e
            }
            Log.e(TAG, "Foreground service start not allowed", e)
            setResultCode(Activity.RESULT_CANCELED)
            setResultData("foreground service start not allowed: ${e.message}")
        }
    }

    companion object {
        private const val TAG = "ProvisionReceiver"
        const val ACTION_PROVISION = "io.github.geniusjunp.tailwatch.PROVISION"
    }
}

package dev.mygo

import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.KeyEvent
import android.view.Window
import org.json.JSONObject

/**
 * Intercepts Android hardware volume keys while the reader is active so
 * Volume Up / Volume Down turn pages instead of changing system volume.
 */
class VolumeKeysPlugin : MyGoPlugin {
    private val main = Handler(Looper.getMainLooper())
    private var enabled = false
    private var wrappedWindow: Window? = null
    private var originalCallback: Window.Callback? = null
    private var wrapper: KeyCallback? = null
    private var waiting: PluginReply? = null
    private val pending = ArrayDeque<String>()
    private var lastRepeatAt = 0L

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "setEnabled" -> main.post {
                val on = args.optBoolean("enabled", false)
                enabled = on
                if (on) {
                    attach()
                } else {
                    detach()
                    pending.clear()
                    waiting?.success("")
                    waiting = null
                }
                reply.success(null)
            }
            "next" -> main.post {
                if (!enabled) {
                    reply.success("")
                    return@post
                }
                attach()
                if (pending.isNotEmpty()) {
                    reply.success(pending.removeFirst())
                    return@post
                }
                waiting?.success("")
                waiting = reply
            }
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    private fun attach() {
        val win = PluginHost.activity?.window ?: return
        if (wrappedWindow === win && win.callback === wrapper) return
        detach()
        val base = win.callback ?: return
        val cb = KeyCallback(base)
        wrappedWindow = win
        originalCallback = base
        wrapper = cb
        win.callback = cb
    }

    private fun detach() {
        val win = wrappedWindow
        val base = originalCallback
        if (win != null && base != null && win.callback === wrapper) {
            win.callback = base
        }
        wrappedWindow = null
        originalCallback = null
        wrapper = null
    }

    private fun deliver(key: String) {
        val r = waiting
        if (r != null) {
            waiting = null
            r.success(key)
            return
        }
        if (pending.size < 4) {
            pending.addLast(key)
        }
    }

    private inner class KeyCallback(private val base: Window.Callback) : Window.Callback by base {
        override fun dispatchKeyEvent(event: KeyEvent?): Boolean {
            if (enabled && event != null) {
                val code = event.keyCode
                if (code == KeyEvent.KEYCODE_VOLUME_UP || code == KeyEvent.KEYCODE_VOLUME_DOWN) {
                    if (event.action == KeyEvent.ACTION_DOWN) {
                        val now = SystemClock.uptimeMillis()
                        if (event.repeatCount == 0 || now - lastRepeatAt >= 220L) {
                            lastRepeatAt = now
                            deliver(if (code == KeyEvent.KEYCODE_VOLUME_UP) "up" else "down")
                        }
                    }
                    return true
                }
            }
            return base.dispatchKeyEvent(event)
        }
    }
}

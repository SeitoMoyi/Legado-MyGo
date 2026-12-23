package dev.mygo

import android.graphics.Typeface
import java.io.File
import kotlin.concurrent.thread
import org.json.JSONObject

/**
 * Registers a font by its file, which Android maps into memory. MyGo's own
 * RegisterFont takes the bytes: a CJK font is then copied several times at
 * every start, and Go keeps one copy (24 MB) for good.
 */
class FontsPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        if (method != "register") {
            reply.failure(PluginFailure("NoMethod", method))
            return
        }
        thread {
            try {
                register(args.getString("path"), args.optInt("index", 0), args.getString("family"))
                reply.success(null)
            } catch (e: Exception) {
                reply.failure(PluginFailure("Register", e.toString()))
            }
        }
    }

    private fun register(path: String, index: Int, family: String) {
        val face = Typeface.Builder(File(path)).setTtcIndex(index).build()
            ?: throw IllegalArgumentException("not a font: $path")
        // MyGo has no call for this: its map of registered fonts is private.
        val field = Text::class.java.getDeclaredField("registered")
        field.isAccessible = true
        synchronized(Text) {
            @Suppress("UNCHECKED_CAST")
            val fonts = field.get(Text) as HashMap<String, ArrayList<Typeface>>
            if (family !in fonts) fonts[family] = arrayListOf(face)
        }
    }
}

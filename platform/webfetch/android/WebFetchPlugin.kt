package dev.mygo

import android.net.http.SslError
import android.os.Handler
import android.os.Looper
import android.webkit.*
import org.json.JSONObject
import org.json.JSONTokener

/**
 * Android WebView-based hidden page fetcher aligned with Legado's BackstageWebView.
 * Runs in an isolated offscreen WebView per fetch job with bidirectional CookieManager sync.
 */
class WebFetchPlugin : MyGoPlugin {
    private val main = Handler(Looper.getMainLooper())
    private val jobs = HashMap<String, Job>()

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val jar = CookieManager.getInstance()
        when (method) {
            "fetch" -> Job(args, reply).also { jobs[args.getString("id")] = it }.start()
            "cancel" -> {
                jobs.remove(args.getString("id"))?.cancel()
                reply.success(null)
            }
            "setCookie" -> jar.setCookie(args.getString("url"), args.getString("cookie")) {
                jar.flush()
                reply.success(it)
            }
            "getCookie" -> reply.success(jar.getCookie(args.getString("url")) ?: "")
            "clearCookies" -> jar.removeAllCookies { reply.success(it) }
            "userAgent" -> reply.success(WebSettings.getDefaultUserAgent(PluginHost.context))
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    private inner class Job(val a: JSONObject, val reply: PluginReply) : WebViewClient() {
        private val web = WebView(PluginHost.context)
        private var done = false
        private val source = a.optString("sourceRegex").ifEmpty { null }?.toRegex()
        private val over = a.optString("override").ifEmpty { null }?.toRegex()
        private val js = a.optString("js").ifEmpty { "document.documentElement.outerHTML" }
        private var tries = 0

        fun start() {
            val h = HashMap<String, String>()
            a.optJSONObject("headers")?.let { o ->
                for (k in o.keys()) h[k] = o.getString(k)
            }
            web.settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                blockNetworkImage = a.optBoolean("blockImages")
                mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
                h.entries.firstOrNull { it.key.equals("User-Agent", true) }?.let { userAgentString = it.value }
            }
            web.webViewClient = this
            val html = a.optString("html")
            val url = a.getString("url")
            if (html.isNotEmpty()) {
                web.loadDataWithBaseURL(url, html, "text/html", "utf-8", url)
            } else {
                web.loadUrl(url, h)
            }
        }

        private fun finish(body: String, url: String) {
            if (done) return
            done = true
            val c = CookieManager.getInstance().getCookie(url) ?: ""
            reply.success(JSONObject().put("url", url).put("body", body).put("cookie", c))
            close()
        }

        private fun fail(code: String, m: String) {
            if (!done) {
                done = true
                reply.failure(PluginFailure(code, m))
                close()
            }
        }

        private fun close() {
            jobs.remove(a.getString("id"))
            main.post {
                web.stopLoading()
                web.destroy()
            }
        }

        /** Terminate render process on cancel so an infinite-loop page cannot stall later fetches. */
        fun cancel() {
            if (done) return
            done = true
            if (android.os.Build.VERSION.SDK_INT >= 29) {
                web.webViewRenderProcess?.terminate()
            }
            close()
        }

        override fun shouldOverrideUrlLoading(v: WebView, r: WebResourceRequest): Boolean {
            if (over?.matches(r.url.toString()) == true) {
                finish(r.url.toString(), r.url.toString())
                return true
            }
            return false
        }

        override fun onLoadResource(v: WebView, u: String) {
            if (source?.matches(u) == true) {
                main.post { finish(u, u) }
            }
        }

        override fun onPageFinished(v: WebView, u: String) {
            if (source != null || over != null) return
            main.removeCallbacksAndMessages(this)
            main.postDelayed({ poll(v, u) }, a.optLong("delay"))
        }

        private fun poll(v: WebView, u: String) {
            if (done) return
            v.evaluateJavascript(js) { raw ->
                val s = runCatching { JSONTokener(raw).nextValue() }.getOrNull()
                if (s != null && s != JSONObject.NULL && s.toString().isNotEmpty()) {
                    finish(s.toString(), u)
                } else if (tries++ < 300) {
                    main.postDelayed({ poll(v, u) }, 100)
                } else {
                    fail("Timeout", "脚本一直返回空值")
                }
            }
        }

        override fun onReceivedError(v: WebView, r: WebResourceRequest, e: WebResourceError) {
            if (r.isForMainFrame) fail("Load", "${e.errorCode} ${e.description} ${r.url}")
        }

        override fun onReceivedSslError(v: WebView, h: SslErrorHandler, e: SslError) {
            if (a.optBoolean("allowSsl")) {
                h.proceed()
            } else {
                h.cancel()
                fail("Ssl", e.toString())
            }
        }

        override fun onRenderProcessGone(v: WebView, d: RenderProcessGoneDetail): Boolean {
            fail("Gone", "渲染进程退出")
            return true
        }
    }
}

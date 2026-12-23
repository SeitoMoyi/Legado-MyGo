package dev.mygo

import android.net.http.SslError
import android.os.Handler
import android.os.Looper
import android.webkit.*
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener

/**
 * Android WebView-based hidden page fetcher aligned with Legado's BackstageWebView.
 *
 * Android's CookieManager is process-global. To prevent cross-source cookie leakage
 * (main frame, subresources, and 302 redirects), hidden fetches are serialized in
 * a queue and every job:
 *   1. Clears all cookies from CookieManager before starting.
 *   2. Enables cookies only when the Go caller authorizes them for the source's own
 *      registered domain, disables third-party cookies, and seeds only that source's
 *      cookies before loadUrl/loadDataWithBaseURL.
 *   3. Uses LOAD_NO_CACHE so authenticated responses cannot leak via HTTP disk cache.
 *   4. Reads cookies only if allowed, then wipes CookieManager before replying and
 *      starting the next queued job.
 *
 * A login page that the user sees is an ordinary MyGo web view, which shares that
 * CookieManager. Between loginBegin and loginEnd no job runs, and both wipe it.
 */
class WebFetchPlugin : MyGoPlugin {
    private val main = Handler(Looper.getMainLooper())
    private val jobs = HashMap<String, Job>()
    private val queue = ArrayDeque<Job>()
    private var active: Job? = null
    private var login = false
    private var loginWaiting: PluginReply? = null

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val jar = CookieManager.getInstance()
        when (method) {
            "fetch" -> main.post {
                val job = Job(args, reply)
                jobs[job.id] = job
                queue.addLast(job)
                pump()
            }
            "cancel" -> main.post {
                val id = args.getString("id")
                val job = jobs.remove(id)
                if (job != null) {
                    queue.remove(job)
                    job.cancel()
                }
                reply.success(null)
            }
            "setCookie" -> jar.setCookie(args.getString("url"), args.getString("cookie")) {
                jar.flush()
                reply.success(it)
            }
            "getCookie" -> reply.success(jar.getCookie(args.getString("url")) ?: "")
            "clearCookies" -> jar.removeAllCookies {
                jar.flush()
                reply.success(it)
            }
            "loginBegin" -> main.post {
                if (login || loginWaiting != null) {
                    reply.failure(PluginFailure("Busy", "已有一个登录页面打开"))
                } else {
                    loginWaiting = reply
                    pump()
                }
            }
            "loginCookies" -> main.post {
                jar.flush()
                val out = JSONArray()
                for (u in parseStringList(args.optJSONArray("urls"))) out.put(jar.getCookie(u) ?: "")
                reply.success(out)
            }
            "loginSetCookies" -> main.post {
                val url = args.getString("url")
                val domain = args.optString("domain")
                val secure = if (url.startsWith("https:", true)) "; Secure" else ""
                val cookies = parseStringList(args.optJSONArray("cookies"))
                fun seed(index: Int) {
                    if (index >= cookies.size) {
                        jar.flush()
                        reply.success(null)
                        return
                    }
                    val value = if (domain.isEmpty()) cookies[index] else "${cookies[index]}; Domain=$domain; Path=/$secure"
                    jar.setCookie(url, value) { seed(index + 1) }
                }
                seed(0)
            }
            "loginEnd" -> main.post {
                loginWaiting?.failure(PluginFailure("Canceled", "登录已取消"))
                loginWaiting = null
                if (!login) {
                    reply.success(null)
                } else {
                    wipe {
                        login = false
                        reply.success(null)
                        pump()
                    }
                }
            }
            "userAgent" -> reply.success(WebSettings.getDefaultUserAgent(PluginHost.context))
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    /** Drops all that a page of a login may have left. */
    private fun wipe(then: () -> Unit) {
        WebStorage.getInstance().deleteAllData()
        WebView(PluginHost.context).apply {
            clearCache(true)
            destroy()
        }
        val jar = CookieManager.getInstance()
        jar.removeAllCookies {
            jar.flush()
            then()
        }
    }

    /** Clears cookies and storage before a login starts without creating a throwaway WebView. */
    private fun prepareLogin(then: () -> Unit) {
        WebStorage.getInstance().deleteAllData()
        val jar = CookieManager.getInstance()
        jar.removeAllCookies {
            jar.setAcceptCookie(true)
            then()
        }
    }

    private fun pump() {
        if (active != null || login) return
        loginWaiting?.let { reply ->
            loginWaiting = null
            login = true
            prepareLogin {
                reply.success(null)
            }
            return
        }
        while (queue.isNotEmpty()) {
            val next = queue.removeFirst()
            if (!next.isDone()) {
                active = next
                next.start()
                return
            }
        }
    }

    private fun onJobFinished(job: Job) {
        jobs.remove(job.id)
        if (active === job) {
            active = null
            pump()
        }
    }

    private inner class Job(val a: JSONObject, val reply: PluginReply) : WebViewClient() {
        val id: String = a.getString("id")
        private var web: WebView? = null
        private var done = false
        private var cleaned = false
        private val source = a.optString("sourceRegex").ifEmpty { null }?.toRegex()
        private val over = a.optString("override").ifEmpty { null }?.toRegex()
        private val js = a.optString("js").ifEmpty { "document.documentElement.outerHTML" }
        private val allowCookies = a.optBoolean("allowCookies", false)
        private val seedCookies: List<String> = parseStringList(a.optJSONArray("cookies"))
        private val cookieURL: String = a.optString("cookieUrl").ifEmpty { a.getString("url") }
        private var tries = 0

        fun isDone(): Boolean = done

        fun start() {
            if (done) {
                onJobFinished(this)
                return
            }
            val jar = CookieManager.getInstance()
            // Always start from a completely clean CookieManager so no previous
            // source's cookies can leak into main-frame, subresource, or redirect requests.
            jar.removeAllCookies {
                jar.flush()
                if (done) {
                    onJobFinished(this)
                    return@removeAllCookies
                }
                jar.setAcceptCookie(allowCookies)
                if (allowCookies && seedCookies.isNotEmpty()) {
                    seedCookieList(jar, cookieURL, seedCookies, 0) {
                        if (done) {
                            onJobFinished(this)
                            return@seedCookieList
                        }
                        jar.flush()
                        launchWebView(jar)
                    }
                } else {
                    launchWebView(jar)
                }
            }
        }

        private fun seedCookieList(
            jar: CookieManager,
            url: String,
            items: List<String>,
            index: Int,
            onDone: () -> Unit
        ) {
            if (index >= items.size || done) {
                onDone()
                return
            }
            jar.setCookie(url, items[index]) {
                seedCookieList(jar, url, items, index + 1, onDone)
            }
        }

        private fun launchWebView(jar: CookieManager) {
            val w = WebView(PluginHost.context)
            web = w
            val h = HashMap<String, String>()
            a.optJSONObject("headers")?.let { o ->
                for (k in o.keys()) h[k] = o.getString(k)
            }
            w.settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                blockNetworkImage = a.optBoolean("blockImages")
                mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
                cacheMode = WebSettings.LOAD_NO_CACHE
                h.entries.firstOrNull { it.key.equals("User-Agent", true) }?.let { userAgentString = it.value }
            }
            // Never attach third-party cookies on subresources.
            jar.setAcceptThirdPartyCookies(w, false)
            w.webViewClient = this
            val html = a.optString("html")
            val url = a.getString("url")
            if (html.isNotEmpty()) {
                w.loadDataWithBaseURL(url, html, "text/html", "utf-8", url)
            } else {
                w.loadUrl(url, h)
            }
        }

        private fun finish(body: String, url: String) {
            if (done) return
            done = true
            val jar = CookieManager.getInstance()
            val c = if (allowCookies) (jar.getCookie(url) ?: "") else ""
            val payload = JSONObject().put("url", url).put("body", body).put("cookie", c)
            cleanupAndAdvance { reply.success(payload) }
        }

        private fun fail(code: String, m: String) {
            if (done) return
            done = true
            cleanupAndAdvance { reply.failure(PluginFailure(code, m)) }
        }

        private fun cleanupAndAdvance(afterClean: (() -> Unit)?) {
            if (cleaned) return
            cleaned = true
            main.removeCallbacksAndMessages(this)
            val w = web
            web = null
            if (w != null) {
                w.stopLoading()
                w.destroy()
            }
            val jar = CookieManager.getInstance()
            jar.removeAllCookies {
                jar.flush()
                afterClean?.invoke()
                onJobFinished(this)
            }
        }

        /** Terminate render process on cancel so an infinite-loop page cannot stall later fetches. */
        fun cancel() {
            if (done) return
            done = true
            val w = web
            if (w != null && android.os.Build.VERSION.SDK_INT >= 29) {
                w.webViewRenderProcess?.terminate()
            }
            if (active === this) {
                cleanupAndAdvance(null)
            } else {
                onJobFinished(this)
            }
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
            main.removeCallbacksAndMessages(this)
            if (source != null || over != null) {
                // The script only starts what is waited for, such as playback.
                if (a.optString("js").isNotEmpty()) {
                    main.postDelayed({ if (!done) v.evaluateJavascript(js, null) }, this, a.optLong("delay"))
                }
                return
            }
            main.postDelayed({ poll(v, u) }, this, a.optLong("delay"))
        }

        private fun poll(v: WebView, u: String) {
            if (done) return
            v.evaluateJavascript(js) { raw ->
                val s = runCatching { JSONTokener(raw).nextValue() }.getOrNull()
                if (s != null && s != JSONObject.NULL && s.toString().isNotEmpty()) {
                    finish(s.toString(), u)
                } else if (tries++ < 300) {
                    main.postDelayed({ poll(v, u) }, this, 100)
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

    companion object {
        private fun parseStringList(arr: JSONArray?): List<String> {
            if (arr == null || arr.length() == 0) return emptyList()
            val out = ArrayList<String>(arr.length())
            for (i in 0 until arr.length()) {
                val s = arr.optString(i).trim()
                if (s.isNotEmpty()) out.add(s)
            }
            return out
        }
    }
}

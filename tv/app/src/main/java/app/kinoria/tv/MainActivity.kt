package app.kinoria.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.media.MediaCodecList
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.text.InputType
import android.text.SpannableString
import android.text.Spanned
import android.text.style.ForegroundColorSpan
import android.view.Display
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import androidx.media3.common.MimeTypes
import org.json.JSONObject
import kotlin.concurrent.thread

/**
 * Kinoria for Android: the Kinoria server interface full screen, driven by the remote control on a TV set,
 * by touch on a phone or tablet (see isTelevision).
 *
 * - On first launch (or with « Changer de serveur » in the account menu), the server address is entered, checked to
 *   be a Kinoria server, then kept.
 * - Arrow keys go to the page (navigation between the interface tiles); OK activates; Back goes to the previous
 *   page, then quits from the home page.
 * - The remote's play/pause, fast forward and rewind keys are translated for the player (k, l, j).
 */
class MainActivity : Activity() {
    private lateinit var root: FrameLayout
    private var web: WebView? = null
    private var setup: View? = null
    private var customView: View? = null
    /** Page loading after « Se connecter »: the setup screen stays shown until it finishes. */
    private var connecting = false
    private val handler = Handler(Looper.getMainLooper())

    /**
     * A connection that never answers (wrong port, address of a silent machine) left « Connexion… » on screen with no
     * way out: after connectTimeout, the setup screen comes back with the error and the address to correct.
     */
    private val connectTimeout = Runnable {
        if (connecting) {
            connecting = false
            web?.stopLoading()
            showSetup(tr("Serveur injoignable : vérifiez l'adresse et le port.", "Server unreachable: check the address and port."), address = currentServer())
        }
    }

    private val prefs by lazy { getSharedPreferences("kinoria", MODE_PRIVATE) }

    /** TV set (TV interface, remote control); otherwise phone or tablet (touch interface). */
    private val tv by lazy { isTelevision() }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (!tv) {
            // Phone: system bars visible, in the theatre black.
            window.clearFlags(WindowManager.LayoutParams.FLAG_FULLSCREEN)
            window.statusBarColor = Color.parseColor("#070708")
            window.navigationBarColor = Color.parseColor("#070708")
        }
        root = FrameLayout(this).apply { setBackgroundColor(Color.parseColor("#070708")) }
        setContentView(root)
        val server = prefs.getString("server", null)
        if (server.isNullOrBlank()) showSetup(null) else open(server)
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun open(server: String) {
        // An address saved by an older version without checks (port out of range): back to the setup screen.
        if (normalize(server) == null) {
            showSetup(tr("Adresse invalide (http://hôte:port)", "Invalid address (http://host:port)"), address = server)
            return
        }
        val w = web ?: WebView(this).also { w ->
            w.setBackgroundColor(Color.parseColor("#070708"))
            w.isFocusable = true
            w.isFocusableInTouchMode = true
            with(w.settings) {
                javaScriptEnabled = true
                domStorageEnabled = true
                mediaPlaybackRequiresUserGesture = false
                loadWithOverviewMode = true
                useWideViewPort = true
                // App and version, read by the page (web/src/device.ts): TV or touch interface, « About ».
                userAgentString = "$userAgentString ${if (tv) "KinoriaTV" else "KinoriaAndroid"}/${appVersion()}"
            }
            CookieManager.getInstance().setAcceptCookie(true)
            // Native player: the page hands playback to it (see PlayerActivity and web/src/device.ts).
            // (KinoriaTV on a TV set, KinoriaApp on a phone like the iOS app.)
            w.addJavascriptInterface(Bridge(), if (tv) "KinoriaTV" else "KinoriaApp")
            w.webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    // External links (trailers, TMDb…): stay in Kinoria.
                    return Uri.parse(request.url.toString()).host != Uri.parse(currentServer()).host
                }

                // Page killed by the system (memory, during a 4K film): not handled, it takes the whole app down, player
                // included. The page is made again when it is next on screen.
                override fun onRenderProcessGone(view: WebView, detail: android.webkit.RenderProcessGoneDetail): Boolean {
                    if (view !== web) return false
                    root.removeView(view)
                    view.destroy()
                    web = null
                    if (resumed) open(currentServer()) else pageLost = true
                    return true
                }

                override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                    if (request.isForMainFrame) {
                        connecting = false
                        handler.removeCallbacks(connectTimeout)
                        showSetup(tr("Serveur injoignable : vérifiez l'adresse et le port.", "Server unreachable: check the address and port."), address = currentServer())
                    }
                }

                override fun onPageFinished(view: WebView, url: String) {
                    // Page loaded: the setup screen (« Connexion… ») gives way to Kinoria, once the page is checked to be
                    // Kinoria's (any web page at that address used to be accepted).
                    if (connecting) {
                        connecting = false
                        handler.removeCallbacks(connectTimeout)
                        view.evaluateJavascript("document.querySelector('meta[name=apple-mobile-web-app-title]')?.content || ''") { name ->
                            if (name != "\"Kinoria\"") {
                                // Not kept: Back must not reveal that page, nor the next launch open it. The address
                                // stays in the field, to be corrected.
                                val tried = currentServer()
                                prefs.edit().remove("server").apply()
                                view.loadUrl("about:blank")
                                showSetup(tr("Cette adresse ne mène pas à un serveur Kinoria.", "This address does not lead to a Kinoria server."), address = tried)
                                return@evaluateJavascript
                            }
                            // Pages of the previous server or of a refused address (about:blank): not reachable with Back.
                            view.clearHistory()
                            setup?.let { root.removeView(it) }
                            setup = null
                            view.visibility = View.VISIBLE
                            view.requestFocus()
                        }
                    }
                }
            }
            w.webChromeClient = object : WebChromeClient() {
                // Full screen requested by the page (player): the video view replaces the page.
                override fun onShowCustomView(view: View, callback: CustomViewCallback) {
                    customView = view
                    root.addView(view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
                }

                override fun onHideCustomView() {
                    customView?.let { root.removeView(it) }
                    customView = null
                }
            }
            root.addView(w, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
            web = w
        }
        if (setup == null) {
            w.visibility = View.VISIBLE
            w.requestFocus()
        } else {
            connecting = true
            setup?.bringToFront()
            handler.removeCallbacks(connectTimeout)
            handler.postDelayed(connectTimeout, 20_000)
        }
        w.loadUrl(server)
    }

    private fun appVersion(): String =
        try {
            packageManager.getPackageInfo(packageName, 0).versionName ?: "?"
        } catch (e: Exception) {
            "?"
        }

    private fun currentServer() = prefs.getString("server", "") ?: ""

    // « Avant-première » style colours (mockup docs/maquette-avant-premiere.html, section « Réglage du serveur »).
    private val bg = Color.parseColor("#070708")
    private val panel = Color.parseColor("#121214")
    private val ivory = Color.parseColor("#f5f2e9")
    private val muted = Color.parseColor("#a9a598")
    private val vermillon = Color.parseColor("#ff5a36")
    private val onVermillon = Color.parseColor("#140603")
    private val errorPink = Color.parseColor("#ff8fa3")
    private val line = Color.parseColor("#3df5f2e9")
    private val narrow by lazy { Ui.fonts(this); Ui.condensed }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()

    /** Sharp-cornered background: fill, border; a thicker white border when the element is focused. */
    private fun square(fill: Int, stroke: Int, strokeDp: Int, focusStroke: Int = Color.WHITE, focusDp: Int = 3): StateListDrawable {
        fun shape(c: Int, w: Int) = GradientDrawable().apply {
            setColor(fill)
            if (w > 0) setStroke(dp(w), c)
        }
        return StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), shape(focusStroke, focusDp))
            addState(intArrayOf(), shape(stroke, strokeDp))
        }
    }

    private fun button(label: String, primary: Boolean, onClick: () -> Unit) = Button(this).apply {
        text = label.uppercase()
        isAllCaps = false
        typeface = narrow
        letterSpacing = 0.08f
        textSize = 16f
        setTextColor(if (primary) onVermillon else ivory)
        background = if (primary) square(vermillon, vermillon, 0) else square(Color.TRANSPARENT, ivory, 2)
        stateListAnimator = null
        setPadding(dp(22), dp(12), dp(22), dp(12))
        isFocusable = true
        setOnClickListener { onClick() }
    }

    /**
     * Setup screen: Kinoria server address (e.g. http://192.168.1.1:8085), in the « Avant-première » style.
     * message: error to show (server unreachable); connectingTo: connection in progress to this address; address: the
     * address to show in the field (refused one), otherwise the saved one.
     */
    private fun showSetup(message: String?, connectingTo: String? = null, address: String? = null) {
        if (connectingTo == null) web?.visibility = View.GONE
        setup?.let { root.removeView(it) }
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_VERTICAL
            setBackgroundColor(bg)
            if (tv) setPadding(dp(120), dp(32), dp(120), dp(32)) else setPadding(dp(24), dp(32), dp(24), dp(32))
        }
        box.addView(TextView(this).apply {
            text = SpannableString("kinoria.").apply {
                setSpan(ForegroundColorSpan(vermillon), 7, 8, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            }
            typeface = Typeface.create("sans-serif-black", Typeface.BOLD)
            textSize = 40f
            letterSpacing = -0.03f
            setTextColor(ivory)
            setPadding(0, 0, 0, dp(16))
        })
        box.addView(TextView(this).apply {
            text = tr("ADRESSE DU SERVEUR", "SERVER ADDRESS")
            typeface = narrow
            letterSpacing = 0.14f
            textSize = 14f
            setTextColor(muted)
            setPadding(0, 0, 0, dp(6))
        })
        val input = EditText(this).apply {
            setText(connectingTo ?: address ?: currentServer().ifBlank { "http://" })
            setSelection(text.length)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            imeOptions = EditorInfo.IME_ACTION_DONE
            setSingleLine()
            textSize = 20f
            setTextColor(ivory)
            background = square(panel, if (message != null) errorPink else line, if (message != null) 2 else 1)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            isEnabled = connectingTo == null
        }
        box.addView(input, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))

        fun note(text: String, color: Int) = TextView(this).apply {
            this.text = text
            textSize = 16f
            setTextColor(color)
            setPadding(0, dp(10), 0, 0)
        }
        val buttons = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(18), 0, 0)
        }
        val connect = {
            val url = normalize(input.text.toString())
            if (url != null) {
                prefs.edit().putString("server", url).apply()
                showSetup(null, url)
                open(url)
            } else {
                input.error = tr("Adresse invalide (http://hôte:port)", "Invalid address (http://host:port)")
            }
        }
        var first: View = input
        when {
            connectingTo != null -> {
                // Connecting: ivory spinner, the screen stays until the page has loaded.
                val row = LinearLayout(this).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(0, dp(16), 0, 0)
                }
                row.addView(ProgressBar(this).apply {
                    isIndeterminate = true
                    indeterminateTintList = android.content.res.ColorStateList.valueOf(ivory)
                }, LinearLayout.LayoutParams(dp(22), dp(22)))
                row.addView(note(tr("Connexion à ${Uri.parse(connectingTo).host}…", "Connecting to ${Uri.parse(connectingTo).host}…"), ivory).apply { setPadding(dp(12), 0, 0, 0) })
                box.addView(row)
            }
            message != null -> {
                box.addView(note("⚠  $message", errorPink))
                val retry = button(tr("Réessayer", "Retry"), true) { connect() }
                buttons.addView(retry)
                buttons.addView(button(tr("Modifier l'adresse", "Change the address"), false) { input.requestFocus() },
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(12) })
                box.addView(buttons)
                first = retry
            }
            else -> {
                box.addView(note(
                    if (tv) tr("L'adresse de Kinoria sur votre réseau, avec son port. Flèches et OK de la télécommande.",
                        "Kinoria's address on your network, with its port. Arrows and OK on the remote.")
                    else tr("Sur le réseau de la maison, ou l'adresse publique de votre serveur.",
                        "On your home network, or your server's public address."),
                    muted,
                ))
                // Phone: full-width button (mockup, « Réglage du serveur »).
                buttons.addView(button(tr("Se connecter", "Connect"), true) { connect() },
                    LinearLayout.LayoutParams(if (tv) ViewGroup.LayoutParams.WRAP_CONTENT else ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))
                box.addView(buttons)
            }
        }
        input.setOnEditorActionListener { _, action, _ ->
            if (action == EditorInfo.IME_ACTION_DONE) {
                (buttons.getChildAt(0) ?: input).requestFocus()
                true
            } else {
                false
            }
        }
        root.addView(box, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        setup = box
        first.requestFocus()
    }

    private fun normalize(raw: String): String? {
        var s = raw.trim().trimEnd('/')
        if (s.isEmpty() || s == "http:" || s == "https:") return null
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://$s"
        val uri = Uri.parse(s)
        // Port out of range (« :80856 »): the WebView would neither load nor report an error.
        if (uri.port != -1 && uri.port !in 1..65535) return null
        return if (uri.host.isNullOrBlank()) null else s
    }

    /** Called by the page (JavaScript thread): opens the native player. */
    /** Native features of this app (Bridge.features); keep in step with NATIVE_FEATURES in device.ts. */
    private val APP_FEATURES = listOf("player", "dolbyVision", "trailer", "nextEpisode", "speed", "livePanel", "credits", "update", "creditsEvents")

    private var resumed = false
    /** The page was killed while the player was on screen. */
    private var pageLost = false

    /** The system installer was opened on an update. */
    private var installerOpen = false

    /** Tells the page how the update goes (window.kinoriaUpdate({progress} | {installing} | {permission} | {error})). */
    private fun updateState(state: JSONObject) {
        runOnUiThread { web?.evaluateJavascript("window.kinoriaUpdate && window.kinoriaUpdate(${state})", null) }
    }

    /** YouTube apps of TV sets (Fire TV, Android TV), in order of preference. */
    private val YOUTUBE_APPS = listOf("com.amazon.firetv.youtube", "com.google.android.youtube.tv", "com.google.android.youtube")

    inner class Bridge {
        /**
         * Version and native features of the app: the page only uses what the app says it knows, so that a
         * newer server keeps working with an older app. Names shared with web/src/device.ts (NATIVE_FEATURES).
         */
        @JavascriptInterface
        fun features(): String {
            val info = packageManager.getPackageInfo(packageName, 0)
            @Suppress("DEPRECATION")
            val code = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) info.longVersionCode else info.versionCode.toLong()
            return JSONObject(mapOf("version" to (info.versionName ?: ""), "code" to code, "features" to org.json.JSONArray(APP_FEATURES)))
                .toString()
        }

        /** « Changer de serveur » (the page's account menu): back to the setup screen. */
        /**
         * Can this device show Dolby Vision? The screen must declare it and a Dolby Vision decoder must
         * exist; otherwise the page asks for a version with an HDR10 base rather than Dolby Vision profile 5.
         */
        @JavascriptInterface
        fun dolbyVision(): Boolean {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return false
            @Suppress("DEPRECATION")
            val types = windowManager.defaultDisplay?.hdrCapabilities?.supportedHdrTypes ?: return false
            if (Display.HdrCapabilities.HDR_TYPE_DOLBY_VISION !in types) return false
            return MediaCodecList(MediaCodecList.ALL_CODECS).codecInfos.any { info ->
                !info.isEncoder && info.supportedTypes.any { it.equals(MimeTypes.VIDEO_DOLBY_VISION, ignoreCase = true) }
            }
        }

        /**
         * Update offered by the server: downloads the APK from the Kinoria page's own server (the address
         * must be the page's: scheme, host, port), then opens the system installer. The first time, Android asks to
         * allow Kinoria to install apps: the page is told, and the user tries again once it is allowed.
         */
        @JavascriptInterface
        fun installUpdate(url: String) {
            runOnUiThread {
                val page = web?.url?.let { Uri.parse(it) } ?: return@runOnUiThread
                val u = Uri.parse(url)
                if (u.scheme != page.scheme || u.host != page.host || u.port != page.port) return@runOnUiThread
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !packageManager.canRequestPackageInstalls()) {
                    updateState(JSONObject(mapOf("permission" to true)))
                    try {
                        startActivity(Intent(android.provider.Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName")))
                    } catch (_: Exception) {
                        // Fire OS without this screen: the page explains where to allow it
                    }
                    return@runOnUiThread
                }
                val cookie = CookieManager.getInstance().getCookie(url)
                thread {
                    try {
                        val conn = java.net.URL(url).openConnection() as java.net.HttpURLConnection
                        if (cookie != null) conn.setRequestProperty("Cookie", cookie)
                        conn.connectTimeout = 15_000
                        conn.readTimeout = 30_000
                        if (conn.responseCode != 200) throw java.io.IOException("HTTP ${conn.responseCode}")
                        val total = conn.contentLengthLong
                        val out = ApkProvider.file(cacheDir)
                        var done = 0L
                        var shown = -1
                        conn.inputStream.use { input ->
                            out.outputStream().use { o ->
                                val buf = ByteArray(64 * 1024)
                                while (true) {
                                    val n = input.read(buf)
                                    if (n < 0) break
                                    o.write(buf, 0, n)
                                    done += n
                                    val pct = if (total > 0) (done * 100 / total).toInt() else -1
                                    if (pct != shown) {
                                        shown = pct
                                        updateState(JSONObject(mapOf("progress" to pct)))
                                    }
                                }
                            }
                        }
                        conn.disconnect()
                        // Android refuses an update of Kinoria signed by someone else, but would offer another application
                        // as a new one: what was downloaded (often over http) must be Kinoria.
                        val name = packageManager.getPackageArchiveInfo(out.path, 0)?.packageName
                        if (name != packageName) {
                            out.delete()
                            throw java.io.IOException(tr("ce fichier n'est pas l'application Kinoria", "this file is not the Kinoria app"))
                        }
                        runOnUiThread {
                            updateState(JSONObject(mapOf("installing" to true)))
                            try {
                                startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(ApkProvider.uri, "application/vnd.android.package-archive")
                                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
                                installerOpen = true
                            } catch (e: Exception) {
                                updateState(JSONObject(mapOf("error" to (e.message ?: e.javaClass.simpleName))))
                            }
                        }
                    } catch (e: Exception) {
                        updateState(JSONObject(mapOf("error" to (e.message ?: e.javaClass.simpleName))))
                    }
                }
            }
        }

        @JavascriptInterface
        fun changeServer() {
            runOnUiThread { showSetup(null) }
        }

        @JavascriptInterface
        fun play(json: String) {
            runOnUiThread {
                // Every address of the request must be the Kinoria page's own (scheme, host, port): the player sends the
                // session cookie to them, and the bridge is reachable from any frame of the page (a trailer, an injected
                // frame on a plain-HTTP network).
                val page = web?.url?.let { Uri.parse(it) } ?: return@runOnUiThread
                val args = try {
                    JSONObject(json)
                } catch (_: Exception) {
                    return@runOnUiThread
                }
                val own = listOf("url", "progressUrl", "logoUrl", "guideUrl", "eventsUrl").map { args.optString(it) }.filter { it.isNotBlank() }.all { u ->
                    val p = Uri.parse(u)
                    p.scheme == page.scheme && p.host == page.host && p.port == page.port
                }
                if (!own) return@runOnUiThread
                CookieManager.getInstance().flush()
                startActivityForResult(Intent(this@MainActivity, PlayerActivity::class.java).putExtra(PlayerActivity.EXTRA_JSON, json), PLAY)
            }
        }

        /**
         * YouTube trailer: opened in the TV's YouTube app (otherwise the browser), full screen, rather than embedded
         * in the page (it captured the remote control). False if nothing can open it.
         */
        @JavascriptInterface
        fun openTrailer(id: String): Boolean {
            if (!Regex("[A-Za-z0-9_-]{6,20}").matches(id)) return false
            val url = Uri.parse("https://www.youtube.com/watch?v=$id")
            // The TV's YouTube app first, targeted directly (otherwise Android asks which app to use): Fire TV, then
            // Android TV; as a last resort, Android's chooser.
            val candidates = YOUTUBE_APPS.map { Intent(Intent.ACTION_VIEW, url).setPackage(it) } +
                Intent(Intent.ACTION_VIEW, Uri.parse("vnd.youtube:$id")) +
                Intent(Intent.ACTION_VIEW, url)
            val intent = candidates.firstOrNull { it.resolveActivity(packageManager) != null } ?: return false
            runOnUiThread {
                try {
                    startActivity(intent)
                } catch (_: Exception) {
                    // App gone in the meantime: nothing to do, the user stays on the details page.
                }
            }
            return true
        }
    }

    @Deprecated("API Activity simple, sans AndroidX")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != PLAY) return
        val result = data?.getStringExtra(PlayerActivity.EXTRA_RESULT) ?: "{}"
        web?.evaluateJavascript("window.kinoriaPlayerDone && window.kinoriaPlayerDone(${JSONObject.quote(result)})", null)
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val w = web
        // Setup screen opened from Kinoria (« Changer de serveur »): Back returns to it without changing anything.
        if (setup != null && !connecting && event.keyCode == KeyEvent.KEYCODE_BACK && w != null && currentServer().isNotBlank()) {
            if (event.action == KeyEvent.ACTION_UP) {
                setup?.let { root.removeView(it) }
                setup = null
                w.visibility = View.VISIBLE
                w.requestFocus()
            }
            return true
        }
        if (setup != null || w == null || w.visibility != View.VISIBLE) return super.dispatchKeyEvent(event)
        when (event.keyCode) {
            KeyEvent.KEYCODE_BACK -> {
                if (event.action == KeyEvent.ACTION_UP) {
                    if (customView != null) {
                        w.webChromeClient?.onHideCustomView()
                    } else {
                        // The page may keep the key for itself (close a menu); otherwise previous page, then exit.
                        w.evaluateJavascript("window.kinoriaBack ? window.kinoriaBack() : false") { handled ->
                            if (handled != "true") {
                                if (w.canGoBack()) w.goBack() else finish()
                            }
                        }
                    }
                }
                return true
            }
        }
        // Media keys translated into player shortcuts: play/pause = k, fast forward = l, rewind = j,
        // channel + / − = Page Up / Page Down
        // (no effect on the focused button). OK stays handled by the WebView: Enter on a button, keyboard on a field.
        val mapped = when (event.keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY, KeyEvent.KEYCODE_MEDIA_PAUSE -> KeyEvent.KEYCODE_K
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> KeyEvent.KEYCODE_L
            KeyEvent.KEYCODE_MEDIA_REWIND -> KeyEvent.KEYCODE_J
            // Live TV: channel + / − = next / previous page (channel zapping in the page's player).
            KeyEvent.KEYCODE_CHANNEL_UP -> KeyEvent.KEYCODE_PAGE_UP
            KeyEvent.KEYCODE_CHANNEL_DOWN -> KeyEvent.KEYCODE_PAGE_DOWN
            else -> null
        }
        if (mapped != null) {
            return w.dispatchKeyEvent(KeyEvent(event.downTime, event.eventTime, event.action, mapped, event.repeatCount, event.metaState))
        }
        return super.dispatchKeyEvent(event)
    }

    // App sent to the background (Home key): the page is notified to save the position and stop the stream, which
    // frees the provider connection; on return, the player resumes where it was.
    override fun onStop() {
        web?.evaluateJavascript("window.dispatchEvent(new Event('kinoria-hide'))", null)
        CookieManager.getInstance().flush()
        super.onStop()
    }

    override fun onStart() {
        super.onStart()
        web?.evaluateJavascript("window.dispatchEvent(new Event('kinoria-show'))", null)
    }

    override fun onPause() {
        super.onPause()
        resumed = false
        web?.onPause()
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        web?.onResume()
        if (pageLost) {
            pageLost = false
            open(currentServer())
        }
        if (installerOpen) {
            // Back without having installed: the page offers the update again instead of waiting for the installer.
            installerOpen = false
            updateState(JSONObject())
        }
    }

    override fun onDestroy() {
        web?.destroy()
        super.onDestroy()
    }

    private companion object {
        const val PLAY = 1
    }
}

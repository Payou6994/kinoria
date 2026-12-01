package app.kinoria.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.text.InputType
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
import android.widget.TextView
import org.json.JSONObject

/**
 * Kinoria TV : l'interface du serveur Kinoria en plein écran, pilotée à la télécommande.
 *
 * - Au premier lancement (ou touche Menu ≡), on saisit l'adresse du serveur, gardée ensuite.
 * - Les flèches vont à la page (navigation entre vignettes de l'interface) ; OK active ; Retour revient à la page
 *   précédente, puis quitte depuis l'accueil.
 * - Lecture/pause, avance et retour rapides de la télécommande sont traduits pour le lecteur (k, l, j).
 */
class MainActivity : Activity() {
    private lateinit var root: FrameLayout
    private var web: WebView? = null
    private var setup: View? = null
    private var customView: View? = null

    private val prefs by lazy { getSharedPreferences("kinoria", MODE_PRIVATE) }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        root = FrameLayout(this).apply { setBackgroundColor(Color.parseColor("#070708")) }
        setContentView(root)
        val server = prefs.getString("server", null)
        if (server.isNullOrBlank()) showSetup(null) else open(server)
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun open(server: String) {
        setup?.let { root.removeView(it) }
        setup = null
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
                userAgentString = "$userAgentString KinoriaTV"
            }
            CookieManager.getInstance().setAcceptCookie(true)
            // Lecteur natif : la page lui confie la lecture (voir PlayerActivity et web/src/device.ts).
            w.addJavascriptInterface(Bridge(), "KinoriaTV")
            w.webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    // Liens externes (bandes-annonces, TMDb…) : on reste dans Kinoria.
                    return Uri.parse(request.url.toString()).host != Uri.parse(currentServer()).host
                }

                override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                    if (request.isForMainFrame) {
                        showSetup("Serveur injoignable (${error.description}). Vérifiez l'adresse.")
                    }
                }
            }
            w.webChromeClient = object : WebChromeClient() {
                // Plein écran demandé par la page (lecteur) : la vue vidéo remplace la page.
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
        w.visibility = View.VISIBLE
        w.loadUrl(server)
        w.requestFocus()
    }

    private fun currentServer() = prefs.getString("server", "") ?: ""

    /** Écran de réglage : adresse du serveur Kinoria (ex. http://192.168.1.1:8085). */
    private fun showSetup(message: String?) {
        web?.visibility = View.GONE
        setup?.let { root.removeView(it) }
        val pad = (32 * resources.displayMetrics.density).toInt()
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(pad * 3, pad, pad * 3, pad)
        }
        box.addView(TextView(this).apply {
            text = "kinoria"
            textSize = 40f
            setTextColor(Color.parseColor("#ff5a36"))
        })
        box.addView(TextView(this).apply {
            text = "Adresse du serveur Kinoria"
            textSize = 20f
            setTextColor(Color.WHITE)
            setPadding(0, pad / 2, 0, pad / 4)
        })
        val input = EditText(this).apply {
            setText(currentServer().ifBlank { "http://" })
            setSelection(text.length)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            imeOptions = EditorInfo.IME_ACTION_DONE
            setSingleLine()
            textSize = 20f
            setTextColor(Color.WHITE)
        }
        box.addView(input, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))
        if (message != null) {
            box.addView(TextView(this).apply {
                text = message
                textSize = 16f
                setTextColor(Color.parseColor("#ff8a80"))
                setPadding(0, pad / 4, 0, 0)
            })
        }
        val save = Button(this).apply {
            text = "Se connecter"
            textSize = 18f
            setOnClickListener {
                val url = normalize(input.text.toString())
                if (url != null) {
                    prefs.edit().putString("server", url).apply()
                    open(url)
                } else {
                    input.error = "Adresse invalide (http://hôte:port)"
                }
            }
        }
        input.setOnEditorActionListener { _, action, _ ->
            if (action == EditorInfo.IME_ACTION_DONE) {
                save.requestFocus()
                true
            } else {
                false
            }
        }
        box.addView(save)
        root.addView(box, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        setup = box
        input.requestFocus()
    }

    private fun normalize(raw: String): String? {
        var s = raw.trim().trimEnd('/')
        if (s.isEmpty() || s == "http:" || s == "https:") return null
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://$s"
        val uri = Uri.parse(s)
        return if (uri.host.isNullOrBlank()) null else s
    }

    /** Appelé par la page (fil JavaScript) : ouvre le lecteur natif. */
    /** Applications YouTube des téléviseurs (Fire TV, Android TV), dans l'ordre de préférence. */
    private val YOUTUBE_APPS = listOf("com.amazon.firetv.youtube", "com.google.android.youtube.tv", "com.google.android.youtube")

    inner class Bridge {
        @JavascriptInterface
        fun play(json: String) {
            runOnUiThread {
                CookieManager.getInstance().flush()
                startActivityForResult(Intent(this@MainActivity, PlayerActivity::class.java).putExtra(PlayerActivity.EXTRA_JSON, json), PLAY)
            }
        }

        /**
         * Bande-annonce YouTube : ouverte dans l'application YouTube de la TV (sinon le navigateur), en plein écran,
         * plutôt qu'intégrée à la page (elle captait la télécommande). Faux si rien ne sait l'ouvrir.
         */
        @JavascriptInterface
        fun openTrailer(id: String): Boolean {
            if (!Regex("[A-Za-z0-9_-]{6,20}").matches(id)) return false
            val url = Uri.parse("https://www.youtube.com/watch?v=$id")
            // L'application YouTube de la TV d'abord, désignée directement (sinon Android demande quelle application
            // utiliser) : Fire TV, puis Android TV ; en dernier recours, le choix d'Android.
            val candidates = YOUTUBE_APPS.map { Intent(Intent.ACTION_VIEW, url).setPackage(it) } +
                Intent(Intent.ACTION_VIEW, Uri.parse("vnd.youtube:$id")) +
                Intent(Intent.ACTION_VIEW, url)
            val intent = candidates.firstOrNull { it.resolveActivity(packageManager) != null } ?: return false
            runOnUiThread {
                try {
                    startActivity(intent)
                } catch (_: Exception) {
                    // Application disparue entre-temps : rien à faire, l'utilisateur reste sur la fiche.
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
        if (setup != null || w == null || w.visibility != View.VISIBLE) return super.dispatchKeyEvent(event)
        when (event.keyCode) {
            KeyEvent.KEYCODE_MENU -> {
                if (event.action == KeyEvent.ACTION_UP) showSetup(null)
                return true
            }
            KeyEvent.KEYCODE_BACK -> {
                if (event.action == KeyEvent.ACTION_UP) {
                    if (customView != null) {
                        w.webChromeClient?.onHideCustomView()
                    } else {
                        // La page peut garder la touche pour elle (fermer un menu) ; sinon page précédente, puis sortie.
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
        // Touches multimédia traduites en raccourcis du lecteur : lecture/pause = k, avance rapide = l, retour rapide = j,
        // chaîne + / − = Page précédente / suivante
        // (sans effet sur le bouton sélectionné). OK reste géré par la WebView : Entrée sur un bouton, clavier sur un champ.
        val mapped = when (event.keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY, KeyEvent.KEYCODE_MEDIA_PAUSE -> KeyEvent.KEYCODE_K
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> KeyEvent.KEYCODE_L
            KeyEvent.KEYCODE_MEDIA_REWIND -> KeyEvent.KEYCODE_J
            // TV en direct : chaîne + / − = page suivante / précédente (zapping dans le lecteur de la page).
            KeyEvent.KEYCODE_CHANNEL_UP -> KeyEvent.KEYCODE_PAGE_UP
            KeyEvent.KEYCODE_CHANNEL_DOWN -> KeyEvent.KEYCODE_PAGE_DOWN
            else -> null
        }
        if (mapped != null) {
            return w.dispatchKeyEvent(KeyEvent(event.downTime, event.eventTime, event.action, mapped, event.repeatCount, event.metaState))
        }
        return super.dispatchKeyEvent(event)
    }

    // Application en arrière-plan (touche Accueil) : la page est prévenue pour enregistrer la position et couper le
    // flux, ce qui rend la connexion du fournisseur ; au retour, le lecteur reprend où il en était.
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
        web?.onPause()
    }

    override fun onResume() {
        super.onResume()
        web?.onResume()
    }

    override fun onDestroy() {
        web?.destroy()
        super.onDestroy()
    }

    private companion object {
        const val PLAY = 1
    }
}

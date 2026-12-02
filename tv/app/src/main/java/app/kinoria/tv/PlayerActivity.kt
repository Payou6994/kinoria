package app.kinoria.tv

import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.graphics.Typeface
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.ForegroundColorSpan
import android.util.TypedValue
import android.view.GestureDetector
import android.view.Gravity
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.webkit.CookieManager
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.DefaultTimeBar
import androidx.media3.ui.PlayerView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread
import kotlin.math.abs
import kotlin.math.roundToInt

/**
 * Lecteur natif (Media3) : lit le fichier d'origine servi par Kinoria (?direct=1), avec les décodeurs de la TV
 * (Dolby Vision, AC3 / E-AC3 / Atmos, sous-titres en image…), sans conversion par le serveur.
 *
 * Haute fidélité (ticket #82) :
 * - son : la TV ou l'ampli reçoit le son d'origine quand il le sait ; sinon le décodeur FFmpeg de Media3 le décode
 *   (TrueHD, DTS-HD…) en multicanal : jamais muet ;
 * - image : la fréquence de l'écran suit la cadence du film (23,976 i/s sans saccade), puis elle est rendue ;
 * - lecture : tampon élargi (jusqu'à 2 minutes, limité en mémoire), repli sur un autre décodeur vidéo ;
 * - habillage au style « Avant-première » (maquette docs/maquette-avant-premiere.html, rubrique « Lecteur ») : barre
 *   vermillon, curseur ivoire carré, titre et pastilles de format.
 *
 * TV en direct (ticket #85, live: true) : la chaîne d'origine (MPEG-TS de la diffusion partagée, une seule connexion),
 * son 5.1 d'origine, image entrelacée désentrelacée par la TV ; chaîne + / − (ou ↑ / ↓) renvoient { zap: ±1 } à la
 * page, qui ouvre la chaîne voisine de la même liste.
 *
 * Sur un téléphone ou une tablette (#113) : paysage plein écran (barres du système masquées), un toucher affiche les
 * commandes, le geste Retour ferme ; en direct, glisser vers le haut ou le bas change de chaîne. La fréquence de
 * l'écran n'est pas touchée (elle ne sert qu'aux téléviseurs).
 *
 * Paramètres (JSON envoyé par la page) : url, title, subtitle, quality, live, startMs, durationMs, progressUrl, episode,
 * audioLang, subtitleLang. La position est enregistrée toutes les 15 s et à la sortie ; le résultat (fin, erreur)
 * revient à la page, qui propose « Réessayer » et l'épisode suivant.
 */
@OptIn(markerClass = [UnstableApi::class])
class PlayerActivity : Activity() {
    private lateinit var view: PlayerView
    private lateinit var overlay: LinearLayout
    private lateinit var status: TextView
    private var player: ExoPlayer? = null
    private lateinit var args: JSONObject
    private var cookie: String? = null
    private val handler = Handler(Looper.getMainLooper())
    private var started = false
    private var done = false
    private var retried = false
    private var modeSet = false
    private val live by lazy { args.optBoolean("live") }
    private val tv by lazy { isTelevision() }

    private val ivory = Color.parseColor("#f5f2e9")
    private val muted = Color.parseColor("#a9a598")
    private val vermillon = Color.parseColor("#ff5a36")

    private val tick = object : Runnable {
        override fun run() {
            save()
            handler.postDelayed(this, 15_000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        args = JSONObject(intent.getStringExtra(EXTRA_JSON) ?: "{}")
        val url = args.optString("url")
        cookie = CookieManager.getInstance().getCookie(url)

        view = PlayerView(this).apply {
            setBackgroundColor(Color.BLACK)
            setShowSubtitleButton(true)
            setShowNextButton(false)
            setShowPreviousButton(false)
            controllerShowTimeoutMs = 4000
            keepScreenOn = true
            setShutterBackgroundColor(Color.BLACK)
        }
        styleTimeBar()
        val root = FrameLayout(this)
        root.addView(view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        overlay = titleOverlay()
        root.addView(overlay, FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP or Gravity.START))
        status = TextView(this).apply {
            textSize = 18f
            setTextColor(ivory)
            setShadowLayer(6f, 0f, 1f, Color.BLACK)
            visibility = View.GONE
        }
        root.addView(status, FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL).apply { bottomMargin = dp(120) })
        setContentView(root)
        if (!tv) immersive()
        // Titre affiché avec les commandes, et pendant le chargement (écran noir sinon).
        view.setControllerVisibilityListener(PlayerView.ControllerVisibilityListener { visibility ->
            overlay.visibility = if (visibility == View.VISIBLE || !started) View.VISIBLE else View.GONE
        })

        val http = DefaultHttpDataSource.Factory()
            .setUserAgent("KinoriaTV")
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(30_000)
            .setReadTimeoutMs(60_000)
            .setDefaultRequestProperties(cookie?.let { mapOf("Cookie" to it) } ?: emptyMap())
        // Son : décodeurs de la TV d'abord (son d'origine vers l'ampli quand il le prend), décodeur FFmpeg en repli
        // (TrueHD, DTS, DTS-HD… décodés en multicanal plutôt qu'une piste ignorée). Vidéo : repli sur un autre décodeur.
        val renderers = DefaultRenderersFactory(this)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
        // Tampon : 30 s à 2 min de film d'avance, sans dépasser 160 Mo (un remux 4K dépasse 60 Mb/s).
        val load = DefaultLoadControl.Builder()
            .setBufferDurationsMs(30_000, 120_000, 2_500, 5_000)
            .setTargetBufferBytes(160 * 1024 * 1024)
            .setPrioritizeTimeOverSizeThresholds(false)
            .build()
        val movie = AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MOVIE).build()
        val p = ExoPlayer.Builder(this, renderers)
            .setMediaSourceFactory(DefaultMediaSourceFactory(http))
            .setLoadControl(load)
            .setSeekBackIncrementMs(10_000)
            .setSeekForwardIncrementMs(10_000)
            .setAudioAttributes(movie, true)
            .build()
        // Langues préférées de la page (audio, sous-titres), puis le son le plus fidèle à langue égale.
        val params = p.trackSelectionParameters.buildUpon()
            .setPreferredAudioMimeTypes(
                MimeTypes.AUDIO_TRUEHD, MimeTypes.AUDIO_DTS_HD, MimeTypes.AUDIO_E_AC3_JOC, MimeTypes.AUDIO_E_AC3,
                MimeTypes.AUDIO_DTS, MimeTypes.AUDIO_AC3,
            )
        args.optString("audioLang").takeIf { it.isNotBlank() }?.let { params.setPreferredAudioLanguage(it) }
        args.optString("subtitleLang").takeIf { it.isNotBlank() && it != "off" }?.let { params.setPreferredTextLanguage(it) }
        p.trackSelectionParameters = params.build()

        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                if (state == Player.STATE_READY && !started) {
                    started = true
                    overlay.visibility = if (view.isControllerFullyVisible) View.VISIBLE else View.GONE
                    handler.postDelayed(tick, 15_000)
                }
                if (state == Player.STATE_READY) matchFrameRate(p.videoFormat)
                if (state == Player.STATE_ENDED) {
                    finishWith(if (live) JSONObject().put("error", "La chaîne s'est interrompue.") else JSONObject().put("ended", true))
                }
            }

            override fun onTracksChanged(tracks: Tracks) {
                // Aucune piste son lisible (ni par la TV, ni par le décodeur de repli) : on le dit au lieu d'un film muet.
                val audio = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
                if (audio.isNotEmpty() && audio.none { it.isSupported }) {
                    showStatus("Aucune piste son de ce fichier n'est lisible sur ${if (tv) "cette TV" else "cet appareil"}.")
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                // Réponse passagère du fournisseur (flux non reconnu, coupure réseau) : une seconde tentative avant
                // d'afficher l'erreur. Pas pour un refus explicite de Kinoria (connexion occupée…).
                val refused = error.cause is HttpDataSource.InvalidResponseCodeException
                val player = this@PlayerActivity.player
                if (!retried && !refused && player != null) {
                    retried = true
                    val at = player.currentPosition
                    showStatus("Reconnexion…")
                    handler.postDelayed({
                        this@PlayerActivity.player?.let {
                            it.seekTo(at)
                            it.prepare()
                        }
                    }, 1500)
                    return
                }
                finishWith(JSONObject().put("error", describe(error)))
            }
        })
        view.player = p
        p.setMediaItem(
            if (live) MediaItem.Builder().setUri(url).setMimeType(MimeTypes.VIDEO_MP2T).build() else MediaItem.fromUri(url),
        )
        val start = args.optLong("startMs", 0)
        if (start > 0) p.seekTo(start)
        p.playWhenReady = true
        p.prepare()
        player = p
    }

    private fun dp(v: Int) = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics).toInt()

    /** Barre de lecture au style Kinoria : partie lue vermillon, curseur ivoire, reste atténué. */
    private fun styleTimeBar() {
        val bar = view.findViewById<DefaultTimeBar>(androidx.media3.ui.R.id.exo_progress) ?: return
        bar.setPlayedColor(vermillon)
        bar.setScrubberColor(ivory)
        bar.setBufferedColor(Color.argb(110, 245, 242, 233))
        bar.setUnplayedColor(Color.argb(55, 255, 255, 255))
        if (live) {
            // Direct : ni saut de 10 s, ni barre ni compteur (sans début ni fin) ; le badge « En direct » les remplace.
            view.setShowRewindButton(false)
            view.setShowFastForwardButton(false)
            for (id in listOf(androidx.media3.ui.R.id.exo_progress, androidx.media3.ui.R.id.exo_position, androidx.media3.ui.R.id.exo_duration)) {
                view.findViewById<View>(id)?.visibility = View.GONE
            }
            // Bloc du compteur (position · durée) : son séparateur restait seul à l'écran.
            resources.getIdentifier("exo_time", "id", packageName).takeIf { it != 0 }?.let { view.findViewById<View>(it)?.visibility = View.GONE }
        }
    }

    /**
     * Titre (capitales étroites), épisode et pastilles de format colorées (4K ivoire, HDR jaune, Dolby Vision violet,
     * son immersif cyan), comme la maquette.
     */
    private fun titleOverlay(): LinearLayout {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(48), dp(32), dp(48), dp(16))
        }
        box.addView(TextView(this).apply {
            text = args.optString("title").uppercase()
            typeface = Typeface.create("sans-serif-condensed", Typeface.BOLD)
            textSize = 26f
            setTextColor(ivory)
            setShadowLayer(8f, 0f, 1f, Color.BLACK)
        })
        args.optString("subtitle").takeIf { it.isNotBlank() }?.let { sub ->
            box.addView(TextView(this).apply {
                text = sub
                textSize = 16f
                setTextColor(muted)
                setShadowLayer(6f, 0f, 1f, Color.BLACK)
            })
        }
        if (live) {
            // Badge « En direct » de la maquette : point ivoire, capitales (jamais en rouge).
            box.addView(TextView(this).apply {
                text = "●  EN DIRECT"
                textSize = 13f
                letterSpacing = 0.12f
                typeface = Typeface.create("sans-serif-condensed", Typeface.BOLD)
                setTextColor(ivory)
                setPadding(0, dp(8), 0, 0)
                setShadowLayer(6f, 0f, 1f, Color.BLACK)
            })
        }
        val quality = args.optString("quality")
        if (quality.isNotBlank()) {
            val pills = SpannableStringBuilder()
            quality.split(" · ").filter { it.isNotBlank() }.forEachIndexed { i, q ->
                if (i > 0) pills.append("   ")
                val color = when {
                    q.contains("Dolby Vision") -> Color.parseColor("#a98bff")
                    q.contains("HDR") || q.contains("HLG") -> Color.parseColor("#ffc857")
                    q.contains("Atmos") || q.contains("TrueHD") || q.contains("DTS") -> Color.parseColor("#5fd4ff")
                    else -> ivory
                }
                val startAt = pills.length
                pills.append("● ").append(q.uppercase())
                pills.setSpan(ForegroundColorSpan(color), startAt, pills.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            }
            box.addView(TextView(this).apply {
                text = pills
                textSize = 13f
                letterSpacing = 0.06f
                typeface = Typeface.create("sans-serif-condensed", Typeface.BOLD)
                setPadding(0, dp(8), 0, 0)
                setShadowLayer(6f, 0f, 1f, Color.BLACK)
            })
        }
        return box
    }

    private fun showStatus(text: String) {
        status.text = text
        status.visibility = View.VISIBLE
        handler.removeCallbacks(hideStatus)
        handler.postDelayed(hideStatus, 6000)
    }

    private val hideStatus = Runnable { status.visibility = View.GONE }

    /**
     * Fréquence de l'écran calée sur la cadence du film (23,976 → 23,976 ou 24 Hz, 25 → 50 Hz…), à définition égale :
     * plus de saccade 3:2 d'un film en 60 Hz. Choisie une fois par lecture, rendue à la sortie.
     */
    private fun matchFrameRate(format: Format?) {
        if (!tv || modeSet || Build.VERSION.SDK_INT < Build.VERSION_CODES.M) return
        val fps = format?.frameRate ?: return
        if (fps <= 0f) return
        modeSet = true
        @Suppress("DEPRECATION")
        val display = windowManager.defaultDisplay ?: return
        val current = display.mode
        val candidates = display.supportedModes.filter {
            it.physicalWidth == current.physicalWidth && it.physicalHeight == current.physicalHeight
        }
        // Fréquence exacte, sinon un multiple (48 Hz pour 24 i/s, 50 Hz pour 25 i/s) ; la plus basse l'emporte.
        val best = candidates
            .filter { m -> val ratio = m.refreshRate / fps; abs(ratio - ratio.roundToInt()) < 0.01f && ratio.roundToInt() >= 1 }
            .minByOrNull { it.refreshRate } ?: return
        if (best.modeId == current.modeId) return
        window.attributes = window.attributes.apply { preferredDisplayModeId = best.modeId }
    }

    private fun restoreDisplayMode() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M && modeSet) {
            window.attributes = window.attributes.apply { preferredDisplayModeId = 0 }
        }
    }

    /** Message lisible en français : texte renvoyé par Kinoria (connexion occupée…), sinon la cause du lecteur. */
    private fun describe(e: PlaybackException): String {
        val cause = e.cause
        if (cause is HttpDataSource.InvalidResponseCodeException) {
            val body = String(cause.responseBody).trim()
            return body.ifBlank { "Erreur du serveur (HTTP ${cause.responseCode})." }
        }
        if (cause is HttpDataSource.HttpDataSourceException) return "Le serveur Kinoria ne répond pas."
        return when (e.errorCode) {
            PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED, PlaybackException.ERROR_CODE_DECODING_FORMAT_EXCEEDS_CAPABILITIES ->
                "${if (tv) "Cette TV" else "Cet appareil"} ne sait pas décoder l'image de ce fichier. Essayez une autre version du film."
            PlaybackException.ERROR_CODE_DECODER_INIT_FAILED, PlaybackException.ERROR_CODE_DECODER_QUERY_FAILED ->
                "Le décodeur ${if (tv) "de la TV" else "de l'appareil"} n'a pas pu démarrer. Réessayez, ou choisissez une autre version."
            PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED, PlaybackException.ERROR_CODE_PARSING_MANIFEST_MALFORMED ->
                "Le fichier du fournisseur est illisible ou incomplet."
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED, PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT ->
                "La connexion au serveur Kinoria a été perdue."
            PlaybackException.ERROR_CODE_AUDIO_TRACK_INIT_FAILED, PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED ->
                "La sortie son ${if (tv) "de la TV" else "de l'appareil"} a refusé ce format. Essayez une autre piste son."
            else -> "La lecture s'est arrêtée (${e.errorCodeName})."
        }
    }

    /** Téléphone : barres d'état et de navigation masquées, rappelées d'un glissement depuis le bord. */
    @Suppress("DEPRECATION")
    private fun immersive() {
        window.decorView.systemUiVisibility = View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or
            View.SYSTEM_UI_FLAG_FULLSCREEN or View.SYSTEM_UI_FLAG_LAYOUT_STABLE or
            View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus && !tv) immersive()
    }

    /** Direct sur téléphone : glisser franchement vers le haut (chaîne suivante) ou le bas (précédente). */
    private val swipe by lazy {
        GestureDetector(this, object : GestureDetector.SimpleOnGestureListener() {
            override fun onFling(e1: MotionEvent?, e2: MotionEvent, vx: Float, vy: Float): Boolean {
                val start = e1 ?: return false
                val dy = e2.y - start.y
                if (abs(dy) < dp(80) || abs(vy) < 2 * abs(vx)) return false
                finishWith(JSONObject().put("zap", if (dy < 0) 1 else -1))
                return true
            }
        })
    }

    override fun dispatchTouchEvent(ev: MotionEvent): Boolean {
        if (live && !tv && swipe.onTouchEvent(ev)) return true
        return super.dispatchTouchEvent(ev)
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val p = player
        // Direct : zapping vers la chaîne voisine (la page ouvre la suivante), pas de saut dans le temps.
        if (live && event.action == KeyEvent.ACTION_DOWN) {
            val step = when (event.keyCode) {
                KeyEvent.KEYCODE_CHANNEL_UP -> 1
                KeyEvent.KEYCODE_CHANNEL_DOWN -> -1
                KeyEvent.KEYCODE_DPAD_DOWN -> if (view.isControllerFullyVisible) 0 else 1
                KeyEvent.KEYCODE_DPAD_UP -> if (view.isControllerFullyVisible) 0 else -1
                else -> 0
            }
            if (step != 0) {
                finishWith(JSONObject().put("zap", step))
                return true
            }
            if (event.keyCode == KeyEvent.KEYCODE_DPAD_LEFT || event.keyCode == KeyEvent.KEYCODE_DPAD_RIGHT) {
                if (!view.isControllerFullyVisible) view.showController()
                return true
            }
        }
        // Commandes masquées : ←/→ reculent ou avancent de 10 s (puis affichent les commandes).
        if (p != null && !view.isControllerFullyVisible && event.action == KeyEvent.ACTION_DOWN) {
            when (event.keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT -> { p.seekBack(); view.showController(); return true }
                KeyEvent.KEYCODE_DPAD_RIGHT -> { p.seekForward(); view.showController(); return true }
            }
        }
        if (event.keyCode == KeyEvent.KEYCODE_BACK && event.action == KeyEvent.ACTION_UP) {
            finishWith(JSONObject())
            return true
        }
        if (event.keyCode == KeyEvent.KEYCODE_BACK) return true
        return view.dispatchKeyEvent(event) || super.dispatchKeyEvent(event)
    }

    /** Envoie la position au serveur (cookie de session de la page). */
    private fun save(ended: Boolean = false) {
        val p = player ?: return
        val target = args.optString("progressUrl")
        if (!started || target.isBlank()) return
        val durMs = p.duration.takeIf { it != C.TIME_UNSET && it > 0 } ?: args.optLong("durationMs", 0)
        val posMs = if (ended && durMs > 0) durMs else p.currentPosition
        val body = JSONObject().put("position", posMs / 1000.0).put("duration", durMs / 1000.0)
        args.optLong("episode", 0).takeIf { it > 0 }?.let { body.put("episode", it) }
        val c = cookie
        thread {
            try {
                val conn = URL(target).openConnection() as HttpURLConnection
                conn.requestMethod = "PUT"
                conn.doOutput = true
                conn.connectTimeout = 10_000
                conn.readTimeout = 10_000
                conn.setRequestProperty("Content-Type", "application/json")
                if (c != null) conn.setRequestProperty("Cookie", c)
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                conn.responseCode
                conn.disconnect()
            } catch (_: Exception) {
                // la prochaine sauvegarde rattrapera
            }
        }
    }

    private fun finishWith(result: JSONObject) {
        if (done) return
        done = true
        save(ended = result.optBoolean("ended"))
        player?.let { result.put("position", it.currentPosition / 1000.0) }
        setResult(RESULT_OK, Intent().putExtra(EXTRA_RESULT, result.toString()))
        release()
        finish()
    }

    private fun release() {
        handler.removeCallbacks(tick)
        handler.removeCallbacks(hideStatus)
        restoreDisplayMode()
        player?.release()
        player = null
    }

    // Touche Accueil ou autre application : position enregistrée et flux coupé (connexion du fournisseur rendue) ;
    // on revient ensuite sur la page du titre, d'où « Reprendre » relance au bon endroit.
    override fun onStop() {
        super.onStop()
        if (!done) finishWith(JSONObject())
    }

    override fun onDestroy() {
        release()
        super.onDestroy()
    }

    companion object {
        const val EXTRA_JSON = "json"
        const val EXTRA_RESULT = "result"
    }
}

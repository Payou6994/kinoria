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
 * Native player (Media3): plays the original file served by Kinoria (?direct=1), with the TV decoders
 * (Dolby Vision, AC3 / E-AC3 / Atmos, image subtitles…), with no conversion by the server.
 *
 * High fidelity (ticket #82):
 * - audio: the TV or the amplifier receives the original audio when it can handle it; otherwise the Media3 FFmpeg
 *   decoder decodes it (TrueHD, DTS-HD…) to multichannel: never silent;
 * - video: the display refresh rate follows the film's frame rate (23.976 fps without judder), then is restored;
 * - playback: enlarged buffer (up to 2 minutes, memory-capped), fallback to another video decoder;
 * - « Avant-première » style skin (mockup docs/maquette-avant-premiere.html, section « Lecteur »): vermilion bar,
 *   square ivory scrubber, title and format badges.
 *
 * Live TV (ticket #85, live: true): the original channel (MPEG-TS from the shared stream, a single connection),
 * original 5.1 audio, interlaced video deinterlaced by the TV; channel + / − (or ↑ / ↓) send { zap: ±1 } back to the
 * page, which opens the neighbouring channel of the same list.
 *
 * On a phone or tablet (#113): full-screen landscape (system bars hidden), a tap shows the controls, the Back gesture
 * closes; on live TV, swiping up or down changes channel. The display refresh rate is left alone (it only matters
 * on TV sets).
 *
 * Parameters (JSON sent by the page): url, title, subtitle, quality, live, startMs, durationMs, progressUrl, episode,
 * audioLang, subtitleLang. The position is saved every 15 s and on exit; the result (end, error) goes back to the
 * page, which offers « Réessayer » and the next episode.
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
    /** Profile language sent by the page ("fr", "en"); the device language without it. */
    private val lang by lazy { args.optString("lang") }

    private fun t(fr: String, en: String) = tr(fr, en, lang)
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
        // Title shown with the controls, and while loading (black screen otherwise).
        view.setControllerVisibilityListener(PlayerView.ControllerVisibilityListener { visibility ->
            overlay.visibility = if (visibility == View.VISIBLE || !started) View.VISIBLE else View.GONE
        })

        val http = DefaultHttpDataSource.Factory()
            .setUserAgent("KinoriaTV")
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(30_000)
            .setReadTimeoutMs(60_000)
            // Accept-Language: Kinoria's refusals (connection busy…) come back in the profile language.
            .setDefaultRequestProperties(
                mapOf("Accept-Language" to if (french(lang)) "fr" else "en") + (cookie?.let { mapOf("Cookie" to it) } ?: emptyMap()),
            )
        // Audio: TV decoders first (original audio to the amplifier when it takes it), FFmpeg decoder as fallback
        // (TrueHD, DTS, DTS-HD… decoded to multichannel rather than a skipped track). Video: fallback to another decoder.
        val renderers = DefaultRenderersFactory(this)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
        // Buffer: 30 s to 2 min of film ahead, capped at 160 MB (a 4K remux exceeds 60 Mb/s).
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
        // Preferred languages from the page (audio, subtitles), then the most faithful audio for the same language.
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
                    finishWith(if (live) JSONObject().put("error", t("La chaîne s'est interrompue.", "The channel stopped.")) else JSONObject().put("ended", true))
                }
            }

            override fun onTracksChanged(tracks: Tracks) {
                // No playable audio track (neither by the TV nor by the fallback decoder): say so instead of a silent film.
                val audio = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
                if (audio.isNotEmpty() && audio.none { it.isSupported }) {
                    showStatus(
                        t(
                            "Aucune piste son de ce fichier n'est lisible sur ${if (tv) "cette TV" else "cet appareil"}.",
                            "No audio track of this file can be played on this ${if (tv) "TV" else "device"}.",
                        ),
                    )
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                // Transient provider response (unrecognised stream, network drop): a second attempt before showing
                // the error. Not for an explicit refusal from Kinoria (connection busy…).
                val refused = error.cause is HttpDataSource.InvalidResponseCodeException
                val player = this@PlayerActivity.player
                if (!retried && !refused && player != null) {
                    retried = true
                    val at = player.currentPosition
                    showStatus(t("Reconnexion…", "Reconnecting…"))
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

    /** Kinoria-style progress bar: played part vermilion, ivory scrubber, rest dimmed. */
    private fun styleTimeBar() {
        val bar = view.findViewById<DefaultTimeBar>(androidx.media3.ui.R.id.exo_progress) ?: return
        bar.setPlayedColor(vermillon)
        bar.setScrubberColor(ivory)
        bar.setBufferedColor(Color.argb(110, 245, 242, 233))
        bar.setUnplayedColor(Color.argb(55, 255, 255, 255))
        if (live) {
            // Live: no 10 s skip, no bar, no counter (no start or end); the « En direct » badge replaces them.
            view.setShowRewindButton(false)
            view.setShowFastForwardButton(false)
            for (id in listOf(androidx.media3.ui.R.id.exo_progress, androidx.media3.ui.R.id.exo_position, androidx.media3.ui.R.id.exo_duration)) {
                view.findViewById<View>(id)?.visibility = View.GONE
            }
            // Counter block (position · duration): its separator was left alone on screen.
            resources.getIdentifier("exo_time", "id", packageName).takeIf { it != 0 }?.let { view.findViewById<View>(it)?.visibility = View.GONE }
        }
    }

    /**
     * Title (condensed capitals), episode and coloured format badges (4K ivory, HDR yellow, Dolby Vision purple,
     * immersive audio cyan), as in the mockup.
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
            // « En direct » badge from the mockup: ivory dot, capitals (never red).
            box.addView(TextView(this).apply {
                text = t("●  EN DIRECT", "●  LIVE")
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
     * Display refresh rate matched to the film's frame rate (23.976 → 23.976 or 24 Hz, 25 → 50 Hz…), at the same
     * resolution: no more 3:2 judder of a film at 60 Hz. Chosen once per playback, restored on exit.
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
        // Exact rate, otherwise a multiple (48 Hz for 24 fps, 50 Hz for 25 fps); the lowest wins.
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

    /** Readable message in the profile language: text returned by Kinoria (connection busy…), otherwise the player's cause. */
    private fun describe(e: PlaybackException): String {
        val cause = e.cause
        if (cause is HttpDataSource.InvalidResponseCodeException) {
            val body = String(cause.responseBody).trim()
            return body.ifBlank { t("Erreur du serveur (HTTP ${cause.responseCode}).", "Server error (HTTP ${cause.responseCode}).") }
        }
        if (cause is HttpDataSource.HttpDataSourceException) return t("Le serveur Kinoria ne répond pas.", "The Kinoria server is not responding.")
        return when (e.errorCode) {
            PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED, PlaybackException.ERROR_CODE_DECODING_FORMAT_EXCEEDS_CAPABILITIES ->
                t(
                    "${if (tv) "Cette TV" else "Cet appareil"} ne sait pas décoder l'image de ce fichier. Essayez une autre version du film.",
                    "This ${if (tv) "TV" else "device"} cannot decode this file's picture. Try another version of the movie.",
                )
            PlaybackException.ERROR_CODE_DECODER_INIT_FAILED, PlaybackException.ERROR_CODE_DECODER_QUERY_FAILED ->
                t(
                    "Le décodeur ${if (tv) "de la TV" else "de l'appareil"} n'a pas pu démarrer. Réessayez, ou choisissez une autre version.",
                    "The ${if (tv) "TV" else "device"}'s decoder could not start. Try again, or choose another version.",
                )
            PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED, PlaybackException.ERROR_CODE_PARSING_MANIFEST_MALFORMED ->
                t("Le fichier du fournisseur est illisible ou incomplet.", "The provider's file is unreadable or incomplete.")
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED, PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT ->
                t("La connexion au serveur Kinoria a été perdue.", "The connection to the Kinoria server was lost.")
            PlaybackException.ERROR_CODE_AUDIO_TRACK_INIT_FAILED, PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED ->
                t(
                    "La sortie son ${if (tv) "de la TV" else "de l'appareil"} a refusé ce format. Essayez une autre piste son.",
                    "The ${if (tv) "TV" else "device"}'s audio output refused this format. Try another audio track.",
                )
            else -> t("La lecture s'est arrêtée (${e.errorCodeName}).", "Playback stopped (${e.errorCodeName}).")
        }
    }

    /** Phone: status and navigation bars hidden, brought back by swiping from the edge. */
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

    /** Live TV on a phone: a clear swipe up (next channel) or down (previous). */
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
        // Live: zap to the neighbouring channel (the page opens the next one), no time skip.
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
        // Controls hidden: ←/→ go back or forward 10 s (then show the controls).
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

    /** Sends the position to the server (the page's session cookie). */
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
                // the next save will catch up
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

    // Home key or another app: position saved and stream stopped (provider connection freed);
    // then back to the title's page, where « Reprendre » resumes at the right spot.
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

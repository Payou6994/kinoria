package app.kinoria.tv

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.app.Activity
import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.ForegroundColorSpan
import android.util.Rational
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
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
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
import androidx.media3.ui.PlayerView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.Locale
import kotlin.concurrent.thread
import kotlin.math.abs
import kotlin.math.roundToInt

/**
 * Native player (Media3): plays the original file served by Kinoria (?direct=1), with the TV decoders
 * (Dolby Vision, AC3 / E-AC3 / Atmos, image subtitles…), with no conversion by the server.
 *
 * High fidelity:
 * - audio: the TV or the amplifier receives the original audio when it can handle it; otherwise the Media3 FFmpeg
 *   decoder decodes it (TrueHD, DTS-HD…) to multichannel: never silent;
 * - video: the display refresh rate follows the film's frame rate (23.976 fps without judder), then is restored;
 * - playback: enlarged buffer (up to 2 minutes, memory-capped), fallback to another video decoder.
 *
 * Interface (#137): the Kinoria player of the mockup (docs/maquette-avant-premiere.html, section « Lecteur Kinoria »)
 * instead of the Media3 controls: top bar (back, title, quality pills), vermilion track, controls, one panel for
 * the audio and subtitles. Controls hide after 4 s of playback.
 * - TV: OK pauses and shows the controls; ← / → go back or forward 10 s when they are hidden, otherwise move between
 *   the buttons; Back closes the panel, then hides the controls, then quits.
 * - Phone or tablet (#113): full-screen landscape, a tap shows or hides the controls (large ones in the centre),
 *   double tap on the left or right third: 10 s; picture in picture; the Back gesture closes.
 *
 * Live TV (live: true): the original channel (MPEG-TS from the shared stream, a single connection),
 * original 5.1 audio, interlaced video deinterlaced by the TV. No track: the channel banner (logo, number, current
 * programme and its progress, next one), shown on each channel and with OK; channel + / − or ↑ / ↓ (swipe on a
 * phone) send { zap: ±1 } back to the page, which opens the neighbouring channel of the same list.
 *
 * Parameters (JSON sent by the page): url, title, subtitle, quality, live, startMs, durationMs, progressUrl, episode,
 * audioLang, subtitleLang, lang, introStart, introEnd, creditsStart (seconds, -1 when unknown); live: number, logoUrl, guideUrl;
 * eventsUrl, seriesId, episodeUuid, season: where to report what the viewer does around the credits (ticket #278). The position is saved every 15 s and on exit; the
 * result (end, error) goes back to the page, which offers « Réessayer » and the next episode.
 *
 * Files: TrackPanel (audio, subtitles, speed), TrackLabels (track names), LiveBanner (channel banner),
 * PlaybackSetup (audio preference, buffer, error messages), PlayerUi (colours, fonts, track bar).
 */
@OptIn(markerClass = [UnstableApi::class])
class PlayerActivity : Activity() {
    private lateinit var view: PlayerView
    private lateinit var root: FrameLayout
    private lateinit var controls: FrameLayout
    private lateinit var top: LinearLayout
    private lateinit var track: TrackBar
    private lateinit var time: TextView
    private lateinit var panel: FrameLayout
    private lateinit var spinner: ProgressBar
    private lateinit var status: TextView
    private lateinit var flash: TextView
    private var bottom: View? = null
    private var playButtons = listOf<ImageView>()
    private var chip: View? = null
    private var forward: View? = null
    private var chipText: TextView? = null
    private var banner: LiveBanner? = null
    /** Opening and end credits of an episode, when the server knows them (CreditsOverlay.kt). */
    private var credits: CreditsOverlay? = null

    /** The credits overlay follows the position twice a second. */
    private val creditsTick = object : Runnable {
        override fun run() {
            val p = player ?: return
            credits?.update(p.currentPosition, shown, p.playWhenReady)
            handler.postDelayed(this, 500)
        }
    }

    /**
     * Long pause: the file is closed, which frees the subscription's connection for the other devices (it stayed held
     * as long as the pause); the position is kept, and saved.
     */
    private val freeConnection = Runnable {
        val p = player ?: return@Runnable
        if (p.playWhenReady || done) return@Runnable
        save(ended = false)
        freed = true
        p.stop()
    }
    private var freed = false

    private var player: ExoPlayer? = null
    private lateinit var args: JSONObject
    private var cookie: String? = null
    private val handler = Handler(Looper.getMainLooper())
    private var started = false
    private var done = false
    private var retried = false
    private var modeSet = false
    private var shown = false
    private var panelOpen = false
    /** Key whose release is swallowed (its press was used to show the controls). */
    private var swallowUp = 0

    /**
     * ← / → (or rewind / fast forward) held down (mockup: held, it speeds up): the target moves 10 s per
     * repeat, then 30 s, then 60 s, and the player follows it at most every 300 ms, then once more on release. Before,
     * the first press sought 10 s and the repeats moved the focus among the controls.
     */
    private var holdCode = 0
    private var holdTarget = 0L
    private var holdPending = false
    private val holdSeek = Runnable {
        holdPending = false
        seekTo(holdTarget)
    }

    private fun holdStep(repeat: Int): Long = when {
        repeat < 6 -> 10_000L
        repeat < 16 -> 30_000L
        else -> 60_000L
    }

    private fun holdRepeat(code: Int, repeat: Int) {
        val p = player ?: return
        val dur = p.duration.takeIf { it != C.TIME_UNSET && it > 0 } ?: Long.MAX_VALUE
        val back = code == KeyEvent.KEYCODE_DPAD_LEFT || code == KeyEvent.KEYCODE_MEDIA_REWIND
        holdTarget = (holdTarget + if (back) -holdStep(repeat) else holdStep(repeat)).coerceIn(0, dur)
        if (bottom != null) {
            track.update(holdTarget, p.bufferedPosition, dur)
            showTime(holdTarget, dur)
        }
        if (!holdPending) {
            holdPending = true
            handler.postDelayed(holdSeek, 300)
        }
        bump()
    }

    private val live by lazy { args.optBoolean("live") }
    /** Profile language sent by the page ("fr", "en"); the device language without it. */
    private val lang by lazy { args.optString("lang") }
    private val uiLocale by lazy { if (french(lang)) Locale.FRENCH else Locale.ENGLISH }

    private fun t(fr: String, en: String) = tr(fr, en, lang)
    private val labels by lazy { TrackLabels(uiLocale, lang) }
    private val trackPanel by lazy { TrackPanel(this, tv, live, lang, uiLocale, labels) { player } }
    private val tv by lazy { isTelevision() }
    private val canPip by lazy {
        !tv && Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
    }

    private val tick = object : Runnable {
        override fun run() {
            save()
            handler.postDelayed(this, 15_000)
        }
    }

    /** Track and time refreshed twice a second while the controls are on screen. */
    private val progress = object : Runnable {
        override fun run() {
            refreshProgress()
            if (shown) handler.postDelayed(this, 500)
        }
    }

    private val resetRetry = Runnable { retried = false }

    /**
     * A file cut by the provider before its end also reaches STATE_ENDED: before 95 % of the known duration it is an
     * interruption, not the end (the episode was marked watched and the next one started).
     */
    private fun cutShort(p: ExoPlayer): Boolean {
        // The file's own duration (header) first: the catalogue's can differ from the file.
        val dur = p.duration.takeIf { it != C.TIME_UNSET && it > 0 } ?: args.optLong("durationMs", 0).takeIf { it > 0 } ?: return false
        return p.currentPosition < dur * 95 / 100
    }

    private val autoHide = Runnable {
        val p = player
        if (live) hideControls()
        else if (started && p != null && p.playWhenReady && !panelOpen && !track.dragging) hideControls()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Ui.fonts(this)
        args = JSONObject(intent.getStringExtra(EXTRA_JSON) ?: "{}")
        val url = args.optString("url")
        cookie = CookieManager.getInstance().getCookie(url)

        view = PlayerView(this).apply {
            setBackgroundColor(Color.BLACK)
            useController = false
            // Paused, the screensaver may come: a still picture marks an OLED panel (see onPlayWhenReadyChanged).
            keepScreenOn = true
            setShutterBackgroundColor(Color.BLACK)
        }
        buildUi()
        if (!tv) immersive()

        val http = DefaultHttpDataSource.Factory()
            .setUserAgent("KinoriaTV")
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(30_000)
            .setReadTimeoutMs(60_000)
            // Accept-Language: Kinoria's refusals (connection busy…) come back in the profile language.
            .setDefaultRequestProperties(requestHeaders())
        // Audio: TV decoders first (original audio to the amplifier when it takes it), FFmpeg decoder as fallback
        // (TrueHD, DTS, DTS-HD… decoded to multichannel rather than a skipped track). Video: fallback to another decoder.
        val renderers = DefaultRenderersFactory(this)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
        // Buffer: 30 s to 2 min of film ahead, capped at 160 MB (a 4K remux exceeds 60 Mb/s). The buffer lives in the
        // Java heap with the page: measured on the Fire TV (192 MB limit, ~70 MB already used), a full 160 MB buffer
        // would not fit. largeHeap (manifest) raises the limit; the cap also follows the limit actually granted.
        val load = DefaultLoadControl.Builder()
            .setBufferDurationsMs(30_000, 120_000, 2_500, 5_000)
            .setTargetBufferBytes(bufferBytes())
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
            .setPreferredAudioMimeTypes(*audioPreference(this, movie))
        args.optString("audioLang").takeIf { it.isNotBlank() }?.let { params.setPreferredAudioLanguage(it) }
        args.optString("subtitleLang").takeIf { it.isNotBlank() && it != "off" }?.let { params.setPreferredTextLanguage(it) }
        p.trackSelectionParameters = params.build()

        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                spinner.visibility = if (state == Player.STATE_BUFFERING || (state == Player.STATE_IDLE && !started)) View.VISIBLE else View.GONE
                if (state == Player.STATE_READY && !started) {
                    started = true
                    handler.postDelayed(tick, 15_000)
                    scheduleHide()
                }
                if (state == Player.STATE_READY) matchFrameRate(p.videoFormat)
                // Playing again after a reconnection: after 30 s of healthy playback, the next cut gets its own retry
                // (previously, the second cut of a long film or evening ended playback).
                if (state == Player.STATE_READY && retried) {
                    handler.removeCallbacks(resetRetry)
                    handler.postDelayed(resetRetry, 30_000)
                }
                if (state == Player.STATE_ENDED) {
                    finishWith(
                        when {
                            live -> JSONObject().put("error", t("La chaîne s'est interrompue.", "The channel stopped."))
                            cutShort(p) -> JSONObject().put(
                                "error",
                                t("La lecture s'est arrêtée avant la fin : le fournisseur a coupé le fichier.", "Playback stopped before the end: the provider cut the file."),
                            )
                            else -> JSONObject().put("ended", true)
                        },
                    )
                }
            }

            override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                refreshPlayIcons()
                view.keepScreenOn = playWhenReady || live
                handler.removeCallbacks(freeConnection)
                if (!playWhenReady && !live) handler.postDelayed(freeConnection, PAUSE_FREES_MS)
                // Playing again after a long pause: the file is opened again where it was.
                if (playWhenReady && freed) {
                    freed = false
                    p.prepare()
                }
                // Paused: the controls stay on screen; playing again: they hide after 4 s.
                if (playWhenReady) scheduleHide() else if (started && !live && !isInPip() && !done) showControls(keepFocus = true)
            }

            override fun onTracksChanged(tracks: Tracks) {
                refreshChip()
                if (panelOpen) trackPanel.fill()
                // Picture the device cannot decode (Dolby Vision profile 7 without its decoder, VC-1…): the sound played on a
                // black screen, without a word.
                val video = tracks.groups.filter { it.type == C.TRACK_TYPE_VIDEO }
                val noPicture = video.isNotEmpty() && video.none { it.isSupported }
                // No playable audio track (neither by the TV nor by the fallback decoder): say so instead of a silent film.
                val audio = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
                // It stays on screen while the film is silent (it used to vanish after 6 s).
                if (noPicture) {
                    showStatus(
                        t(
                            "L'image de ce fichier n'est pas lisible sur ${if (tv) "cette TV" else "cet appareil"}. Essayez une autre version.",
                            "The picture of this file cannot be played on this ${if (tv) "TV" else "device"}. Try another version.",
                        ),
                        sticky = true,
                    )
                } else if (audio.isNotEmpty() && audio.none { it.isSupported }) {
                    showStatus(
                        t(
                            "Aucune piste son de ce fichier n'est lisible sur ${if (tv) "cette TV" else "cet appareil"}.",
                            "No audio track of this file can be played on this ${if (tv) "TV" else "device"}.",
                        ),
                        sticky = true,
                    )
                } else if (statusSticky) {
                    hideStatus.run()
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
                finishWith(JSONObject().put("error", describePlaybackError(error, tv, lang)))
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
        refreshPlayIcons()
        refreshChip()
        showControls()
        banner?.load()
        if (credits != null) handler.post(creditsTick)
    }

    /** « Épisode suivant »: back to the page, which opens the next episode. */
    private fun playNext() {
        finishWith(JSONObject().put("next", true))
    }


    private fun requestHeaders(): Map<String, String> =
        mapOf("Accept-Language" to if (french(lang)) "fr" else "en") + (cookie?.let { mapOf("Cookie" to it) } ?: emptyMap())

    private fun dp(v: Int) = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics).toInt()

    private fun match() = FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)

    // ---- Interface ----------------------------------------------------------------------------------------------

    private fun buildUi() {
        root = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            isFocusable = true // keeps the remote keys when the controls are hidden
        }
        root.addView(view, match())
        // Touch layer (phone): taps, double taps and swipes on the picture, under the controls.
        root.addView(View(this).apply { setOnTouchListener { _, e -> gestures.onTouchEvent(e) } }, match())

        controls = FrameLayout(this)
        top = topBar()
        controls.addView(top, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP))
        if (live) {
            val b = LiveBanner(this, args, tv, lang, uiLocale, ::requestHeaders, handler) { done }
            banner = b
            controls.addView(b.view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM))
        } else {
            val b = bottomBar()
            bottom = b
            controls.addView(b, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM))
            if (!tv) controls.addView(centerControls(), FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER))
        }
        root.addView(controls, match())

        panel = trackPanel.view
        root.addView(panel, FrameLayout.LayoutParams((resources.displayMetrics.widthPixels * if (tv) 0.56 else 0.7).toInt(), ViewGroup.LayoutParams.MATCH_PARENT, Gravity.END))

        spinner = ProgressBar(this).apply {
            isIndeterminate = true
            indeterminateTintList = ColorStateList.valueOf(Ui.ivory)
        }
        root.addView(spinner, FrameLayout.LayoutParams(dp(48), dp(48), Gravity.CENTER))
        status = TextView(this).apply {
            textSize = 18f
            setTextColor(Ui.ivory)
            setShadowLayer(6f, 0f, 1f, Color.BLACK)
            visibility = View.GONE
        }
        root.addView(status, FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL).apply { bottomMargin = dp(150) })
        flash = TextView(this).apply {
            textSize = 20f
            typeface = Ui.condensed
            setTextColor(Ui.ivory)
            setShadowLayer(8f, 0f, 1f, Color.BLACK)
            visibility = View.GONE
        }
        root.addView(flash, FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER_VERTICAL))
        if (!live) {
            // Seconds from the page, -1 when unknown.
            val ms = { v: Double -> if (v < 0) -1L else (v * 1000).toLong() }
            credits = CreditsOverlay(this, tv, lang, ms(args.optDouble("introStart", -1.0)), ms(args.optDouble("introEnd", -1.0)),
                ms(args.optDouble("creditsStart", -1.0)), args.optString("nextTitle"),
                handler, { to -> player?.let { report("skip-intro", it.currentPosition, to); it.seekTo(to) } },
                { byViewer -> if (byViewer) player?.let { report("skip-credits", it.currentPosition) }; playNext() }).also { it.attach(root) }
        }
        setContentView(root)
    }

    private fun iconButton(icon: Int, sizeDp: Int, main: Boolean = false, onClick: () -> Unit) = ImageView(this).apply {
        setImageResource(icon)
        imageTintList = ColorStateList.valueOf(if (main) Ui.bg else Color.WHITE)
        background = Ui.button(this@PlayerActivity, if (main) Ui.ivory else Color.TRANSPARENT)
        val pad = dp(sizeDp) * 3 / 10
        setPadding(pad, pad, pad, pad)
        scaleType = ImageView.ScaleType.FIT_CENTER
        isFocusable = true
        isClickable = true
        setOnClickListener {
            onClick()
            bump()
        }
        layoutParams = LinearLayout.LayoutParams(dp(sizeDp), dp(sizeDp))
    }

    private fun pill(text: String) = TextView(this).apply {
        this.text = "●  " + text.uppercase(uiLocale)
        setTextColor(Ui.pillColor(text))
        textSize = 12f
        typeface = Ui.condensed
        letterSpacing = 0.06f
        setBackgroundColor(Color.argb(217, 28, 28, 32))
        setPadding(dp(8), dp(4), dp(8), dp(4))
    }

    private fun spacer() = View(this).apply { layoutParams = LinearLayout.LayoutParams(0, 1, 1f) }

    /** Top bar: back, title and episode, quality pills (live: « En direct »), picture in picture on a phone. */
    private fun topBar(): LinearLayout {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.TOP
            background = Ui.shade(true)
            if (tv) setPadding(dp(40), dp(24), dp(40), dp(56)) else setPadding(dp(16), dp(12), dp(16), dp(40))
        }
        // Back button: always on a phone (live too: there was no way out but the system gesture).
        if (!live || !tv) bar.addView(iconButton(R.drawable.k_back, 48) { finishWith(JSONObject()) }.apply { contentDescription = t("Retour", "Back") })
        val titles = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(if (live) 0 else 8), dp(6), dp(12), 0)
        }
        if (!live) {
            titles.addView(TextView(this).apply {
                text = args.optString("title").uppercase(uiLocale)
                typeface = Ui.condensedBlack
                textSize = if (tv) 26f else 22f
                setTextColor(Ui.ivory)
                maxLines = 1
            })
            args.optString("subtitle").takeIf { it.isNotBlank() }?.let { sub ->
                titles.addView(TextView(this).apply {
                    text = sub
                    textSize = 15f
                    setTextColor(Color.argb(191, 245, 242, 233))
                    maxLines = 1
                })
            }
        }
        bar.addView(titles, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        val pills = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(10), 0, 0)
        }
        args.optString("quality").split(" · ").filter { it.isNotBlank() }.forEach { q ->
            pills.addView(pill(q), LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(6) })
        }
        if (live) {
            val replay = args.optLong("replayFrom", 0) > 0
            // « En direct » badge of the mockup: ivory dot that pulses (it was still), capitals, never red.
            // The animator follows the system's animation scale (off when animations are turned off).
            if (!replay) {
                val dot = TextView(this).apply {
                    text = "●"
                    textSize = 12f
                    setTextColor(Ui.ivory)
                }
                ObjectAnimator.ofFloat(dot, View.ALPHA, 1f, 0.3f).apply {
                    duration = 800
                    repeatMode = ValueAnimator.REVERSE
                    repeatCount = ValueAnimator.INFINITE
                    start()
                }
                pills.addView(dot, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(14) })
            }
            pills.addView(TextView(this).apply {
                // Replay from the archive: a framed « Revoir » instead of the dot.
                text = if (replay) t("REVOIR", "REPLAY") else t("EN DIRECT", "LIVE")
                if (replay) {
                    background = GradientDrawable().apply { setStroke(dp(1), Ui.ivory) }
                    setPadding(dp(9), dp(3), dp(9), dp(3))
                }
                textSize = 12f
                letterSpacing = 0.12f
                typeface = Ui.condensed
                setTextColor(Ui.ivory)
            }, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(8) })
            // Audio and subtitles of the channel (several languages on some channels).
            pills.addView(iconButton(R.drawable.k_subs, 48) { openPanel() }.apply { contentDescription = t("Audio et sous-titres", "Audio and subtitles") },
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(10) })
        }
        bar.addView(pills)
        if (canPip) bar.addView(iconButton(R.drawable.k_pip, 48) { enterPip() }.apply { contentDescription = t("Image dans l'image", "Picture in picture") })
        return bar
    }

    /** Bottom bar: track, then (TV) back 10 s, play / pause, forward 10 s, time, menu; (phone) time and menu. */
    private fun bottomBar(): LinearLayout {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = Ui.shade(false)
            if (tv) setPadding(dp(36), dp(64), dp(36), dp(24)) else setPadding(dp(12), dp(48), dp(12), dp(10))
        }
        track = TrackBar(this).apply {
            onSeek = { ms -> seekTo(ms); refreshProgress() }
            onScrub = { ms -> showTime(ms, duration) }
            onInteract = { bump() }
        }
        bar.addView(track, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(32)))
        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(6), 0, 0)
        }
        if (tv) {
            row.addView(iconButton(R.drawable.k_rewind, 56) { seekBy(-10_000) }.apply { contentDescription = t("Reculer de 10 secondes", "Back 10 seconds") })
            val play = iconButton(R.drawable.k_pause, 64, main = true) { togglePlay() }
            playButtons = playButtons + play
            row.addView(play)
            val fwd = iconButton(R.drawable.k_forward, 56) { seekBy(10_000) }.apply {
                id = View.generateViewId()
                contentDescription = t("Avancer de 10 secondes", "Forward 10 seconds")
            }
            forward = fwd
            row.addView(fwd)
        }
        time = TextView(this).apply {
            textSize = 15f
            setTextColor(Color.WHITE)
            typeface = Ui.condensed
            setPadding(dp(12), 0, 0, 0)
        }
        row.addView(time)
        row.addView(spacer())
        val c = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            background = Ui.button(this@PlayerActivity, Color.TRANSPARENT, Color.argb(140, 255, 255, 255), 1)
            setPadding(dp(18), dp(14), dp(20), dp(14))
            isFocusable = true
            isClickable = true
            contentDescription = t("Audio et sous-titres", "Audio and subtitles")
            setOnClickListener { openPanel() }
        }
        c.addView(ImageView(this).apply {
            setImageResource(R.drawable.k_subs)
            imageTintList = ColorStateList.valueOf(Color.WHITE)
        }, LinearLayout.LayoutParams(dp(22), dp(22)))
        chipText = TextView(this).apply {
            textSize = 13f
            letterSpacing = 0.06f
            typeface = Ui.condensed
            setTextColor(Color.WHITE)
            setPadding(dp(8), 0, 0, 0)
        }
        c.addView(chipText)
        chip = c
        // The time between them is not focusable: → from « forward 10 s » goes straight to the menu, and back.
        c.id = View.generateViewId()
        forward?.let { f ->
            f.nextFocusRightId = c.id
            c.nextFocusLeftId = f.id
        }
        row.addView(c)
        if (args.optString("nextTitle").isNotBlank()) {
            // Next episode during the whole episode, on every device (mockup).
            val n = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                background = Ui.button(this@PlayerActivity, Color.TRANSPARENT, Color.argb(140, 255, 255, 255), 1)
                setPadding(dp(18), dp(14), dp(20), dp(14))
                isFocusable = true
                isClickable = true
                contentDescription = t("Épisode suivant", "Next episode")
                setOnClickListener { player?.let { report("skip-credits", it.currentPosition) }; playNext() }
            }
            n.addView(ImageView(this).apply {
                setImageResource(R.drawable.k_next)
                imageTintList = ColorStateList.valueOf(Color.WHITE)
            }, LinearLayout.LayoutParams(dp(20), dp(20)))
            n.addView(TextView(this).apply {
                text = t("ÉPISODE SUIVANT", "NEXT EPISODE")
                textSize = 13f
                letterSpacing = 0.06f
                typeface = Ui.condensed
                setTextColor(Color.WHITE)
                setPadding(dp(8), 0, 0, 0)
            })
            row.addView(n, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(8) })
        }
        bar.addView(row)
        return bar
    }

    /** Phone: large back 10 s, play / pause and forward 10 s in the centre, under the thumb. */
    private fun centerControls(): LinearLayout {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        box.addView(iconButton(R.drawable.k_rewind, 64) { seekBy(-10_000) }.apply { contentDescription = t("Reculer de 10 secondes", "Back 10 seconds") })
        val play = iconButton(R.drawable.k_pause, 80, main = true) { togglePlay() }
        play.layoutParams = LinearLayout.LayoutParams(dp(80), dp(80)).apply {
            leftMargin = dp(40)
            rightMargin = dp(40)
        }
        playButtons = playButtons + play
        box.addView(play)
        box.addView(iconButton(R.drawable.k_forward, 64) { seekBy(10_000) }.apply { contentDescription = t("Avancer de 10 secondes", "Forward 10 seconds") })
        return box
    }

    private fun refreshPlayIcons() {
        val playing = player?.playWhenReady == true
        val label = if (playing) t("Pause", "Pause") else t("Lecture", "Play")
        for (b in playButtons) {
            b.setImageResource(if (playing) R.drawable.k_pause else R.drawable.k_play)
            b.contentDescription = label
        }
    }

    private fun refreshProgress() {
        val p = player ?: return
        if (live || bottom == null) return
        val dur = p.duration.takeIf { it != C.TIME_UNSET && it > 0 } ?: args.optLong("durationMs", 0)
        track.update(p.currentPosition, p.bufferedPosition, dur)
        if (!track.dragging) showTime(p.currentPosition, dur)
    }

    /** « 54:12 / 2:22:04 », the duration dimmed. */
    private fun showTime(pos: Long, dur: Long) {
        val s = SpannableStringBuilder(Ui.clock(pos))
        if (dur > 0) {
            val at = s.length
            s.append(" / ").append(Ui.clock(dur))
            s.setSpan(ForegroundColorSpan(Color.argb(153, 255, 255, 255)), at, s.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        time.text = s
    }

    /** Menu button: language and format of the audio being played (TV), « Audio » on a phone. */
    private fun refreshChip() {
        val c = chipText ?: return
        if (!tv) {
            c.text = t("AUDIO", "AUDIO")
            return
        }
        val f = selectedFormat(C.TRACK_TYPE_AUDIO)
        c.text = if (f == null) {
            t("AUDIO ET SOUS-TITRES", "AUDIO AND SUBTITLES")
        } else {
            listOfNotNull(labels.langName(f.language), labels.codecAndChannels(f).takeIf { it.isNotBlank() }).joinToString(" · ").uppercase(uiLocale)
        }
    }

    private fun selectedFormat(type: Int): Format? {
        val g = player?.currentTracks?.groups?.firstOrNull { it.type == type && it.isSelected } ?: return null
        for (i in 0 until g.length) if (g.isTrackSelected(i)) return g.getTrackFormat(i)
        return null
    }

    // ---- Controls on screen -------------------------------------------------------------------------------------

    private fun showControls(focus: View? = null, keepFocus: Boolean = false) {
        if (isInPip()) return
        val wasShown = shown
        controls.visibility = View.VISIBLE
        shown = true
        if (live) banner?.refresh()
        handler.removeCallbacks(progress)
        handler.post(progress)
        if (tv && !panelOpen && !(wasShown && keepFocus)) {
            (focus ?: playButtons.firstOrNull() ?: top.getChildAt(0))?.requestFocus()
        }
        scheduleHide()
    }

    private fun hideControls() {
        if (panelOpen) return
        controls.visibility = View.GONE
        shown = false
        handler.removeCallbacks(progress)
        root.requestFocus()
    }

    private fun scheduleHide() {
        handler.removeCallbacks(autoHide)
        handler.postDelayed(autoHide, if (live) 5000 else 4000)
    }

    /** Any action by the user: the controls stay for another 4 s. */
    private fun bump() {
        if (shown) scheduleHide()
    }

    private fun togglePlay() {
        val p = player ?: return
        p.playWhenReady = !p.playWhenReady
        refreshPlayIcons()
    }

    private fun seekBy(ms: Long) {
        val p = player ?: return
        val dur = p.duration.takeIf { it != C.TIME_UNSET && it > 0 } ?: Long.MAX_VALUE
        seekTo((p.currentPosition + ms).coerceIn(0, dur))
        refreshProgress()
    }

    /** A seek asked by the viewer: reported (credits events), then done. */
    private fun seekTo(ms: Long) {
        val p = player ?: return
        report("seek", p.currentPosition, ms)
        p.seekTo(ms)
    }

    private fun flash(text: String, left: Boolean) {
        flash.text = text
        flash.layoutParams = (flash.layoutParams as FrameLayout.LayoutParams).apply {
            gravity = Gravity.CENTER_VERTICAL or if (left) Gravity.START else Gravity.END
            leftMargin = dp(64)
            rightMargin = dp(64)
        }
        flash.visibility = View.VISIBLE
        handler.removeCallbacks(hideFlash)
        handler.postDelayed(hideFlash, 700)
    }

    private val hideFlash = Runnable { flash.visibility = View.GONE }

    // ---- Audio and subtitles panel (TrackPanel.kt) ---------------------------------------------------------------

    private fun openPanel() {
        // Live too (audio and subtitles of the channel): only the speed row is left out (TrackPanel).
        if (player == null) return
        panelOpen = true
        trackPanel.focusType = C.TRACK_TYPE_AUDIO
        trackPanel.fill()
        panel.visibility = View.VISIBLE
        bottom?.visibility = View.GONE
        top.alpha = 0.35f
        top.descendantFocusability = ViewGroup.FOCUS_BLOCK_DESCENDANTS
        handler.removeCallbacks(autoHide)
    }

    private fun closePanel() {
        if (!panelOpen) return
        panelOpen = false
        panel.visibility = View.GONE
        bottom?.visibility = View.VISIBLE
        top.alpha = 1f
        top.descendantFocusability = ViewGroup.FOCUS_AFTER_DESCENDANTS
        showControls(focus = chip)
    }

    // ---- Status, frame rate, errors -----------------------------------------------------------------------------

    /** Message over the picture, hidden after 6 s; sticky: until the situation changes (hideStatus). */
    private fun showStatus(text: String, sticky: Boolean = false) {
        status.text = text
        status.visibility = View.VISIBLE
        statusSticky = sticky
        handler.removeCallbacks(hideStatus)
        if (!sticky) handler.postDelayed(hideStatus, 6000)
    }

    private var statusSticky = false

    private val hideStatus = Runnable {
        status.visibility = View.GONE
        statusSticky = false
    }

    /**
     * Display refresh rate matched to the film's frame rate (23.976 → 23.976 or 24 Hz, 25 → 50 Hz…), at the same
     * resolution: no more 3:2 judder of a film at 60 Hz. Chosen once per playback, restored on exit.
     */
    private fun matchFrameRate(format: Format?) {
        if (!tv || modeSet || Build.VERSION.SDK_INT < Build.VERSION_CODES.M) return
        // MKV and live TS often leave Format.frameRate unset: the rate from the technical details then.
        val fps = format?.frameRate?.takeIf { it > 0f } ?: args.optDouble("frameRate", 0.0).toFloat()
        if (fps <= 0f) return
        modeSet = true
        @Suppress("DEPRECATION")
        val display = windowManager.defaultDisplay ?: return
        val current = display.mode
        val candidates = display.supportedModes.filter {
            it.physicalWidth == current.physicalWidth && it.physicalHeight == current.physicalHeight
        }
        // Exact rate, otherwise a multiple (48 Hz for 24 fps, 50 Hz for 25 fps): the closest match first (23.976 Hz
        // rather than 24 Hz for a 23.976 fps film), then the lowest rate.
        val drift = { m: android.view.Display.Mode -> val ratio = m.refreshRate / fps; abs(ratio - ratio.roundToInt()) }
        val best = candidates
            .filter { m -> drift(m) < 0.01f && (m.refreshRate / fps).roundToInt() >= 1 }
            .minWithOrNull(compareBy<android.view.Display.Mode>({ (drift(it) * 10_000).roundToInt() }, { it.refreshRate })) ?: return
        if (best.modeId == current.modeId) return
        window.attributes = window.attributes.apply { preferredDisplayModeId = best.modeId }
    }

    private fun restoreDisplayMode() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M && modeSet) {
            window.attributes = window.attributes.apply { preferredDisplayModeId = 0 }
        }
    }

    // ---- Phone: immersive mode, gestures, picture in picture ----------------------------------------------------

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

    /**
     * Gestures on the picture: a tap shows or hides the controls (live: the banner); double tap on the left or right
     * third: back or forward 10 s, in the centre: pause; live: a clear swipe up (next channel) or down (previous).
     */
    private val gestures by lazy {
        GestureDetector(this, object : GestureDetector.SimpleOnGestureListener() {
            override fun onDown(e: MotionEvent) = true

            override fun onSingleTapConfirmed(e: MotionEvent): Boolean {
                when {
                    isInPip() -> return false
                    panelOpen -> closePanel()
                    shown -> hideControls()
                    else -> showControls()
                }
                return true
            }

            override fun onDoubleTap(e: MotionEvent): Boolean {
                if (live || isInPip()) return false
                val w = root.width
                when {
                    e.x < w / 3f -> {
                        seekBy(-10_000)
                        flash("‹‹  10 s", left = true)
                    }
                    e.x > 2 * w / 3f -> {
                        seekBy(10_000)
                        flash("10 s  ››", left = false)
                    }
                    else -> togglePlay()
                }
                return true
            }

            override fun onFling(e1: MotionEvent?, e2: MotionEvent, velocityX: Float, velocityY: Float): Boolean {
                if (!live) return false
                val start = e1 ?: return false
                val dy = e2.y - start.y
                if (abs(dy) < dp(80) || abs(velocityY) < 2 * abs(velocityX)) return false
                finishWith(JSONObject().put("zap", if (dy < 0) 1 else -1))
                return true
            }
        })
    }

    private fun isInPip() = Build.VERSION.SDK_INT >= Build.VERSION_CODES.N && isInPictureInPictureMode

    /** Picture in picture (phone): the picture keeps playing in a corner, at its own aspect ratio. */
    private fun enterPip() {
        if (!canPip || Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val v = player?.videoSize
        val w = v?.width?.takeIf { it > 0 } ?: 16
        val h = v?.height?.takeIf { it > 0 } ?: 9
        // Android accepts ratios between 1:2.39 and 2.39:1.
        val ratio = (w.toFloat() / h).coerceIn(1 / 2.39f, 2.39f)
        val params = PictureInPictureParams.Builder().setAspectRatio(Rational((ratio * 1000).toInt(), 1000)).build()
        closePanel()
        hideControls()
        enterPictureInPictureMode(params)
    }

    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        if (isInPictureInPictureMode) {
            controls.visibility = View.GONE
            shown = false
        } else {
            immersive()
            showControls()
        }
    }

    // ---- Remote control -----------------------------------------------------------------------------------------

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val p = player ?: return super.dispatchKeyEvent(event)
        val down = event.action == KeyEvent.ACTION_DOWN
        val code = event.keyCode
        if (!down && code == holdCode) {
            // Key released after holding it: the last target, at once.
            holdCode = 0
            handler.removeCallbacks(holdSeek)
            holdPending = false
            seekTo(holdTarget)
        }
        if (!down && code == swallowUp) {
            swallowUp = 0
            return true
        }
        if (down && code == holdCode && event.repeatCount > 0 && !live) {
            holdRepeat(code, event.repeatCount)
            return true
        }
        credits?.let { c ->
            if (c.cardShown) {
                // Next episode card: its buttons keep the arrows and OK; Back closes it.
                if (code == KeyEvent.KEYCODE_BACK) {
                    if (!down) c.closeCard()
                    return true
                }
                if (code in OK_KEYS || code == KeyEvent.KEYCODE_DPAD_LEFT || code == KeyEvent.KEYCODE_DPAD_RIGHT) {
                    return super.dispatchKeyEvent(event)
                }
            } else if (c.skipShown && !shown && code in OK_KEYS) {
                // « Passer le générique » alone on screen: OK skips the opening credits.
                if (down) {
                    c.skipNow()
                    swallowUp = code
                }
                return true
            }
        }
        when (code) {
            KeyEvent.KEYCODE_BACK -> {
                if (!down) back()
                return true
            }
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY, KeyEvent.KEYCODE_MEDIA_PAUSE -> {
                if (down && !live) {
                    p.playWhenReady = when (code) {
                        KeyEvent.KEYCODE_MEDIA_PLAY -> true
                        KeyEvent.KEYCODE_MEDIA_PAUSE -> false
                        else -> !p.playWhenReady
                    }
                    refreshPlayIcons()
                    showControls(keepFocus = true)
                }
                return true
            }
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD, KeyEvent.KEYCODE_MEDIA_REWIND -> {
                if (down && !live && event.repeatCount == 0) {
                    seekBy(if (code == KeyEvent.KEYCODE_MEDIA_REWIND) -10_000 else 10_000)
                    showControls(keepFocus = true)
                    holdCode = code
                    holdTarget = p.currentPosition
                }
                return true
            }
            KeyEvent.KEYCODE_CAPTIONS -> {
                if (down) {
                    showControls()
                    openPanel()
                }
                return true
            }
        }
        // The audio panel keeps its arrows (live too).
        if (panelOpen) return super.dispatchKeyEvent(event)
        if (live && code == KeyEvent.KEYCODE_MENU) {
            if (down) {
                showControls()
                openPanel()
            }
            return true
        }
        if (live) {
            // Live: channel + / − or ↑ / ↓ change channel (the page opens the neighbouring one); OK and ← / → show the
            // banner.
            val step = when (code) {
                KeyEvent.KEYCODE_CHANNEL_UP, KeyEvent.KEYCODE_DPAD_DOWN -> 1
                KeyEvent.KEYCODE_CHANNEL_DOWN, KeyEvent.KEYCODE_DPAD_UP -> -1
                else -> 0
            }
            if (step != 0) {
                if (down) finishWith(JSONObject().put("zap", step))
                return true
            }
            if (code in OK_KEYS || code == KeyEvent.KEYCODE_DPAD_LEFT || code == KeyEvent.KEYCODE_DPAD_RIGHT) {
                if (down) showControls()
                return true
            }
            return super.dispatchKeyEvent(event)
        }
        if (panelOpen) return super.dispatchKeyEvent(event)
        if (!shown && down) {
            when (code) {
                KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    seekBy(if (code == KeyEvent.KEYCODE_DPAD_LEFT) -10_000 else 10_000)
                    showControls()
                    swallowUp = code
                    holdCode = code
                    holdTarget = p.currentPosition
                    return true
                }
                in OK_KEYS -> {
                    togglePlay()
                    showControls()
                    swallowUp = code
                    return true
                }
                KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN, KeyEvent.KEYCODE_MENU -> {
                    showControls()
                    swallowUp = code
                    return true
                }
            }
        }
        if (down) bump()
        return super.dispatchKeyEvent(event)
    }

    /** Back: closes the panel, then hides the controls (TV), then quits. */
    private fun back() {
        when {
            panelOpen -> closePanel()
            tv && shown && started && !live -> hideControls()
            else -> finishWith(JSONObject())
        }
    }

    // ---- Progress and exit --------------------------------------------------------------------------------------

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

    /**
     * What the viewer does around the credits (seek, skip-intro, skip-credits), sent to the server with the page's
     * session cookie: several viewings agreeing correct the episode's markers. Nothing when the page gave no address.
     */
    private fun report(kind: String, atMs: Long, targetMs: Long = -1) {
        val target = args.optString("eventsUrl")
        val uuid = args.optString("episodeUuid")
        if (!started || target.isBlank() || uuid.isBlank()) return
        val durMs = player?.duration?.takeIf { it != C.TIME_UNSET && it > 0 } ?: args.optLong("durationMs", 0)
        // A map, not JSONObject().put: the contract test reads those as what the player returns to the page.
        val body = JSONObject(
            mapOf(
                "title" to args.optLong("seriesId", 0), "uuid" to uuid, "season" to args.optInt("season", 0), "kind" to kind,
                "at" to atMs / 1000.0, "target" to (if (targetMs < 0) -1.0 else targetMs / 1000.0), "duration" to durMs / 1000.0,
            ),
        )
        val c = cookie
        thread {
            try {
                val conn = URL(target).openConnection() as HttpURLConnection
                conn.requestMethod = "POST"
                conn.doOutput = true
                conn.connectTimeout = 10_000
                conn.readTimeout = 10_000
                conn.setRequestProperty("Content-Type", "application/json")
                if (c != null) conn.setRequestProperty("Cookie", c)
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                conn.responseCode
                conn.disconnect()
            } catch (_: Exception) {
                // one viewing less: the correction waits for others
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
        handler.removeCallbacksAndMessages(null)
        restoreDisplayMode()
        player?.release()
        player = null
    }

    // Home key, another app, or the picture-in-picture window closed: position saved and stream stopped (provider
    // connection freed); then back to the title's page, where « Reprendre » resumes at the right spot.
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
        /** Pause after which the file is closed (freeConnection). */
        private const val PAUSE_FREES_MS = 5 * 60_000L
        private val OK_KEYS = setOf(KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER, KeyEvent.KEYCODE_BUTTON_A)
    }
}

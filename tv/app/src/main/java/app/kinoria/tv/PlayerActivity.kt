package app.kinoria.tv

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.app.Activity
import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.BitmapFactory
import android.graphics.Color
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
import android.widget.ScrollView
import android.widget.TextView
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.audio.AudioCapabilities
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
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
 * Live TV (ticket #85, live: true): the original channel (MPEG-TS from the shared stream, a single connection),
 * original 5.1 audio, interlaced video deinterlaced by the TV. No track: the channel banner (logo, number, current
 * programme and its progress, next one), shown on each channel and with OK; channel + / − or ↑ / ↓ (swipe on a
 * phone) send { zap: ±1 } back to the page, which opens the neighbouring channel of the same list.
 *
 * Parameters (JSON sent by the page): url, title, subtitle, quality, live, startMs, durationMs, progressUrl, episode,
 * audioLang, subtitleLang, lang; live: number, logoUrl, guideUrl. The position is saved every 15 s and on exit; the
 * result (end, error) goes back to the page, which offers « Réessayer » and the next episode.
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
    private lateinit var panelBody: LinearLayout
    private lateinit var spinner: ProgressBar
    private lateinit var status: TextView
    private lateinit var flash: TextView
    private var bottom: View? = null
    private var playButtons = listOf<ImageView>()
    private var chip: View? = null
    private var forward: View? = null
    private var chipText: TextView? = null
    private var banner: LiveBanner? = null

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
     * ← / → (or rewind / fast forward) held down (mockup: held, it speeds up; ticket #159): the target moves 10 s per
     * repeat, then 30 s, then 60 s, and the player follows it at most every 300 ms, then once more on release. Before,
     * the first press sought 10 s and the repeats moved the focus among the controls.
     */
    private var holdCode = 0
    private var holdTarget = 0L
    private var holdPending = false
    private val holdSeek = Runnable {
        holdPending = false
        player?.seekTo(holdTarget)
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
    /** Column focused again after a choice in the panel (C.TRACK_TYPE_AUDIO or C.TRACK_TYPE_TEXT). */
    private var panelFocusType = C.TRACK_TYPE_AUDIO

    private val live by lazy { args.optBoolean("live") }
    /** Profile language sent by the page ("fr", "en"); the device language without it. */
    private val lang by lazy { args.optString("lang") }
    private val uiLocale by lazy { if (french(lang)) Locale.FRENCH else Locale.ENGLISH }

    private fun t(fr: String, en: String) = tr(fr, en, lang)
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
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        args = JSONObject(intent.getStringExtra(EXTRA_JSON) ?: "{}")
        val url = args.optString("url")
        cookie = CookieManager.getInstance().getCookie(url)

        view = PlayerView(this).apply {
            setBackgroundColor(Color.BLACK)
            useController = false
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
            .setPreferredAudioMimeTypes(*audioPreference(movie))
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
                // (before the audit of 3 December 2026, the second cut of a long film or evening ended playback).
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
                // Paused: the controls stay on screen; playing again: they hide after 4 s.
                if (playWhenReady) scheduleHide() else if (started && !live && !isInPip() && !done) showControls(keepFocus = true)
            }

            override fun onTracksChanged(tracks: Tracks) {
                refreshChip()
                if (panelOpen) fillPanel()
                // No playable audio track (neither by the TV nor by the fallback decoder): say so instead of a silent film.
                val audio = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
                // It stays on screen while the film is silent (it used to vanish after 6 s, ticket #159).
                if (audio.isNotEmpty() && audio.none { it.isSupported }) {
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
        refreshPlayIcons()
        refreshChip()
        showControls()
        banner?.load()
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
            val b = LiveBanner()
            banner = b
            controls.addView(b.view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM))
        } else {
            val b = bottomBar()
            bottom = b
            controls.addView(b, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM))
            if (!tv) controls.addView(centerControls(), FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER))
        }
        root.addView(controls, match())

        panel = buildPanel()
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
        // Back button: always on a phone (live too: there was no way out but the system gesture, ticket #159).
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
            // « En direct » badge of the mockup: ivory dot that pulses (it was still, ticket #159), capitals, never red.
            // The animator follows the system's animation scale (off when animations are turned off).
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
            pills.addView(TextView(this).apply {
                text = t("EN DIRECT", "LIVE")
                textSize = 12f
                letterSpacing = 0.12f
                typeface = Ui.condensed
                setTextColor(Ui.ivory)
            }, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { leftMargin = dp(8) })
            // Audio and subtitles of the channel (several languages on some channels, ticket #159).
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
            onSeek = { ms -> player?.seekTo(ms); refreshProgress() }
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
                setOnClickListener { playNext() }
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
            listOfNotNull(langName(f.language), codecAndChannels(f).takeIf { it.isNotBlank() }).joinToString(" · ").uppercase(uiLocale)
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
        p.seekTo((p.currentPosition + ms).coerceIn(0, dur))
        refreshProgress()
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

    // ---- Audio and subtitles panel ------------------------------------------------------------------------------

    private fun buildPanel(): FrameLayout {
        val frame = FrameLayout(this).apply {
            setBackgroundColor(Color.argb(247, 18, 18, 20))
            visibility = View.GONE
            isClickable = true // touches on the panel do not reach the picture
        }
        val scroll = ScrollView(this).apply { isFillViewport = true }
        panelBody = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            if (tv) setPadding(dp(28), dp(32), dp(28), dp(32)) else setPadding(dp(16), dp(16), dp(16), dp(16))
        }
        scroll.addView(panelBody)
        frame.addView(scroll, match())
        return frame
    }

    private fun openPanel() {
        if (live || player == null) return
        panelOpen = true
        panelFocusType = C.TRACK_TYPE_AUDIO
        fillPanel()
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

    private fun column(title: String) = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        addView(TextView(this@PlayerActivity).apply {
            text = title.uppercase(uiLocale)
            textSize = 12f
            letterSpacing = 0.16f
            typeface = Ui.condensed
            setTextColor(Ui.muted)
            setPadding(dp(8), 0, 0, dp(6))
        })
    }

    private fun panelItem(title: String, detail: String, active: Boolean, onClick: () -> Unit) = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        background = Ui.button(this@PlayerActivity, if (active) Ui.ivory else Color.TRANSPARENT)
        setPadding(dp(18), dp(12), dp(18), dp(12))
        isFocusable = true
        isClickable = true
        isSelected = active
        setOnClickListener { onClick() }
        addView(TextView(this@PlayerActivity).apply {
            text = title
            textSize = 17f
            typeface = Ui.condensed
            setTextColor(if (active) Ui.bg else Ui.ivory)
        })
        if (detail.isNotBlank()) {
            addView(TextView(this@PlayerActivity).apply {
                text = detail
                textSize = 13f
                setTextColor(if (active) Color.parseColor("#55524a") else Ui.muted)
            })
        }
    }

    /** Fills the panel from the file's tracks: the choice in progress in a reversed block. */
    private fun fillPanel() {
        val p = player ?: return
        panelBody.removeAllViews()
        val groups = p.currentTracks.groups
        var focus: View? = null

        val audio = column(t("Audio", "Audio"))
        var n = 0
        for (g in groups.filter { it.type == C.TRACK_TYPE_AUDIO }) {
            for (i in 0 until g.length) {
                if (!g.isTrackSupported(i)) continue
                n++
                val f = g.getTrackFormat(i)
                val on = g.isTrackSelected(i)
                val item = panelItem(langName(f.language) ?: t("Piste $n", "Track $n"), audioDetail(f), on) {
                    panelFocusType = C.TRACK_TYPE_AUDIO
                    choose(g, i)
                }
                audio.addView(item)
                if (on && panelFocusType == C.TRACK_TYPE_AUDIO) focus = item
            }
        }

        val subs = column(t("Sous-titres", "Subtitles"))
        val texts = groups.filter { it.type == C.TRACK_TYPE_TEXT }
        val anyOn = texts.any { it.isSelected }
        val off = panelItem(t("Désactivés", "Off"), "", !anyOn) {
            panelFocusType = C.TRACK_TYPE_TEXT
            subtitlesOff()
        }
        subs.addView(off)
        if (!anyOn && panelFocusType == C.TRACK_TYPE_TEXT) focus = off
        for (g in texts) {
            for (i in 0 until g.length) {
                if (!g.isTrackSupported(i)) continue
                val f = g.getTrackFormat(i)
                val on = g.isTrackSelected(i)
                val item = panelItem(langName(f.language) ?: t("Sous-titres", "Subtitles"), subtitleDetail(f), on) {
                    panelFocusType = C.TRACK_TYPE_TEXT
                    choose(g, i)
                }
                subs.addView(item)
                if (on && panelFocusType == C.TRACK_TYPE_TEXT) focus = item
            }
        }

        val cols = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        cols.addView(audio, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        cols.addView(View(this), LinearLayout.LayoutParams(dp(20), 1))
        cols.addView(subs, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        panelBody.addView(cols)

        // Speed (#141): segmented row under the columns, the speed in use in a reversed block. Not for live TV.
        if (live) {
            if (tv) (focus ?: audio.getChildAt(1) ?: off).requestFocus()
            return
        }
        val speed = column(t("Vitesse", "Speed")).apply { setPadding(0, dp(22), 0, 0) }
        val row = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        val fmt = java.text.NumberFormat.getInstance(uiLocale)
        for (r in SPEEDS) {
            val on = abs(p.playbackParameters.speed - r) < 0.01f
            val b = TextView(this).apply {
                text = fmt.format(r.toDouble()) + "×"
                textSize = 15f
                typeface = Ui.condensed
                gravity = Gravity.CENTER
                setTextColor(if (on) Ui.bg else Ui.ivory)
                background = Ui.button(this@PlayerActivity, if (on) Ui.ivory else Color.TRANSPARENT, Color.argb(36, 245, 242, 233), 1)
                setPadding(0, dp(12), 0, dp(12))
                isFocusable = true
                isClickable = true
                setOnClickListener {
                    panelFocusType = SPEED
                    p.setPlaybackSpeed(r)
                    fillPanel()
                }
            }
            row.addView(b, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (on && panelFocusType == SPEED) focus = b
        }
        speed.addView(row)
        panelBody.addView(speed)
        if (tv) (focus ?: audio.getChildAt(1) ?: off).requestFocus()
    }

    private fun choose(g: Tracks.Group, i: Int) {
        val p = player ?: return
        p.trackSelectionParameters = p.trackSelectionParameters.buildUpon()
            .setTrackTypeDisabled(g.type, false)
            .setOverrideForType(TrackSelectionOverride(g.mediaTrackGroup, i))
            .build()
    }

    private fun subtitlesOff() {
        val p = player ?: return
        p.trackSelectionParameters = p.trackSelectionParameters.buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
            .build()
    }

    /** Language in the profile language, capitalised (« Français », « English »); null if unknown. */
    private fun langName(code: String?): String? {
        if (code.isNullOrBlank() || code == "und" || code == "zxx") return null
        val name = Locale.forLanguageTag(code).getDisplayLanguage(uiLocale)
        return if (name.isBlank() || name.equals(code, ignoreCase = true)) code.uppercase(uiLocale)
        else name.replaceFirstChar { it.titlecase(uiLocale) }
    }

    /** « TrueHD 7.1 », « E-AC3 Atmos 5.1 », « AAC Stéréo ». */
    private fun codecAndChannels(f: Format): String {
        val codec = when (f.sampleMimeType) {
            MimeTypes.AUDIO_TRUEHD -> "TrueHD"
            MimeTypes.AUDIO_E_AC3_JOC -> "E-AC3 Atmos"
            MimeTypes.AUDIO_E_AC3 -> "E-AC3"
            MimeTypes.AUDIO_AC3 -> "AC3"
            MimeTypes.AUDIO_DTS -> "DTS"
            MimeTypes.AUDIO_DTS_HD -> "DTS-HD"
            MimeTypes.AUDIO_DTS_EXPRESS -> "DTS Express"
            MimeTypes.AUDIO_AAC -> "AAC"
            MimeTypes.AUDIO_OPUS -> "Opus"
            MimeTypes.AUDIO_FLAC -> "FLAC"
            MimeTypes.AUDIO_MPEG -> "MP3"
            MimeTypes.AUDIO_VORBIS -> "Vorbis"
            MimeTypes.AUDIO_RAW -> "PCM"
            else -> f.sampleMimeType?.substringAfter('/')?.uppercase(Locale.ROOT) ?: ""
        }
        val channels = when (f.channelCount) {
            Format.NO_VALUE -> ""
            1 -> "Mono"
            2 -> t("Stéréo", "Stereo")
            6 -> "5.1"
            8 -> "7.1"
            else -> "${f.channelCount} ch"
        }
        return listOf(codec, channels).filter { it.isNotBlank() }.joinToString(" ")
    }

    /** Codec and channels, and the track's own label (audio description…). */
    private fun audioDetail(f: Format): String =
        listOfNotNull(codecAndChannels(f).takeIf { it.isNotBlank() }, extraLabel(f)).joinToString(" · ")

    /**
     * What the track's label adds to its language (« SDH », « Commentaire »…): files often label their tracks with the
     * language itself (« French [Forced] »), which the panel already shows.
     */
    private fun extraLabel(f: Format): String? {
        var s = f.label ?: return null
        val code = f.language
        val names = mutableListOf("forced", "forcés", "forcé", "forces", "default")
        if (!code.isNullOrBlank()) {
            val loc = Locale.forLanguageTag(code)
            names += listOf(loc.getDisplayLanguage(Locale.ENGLISH), loc.getDisplayLanguage(Locale.FRENCH), loc.getDisplayLanguage(loc), code)
        }
        for (n in names.filter { it.isNotBlank() }) s = s.replace(Regex("\\b" + Regex.escape(n) + "\\b", RegexOption.IGNORE_CASE), " ")
        s = s.replace(Regex("[\\[\\]()|,;:·-]"), " ").replace(Regex("\\s+"), " ").trim()
        return s.takeIf { it.isNotBlank() }
    }

    /** « forcés », « image (PGS) », and the track's own label. */
    private fun subtitleDetail(f: Format): String {
        val kind = listOfNotNull(f.sampleMimeType, f.codecs).joinToString(" ").lowercase(Locale.ROOT)
        val image = when {
            kind.contains("pgs") -> "image (PGS)"
            kind.contains("vobsub") -> "image (VobSub)"
            kind.contains("dvbsub") -> "image (DVB)"
            else -> null
        }
        val forced = if ((f.selectionFlags and C.SELECTION_FLAG_FORCED) != 0) t("forcés", "forced") else null
        return listOfNotNull(extraLabel(f), forced, image).joinToString(" · ")
    }

    // ---- Live TV banner -----------------------------------------------------------------------------------------

    /** Channel banner: logo, number and name, current programme and its progress, next one; refreshed every minute. */
    private inner class LiveBanner {
        val view: LinearLayout
        private val logo: ImageView
        private val initials: TextView
        private val programme: TextView
        private val bar: FrameLayout
        private val barFill: View
        private val times: TextView
        private var nowStart = 0L
        private var nowStop = 0L
        private var nowTitle = args.optString("subtitle")
        private var nextTitle = ""
        private var nextStart = 0L
        private val hm = SimpleDateFormat("HH:mm", Locale.ROOT)

        init {
            view = LinearLayout(this@PlayerActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.BOTTOM
                background = Ui.shade(false)
                if (tv) setPadding(dp(40), dp(80), dp(40), dp(32)) else setPadding(dp(16), dp(56), dp(16), dp(14))
            }
            val logoBox = FrameLayout(this@PlayerActivity).apply { setBackgroundColor(Ui.surface2) }
            initials = TextView(this@PlayerActivity).apply {
                text = initialsOf(args.optString("title"))
                typeface = Ui.condensed
                textSize = 20f
                setTextColor(Ui.ivory)
                gravity = Gravity.CENTER
            }
            logo = ImageView(this@PlayerActivity).apply {
                scaleType = ImageView.ScaleType.FIT_CENTER
                setPadding(dp(8), dp(6), dp(8), dp(6))
                visibility = View.GONE
            }
            logoBox.addView(initials, match())
            logoBox.addView(logo, match())
            view.addView(logoBox, LinearLayout.LayoutParams(dp(112), dp(64)))

            val col = LinearLayout(this@PlayerActivity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(20), 0, dp(16), 0)
            }
            val number = args.optInt("number", 0)
            col.addView(TextView(this@PlayerActivity).apply {
                text = (if (number > 0) "$number · " else "") + args.optString("title").uppercase(uiLocale)
                textSize = 12f
                letterSpacing = 0.14f
                typeface = Ui.condensed
                setTextColor(Ui.muted)
                maxLines = 1
            })
            programme = TextView(this@PlayerActivity).apply {
                typeface = Ui.condensedBlack
                textSize = if (tv) 26f else 20f
                setTextColor(Ui.ivory)
                maxLines = 1
            }
            col.addView(programme)
            bar = FrameLayout(this@PlayerActivity).apply { setBackgroundColor(Color.argb(56, 255, 255, 255)) }
            barFill = View(this@PlayerActivity).apply { setBackgroundColor(Ui.vermillon) }
            bar.addView(barFill, FrameLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT))
            col.addView(bar, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(5)).apply {
                topMargin = dp(8)
                bottomMargin = dp(6)
            })
            times = TextView(this@PlayerActivity).apply {
                textSize = 14f
                setTextColor(Color.argb(191, 245, 242, 233))
                maxLines = 1
            }
            col.addView(times)
            view.addView(col, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (tv) {
                view.addView(TextView(this@PlayerActivity).apply {
                    text = t("CH+ / CH−  chaîne\nOK  infos", "CH+ / CH−  channel\nOK  info")
                    textSize = 12f
                    gravity = Gravity.END
                    setTextColor(Color.argb(179, 245, 242, 233))
                })
            }
            refresh()
        }

        fun load() {
            val logoUrl = args.optString("logoUrl")
            val guideUrl = args.optString("guideUrl")
            val headers = requestHeaders()
            if (logoUrl.isNotBlank()) {
                thread {
                    try {
                        val conn = URL(logoUrl).openConnection() as HttpURLConnection
                        headers.forEach { (k, v) -> conn.setRequestProperty(k, v) }
                        conn.connectTimeout = 8000
                        conn.readTimeout = 8000
                        val bmp = conn.inputStream.use { BitmapFactory.decodeStream(it) }
                        conn.disconnect()
                        if (bmp != null) {
                            runOnUiThread {
                                logo.setImageBitmap(bmp)
                                logo.visibility = View.VISIBLE
                                initials.visibility = View.GONE
                            }
                        }
                    } catch (_: Exception) {
                        // the initials stay
                    }
                }
            }
            if (guideUrl.isNotBlank()) fetchGuide(guideUrl, headers)
        }

        private fun fetchGuide(url: String, headers: Map<String, String>) {
            thread {
                try {
                    val conn = URL(url).openConnection() as HttpURLConnection
                    headers.forEach { (k, v) -> conn.setRequestProperty(k, v) }
                    conn.connectTimeout = 8000
                    conn.readTimeout = 8000
                    val body = conn.inputStream.use { it.readBytes().toString(Charsets.UTF_8) }
                    conn.disconnect()
                    val g = JSONObject(body)
                    val now = g.optJSONObject("now")
                    val next = g.optJSONObject("next")
                    runOnUiThread {
                        if (now != null) {
                            nowTitle = now.optString("title")
                            nowStart = parseTime(now.optString("start"))
                            nowStop = parseTime(now.optString("stop"))
                        }
                        nextTitle = next?.optString("title") ?: ""
                        nextStart = parseTime(next?.optString("start"))
                        refresh()
                    }
                } catch (_: Exception) {
                    // no guide: the channel name is enough
                }
                handler.postDelayed({ if (!done) fetchGuide(url, headers) }, 60_000)
            }
        }

        fun refresh() {
            programme.text = nowTitle.ifBlank { args.optString("title") }
            val nowMs = System.currentTimeMillis()
            if (nowStart > 0 && nowStop > nowStart) {
                val f = ((nowMs - nowStart).toFloat() / (nowStop - nowStart)).coerceIn(0f, 1f)
                bar.visibility = View.VISIBLE
                bar.post {
                    barFill.layoutParams = barFill.layoutParams.apply { width = (bar.width * f).toInt() }
                }
            } else {
                bar.visibility = View.GONE
            }
            val parts = mutableListOf<String>()
            if (nowStart > 0 && nowStop > 0) parts += "${hm.format(Date(nowStart))} – ${hm.format(Date(nowStop))}"
            if (nextTitle.isNotBlank()) {
                parts += if (nextStart > 0) {
                    t("À suivre : $nextTitle, ${hm.format(Date(nextStart))}", "Up next: $nextTitle, ${hm.format(Date(nextStart))}")
                } else {
                    t("À suivre : $nextTitle", "Up next: $nextTitle")
                }
            }
            times.text = parts.joinToString(" · ")
            times.visibility = if (parts.isEmpty()) View.GONE else View.VISIBLE
        }
    }

    /** Channel initials when it has no logo (« TF1 FHD » → « TF1 »). */
    private fun initialsOf(name: String): String {
        val quality = Regex("^(HD|FHD|UHD|SD|4K|HEVC|H265)$", RegexOption.IGNORE_CASE)
        val words = name.split(Regex("\\s+")).filter { w -> w.isNotBlank() && w.first().isLetterOrDigit() && !quality.matches(w) }
        val s = words.take(3).joinToString("") { w -> if (w.all { it.isDigit() }) w else w.first().toString() }
        return s.take(4).uppercase(Locale.ROOT).ifBlank { "TV" }
    }

    /** RFC 3339 date of the guide (« 2026-12-03T20:00:00+01:00 ») in milliseconds; 0 if absent. */
    private fun parseTime(s: String?): Long {
        if (s.isNullOrBlank()) return 0
        var v = s.replace(Regex("\\.\\d+"), "")
        v = if (v.endsWith("Z")) v.dropLast(1) + "+0000" else v.replace(Regex("([+-]\\d{2}):(\\d{2})$"), "$1$2")
        return try {
            SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssZ", Locale.ROOT).parse(v)?.time ?: 0
        } catch (_: Exception) {
            0
        }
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
        // MKV and live TS often leave Format.frameRate unset: the rate from the technical details then (ticket #157).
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

    /**
     * Preferred audio formats, most faithful first, built from what the output takes as is (ticket #157): a format the
     * amplifier receives untouched (TrueHD, DTS-HD, E-AC3 Atmos…) comes first; formats that would be decoded and
     * downmixed come after the lossy Dolby ones (E-AC3 Atmos to the soundbar beats TrueHD decoded to stereo).
     */
    @OptIn(UnstableApi::class)
    private fun audioPreference(attributes: AudioAttributes): Array<String> {
        val order = listOf(
            MimeTypes.AUDIO_TRUEHD to C.ENCODING_DOLBY_TRUEHD, MimeTypes.AUDIO_DTS_HD to C.ENCODING_DTS_HD,
            MimeTypes.AUDIO_E_AC3_JOC to C.ENCODING_E_AC3_JOC, MimeTypes.AUDIO_E_AC3 to C.ENCODING_E_AC3,
            MimeTypes.AUDIO_DTS to C.ENCODING_DTS, MimeTypes.AUDIO_AC3 to C.ENCODING_AC3,
        )
        val caps = runCatching { AudioCapabilities.getCapabilities(this, attributes, null) }.getOrNull()
        val passthrough = order.filter { caps?.supportsEncoding(it.second) == true }.map { it.first }
        val decoded = listOf(
            MimeTypes.AUDIO_E_AC3_JOC, MimeTypes.AUDIO_E_AC3, MimeTypes.AUDIO_AC3, MimeTypes.AUDIO_DTS,
            MimeTypes.AUDIO_TRUEHD, MimeTypes.AUDIO_DTS_HD,
        ).filter { it !in passthrough }
        return (passthrough + decoded).toTypedArray()
    }

    /** Buffer cap: 160 MB, or what the heap limit leaves after ~96 MB for the page and the player (at least 32 MB). */
    private fun bufferBytes(): Int {
        val room = Runtime.getRuntime().maxMemory() - 96L * 1024 * 1024
        return room.coerceIn(32L * 1024 * 1024, 160L * 1024 * 1024).toInt()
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
            player?.seekTo(holdTarget)
        }
        if (!down && code == swallowUp) {
            swallowUp = 0
            return true
        }
        if (down && code == holdCode && event.repeatCount > 0 && !live) {
            holdRepeat(code, event.repeatCount)
            return true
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
        /** Playback speeds of the panel (mockup « Lecteur Kinoria »). */
        private val SPEEDS = floatArrayOf(0.75f, 1f, 1.25f, 1.5f, 2f)
        /** Panel row focused again after a speed choice. */
        private const val SPEED = -1
        private val OK_KEYS = setOf(KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER, KeyEvent.KEYCODE_BUTTON_A)
    }
}

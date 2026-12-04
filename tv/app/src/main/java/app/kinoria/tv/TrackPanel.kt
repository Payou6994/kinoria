package app.kinoria.tv

import android.app.Activity
import android.graphics.Color
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.media3.common.C
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import java.util.Locale
import kotlin.math.abs

/**
 * Audio, subtitles and speed panel of the native player (mockup « Lecteur Kinoria », ticket #161: taken out of
 * PlayerActivity). Filled from the file's tracks, the choice in progress in a reversed block.
 */
internal class TrackPanel(
    private val ctx: Activity,
    private val tv: Boolean,
    private val live: Boolean,
    private val lang: String,
    private val uiLocale: Locale,
    private val labels: TrackLabels,
    private val player: () -> Player?,
) {
    private lateinit var panelBody: LinearLayout
    val view: FrameLayout = build()

    /** Column focused again after a choice (C.TRACK_TYPE_AUDIO, C.TRACK_TYPE_TEXT or SPEED). */
    var focusType = C.TRACK_TYPE_AUDIO

    private fun t(fr: String, en: String) = tr(fr, en, lang)
    private fun dp(v: Int) = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), ctx.resources.displayMetrics).toInt()
    private fun match() = FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)

    private fun build(): FrameLayout {
        val frame = FrameLayout(ctx).apply {
            setBackgroundColor(Color.argb(247, 18, 18, 20))
            visibility = View.GONE
            isClickable = true // touches on the panel do not reach the picture
        }
        val scroll = ScrollView(ctx).apply { isFillViewport = true }
        panelBody = LinearLayout(ctx).apply {
            orientation = LinearLayout.VERTICAL
            if (tv) setPadding(dp(28), dp(32), dp(28), dp(32)) else setPadding(dp(16), dp(16), dp(16), dp(16))
        }
        scroll.addView(panelBody)
        frame.addView(scroll, match())
        return frame
    }

    private fun column(title: String) = LinearLayout(ctx).apply {
        orientation = LinearLayout.VERTICAL
        addView(TextView(ctx).apply {
            text = title.uppercase(uiLocale)
            textSize = 12f
            letterSpacing = 0.16f
            typeface = Ui.condensed
            setTextColor(Ui.muted)
            setPadding(dp(8), 0, 0, dp(6))
        })
    }

    private fun panelItem(title: String, detail: String, active: Boolean, onClick: () -> Unit) = LinearLayout(ctx).apply {
        orientation = LinearLayout.VERTICAL
        background = Ui.button(ctx, if (active) Ui.ivory else Color.TRANSPARENT)
        setPadding(dp(18), dp(12), dp(18), dp(12))
        isFocusable = true
        isClickable = true
        isSelected = active
        setOnClickListener { onClick() }
        addView(TextView(ctx).apply {
            text = title
            textSize = 17f
            typeface = Ui.condensed
            setTextColor(if (active) Ui.bg else Ui.ivory)
        })
        if (detail.isNotBlank()) {
            addView(TextView(ctx).apply {
                text = detail
                textSize = 13f
                setTextColor(if (active) Color.parseColor("#55524a") else Ui.muted)
            })
        }
    }

    /** Fills the panel from the file's tracks: the choice in progress in a reversed block. */
    fun fill() {
        val p = player() ?: return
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
                val item = panelItem(labels.langName(f.language) ?: t("Piste $n", "Track $n"), labels.audioDetail(f), on) {
                    focusType = C.TRACK_TYPE_AUDIO
                    choose(g, i)
                }
                audio.addView(item)
                if (on && focusType == C.TRACK_TYPE_AUDIO) focus = item
            }
        }

        val subs = column(t("Sous-titres", "Subtitles"))
        val texts = groups.filter { it.type == C.TRACK_TYPE_TEXT }
        val anyOn = texts.any { it.isSelected }
        val off = panelItem(t("Désactivés", "Off"), "", !anyOn) {
            focusType = C.TRACK_TYPE_TEXT
            subtitlesOff()
        }
        subs.addView(off)
        if (!anyOn && focusType == C.TRACK_TYPE_TEXT) focus = off
        for (g in texts) {
            for (i in 0 until g.length) {
                if (!g.isTrackSupported(i)) continue
                val f = g.getTrackFormat(i)
                val on = g.isTrackSelected(i)
                val item = panelItem(labels.langName(f.language) ?: t("Sous-titres", "Subtitles"), labels.subtitleDetail(f), on) {
                    focusType = C.TRACK_TYPE_TEXT
                    choose(g, i)
                }
                subs.addView(item)
                if (on && focusType == C.TRACK_TYPE_TEXT) focus = item
            }
        }

        val cols = LinearLayout(ctx).apply { orientation = LinearLayout.HORIZONTAL }
        cols.addView(audio, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        cols.addView(View(ctx), LinearLayout.LayoutParams(dp(20), 1))
        cols.addView(subs, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        panelBody.addView(cols)

        // Speed (#141): segmented row under the columns, the speed in use in a reversed block. Not for live TV.
        if (live) {
            if (tv) (focus ?: audio.getChildAt(1) ?: off).requestFocus()
            return
        }
        val speed = column(t("Vitesse", "Speed")).apply { setPadding(0, dp(22), 0, 0) }
        val row = LinearLayout(ctx).apply { orientation = LinearLayout.HORIZONTAL }
        val fmt = java.text.NumberFormat.getInstance(uiLocale)
        for (r in SPEEDS) {
            val on = abs(p.playbackParameters.speed - r) < 0.01f
            val b = TextView(ctx).apply {
                text = fmt.format(r.toDouble()) + "×"
                textSize = 15f
                typeface = Ui.condensed
                gravity = Gravity.CENTER
                setTextColor(if (on) Ui.bg else Ui.ivory)
                background = Ui.button(ctx, if (on) Ui.ivory else Color.TRANSPARENT, Color.argb(36, 245, 242, 233), 1)
                setPadding(0, dp(12), 0, dp(12))
                isFocusable = true
                isClickable = true
                setOnClickListener {
                    focusType = SPEED
                    p.setPlaybackSpeed(r)
                    fill()
                }
            }
            row.addView(b, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (on && focusType == SPEED) focus = b
        }
        speed.addView(row)
        panelBody.addView(speed)
        if (tv) (focus ?: audio.getChildAt(1) ?: off).requestFocus()
    }

    private fun choose(g: Tracks.Group, i: Int) {
        val p = player() ?: return
        p.trackSelectionParameters = p.trackSelectionParameters.buildUpon()
            .setTrackTypeDisabled(g.type, false)
            .setOverrideForType(TrackSelectionOverride(g.mediaTrackGroup, i))
            .build()
    }

    private fun subtitlesOff() {
        val p = player() ?: return
        p.trackSelectionParameters = p.trackSelectionParameters.buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
            .build()
    }

    private companion object {
        /** Playback speeds of the panel (mockup « Lecteur Kinoria »). */
        val SPEEDS = floatArrayOf(0.75f, 1f, 1.25f, 1.5f, 2f)
        /** Panel row focused again after a speed choice. */
        const val SPEED = -1
    }
}

package app.kinoria.tv

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Typeface
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.LayerDrawable
import android.graphics.drawable.StateListDrawable
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.accessibility.AccessibilityNodeInfo
import java.util.Locale

/**
 * Building blocks of the Kinoria player (mockup docs/maquette-avant-premiere.html, section « Lecteur Kinoria »):
 * « Avant-première » colours, sharp-cornered backgrounds with the white remote focus, and the progress track.
 */
object Ui {
    val bg = Color.parseColor("#070708")
    val panel = Color.parseColor("#121214")
    val surface2 = Color.parseColor("#1c1c20")
    val ivory = Color.parseColor("#f5f2e9")
    val muted = Color.parseColor("#a9a598")
    val vermillon = Color.parseColor("#ff5a36")
    val onVermillon = Color.parseColor("#140603")
    val error = Color.parseColor("#ff8fa3")
    val q4k = ivory
    val qHdr = Color.parseColor("#ffc857")
    val qDv = Color.parseColor("#a98bff")
    val qAudio = Color.parseColor("#5fd4ff")

    /**
     * Condensed capitals in Archivo, the mockup's typeface (assets/fonts, SIL Open Font License, ticket #159): extra
     * bold at 75 % width, black at 70 % for titles. The system's condensed font until fonts() has run, or if missing.
     */
    var condensed: Typeface = Typeface.create("sans-serif-condensed", Typeface.BOLD)
        private set
    var condensedBlack: Typeface = Typeface.create("sans-serif-condensed", Typeface.BOLD)
        private set

    /** Loads the bundled fonts once (activities' onCreate). */
    fun fonts(context: Context) {
        val assets = context.assets
        runCatching { condensed = Typeface.createFromAsset(assets, "fonts/Archivo-CondensedExtraBold.ttf") }
        runCatching { condensedBlack = Typeface.createFromAsset(assets, "fonts/Archivo-CondensedBlack.ttf") }
    }

    /** Colour of a quality pill (4K ivory, HDR yellow, Dolby Vision purple, immersive audio cyan). */
    fun pillColor(q: String): Int = when {
        q.contains("Dolby Vision", ignoreCase = true) || q == "DV" -> qDv
        q.contains("HDR", ignoreCase = true) || q.contains("HLG", ignoreCase = true) -> qHdr
        listOf("Atmos", "TrueHD", "DTS", "5.1", "7.1").any { q.contains(it, ignoreCase = true) } -> qAudio
        else -> q4k
    }

    /**
     * Player button or menu entry: fill (and border) inset by a few pixels; with the remote focus (or pressed), a
     * white ring around it, separated by a gap, so that it shows on an ivory button too.
     */
    fun button(ctx: Context, fill: Int, stroke: Int = Color.TRANSPARENT, strokeDp: Int = 0): Drawable {
        val d = ctx.resources.displayMetrics.density
        val gap = (5 * d).toInt()
        fun inner() = GradientDrawable().apply {
            setColor(fill)
            if (strokeDp > 0) setStroke((strokeDp * d).toInt(), stroke)
        }
        val ring = GradientDrawable().apply {
            setColor(Color.TRANSPARENT)
            setStroke((3 * d).toInt(), Color.WHITE)
        }
        val focused = LayerDrawable(arrayOf<Drawable>(ring, inner())).apply { setLayerInset(1, gap, gap, gap, gap) }
        val rest = LayerDrawable(arrayOf<Drawable>(inner())).apply { setLayerInset(0, gap, gap, gap, gap) }
        return StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), focused)
            addState(intArrayOf(android.R.attr.state_pressed), focused)
            addState(intArrayOf(), rest)
        }
    }

    /** Darkening gradient behind the top bar (downwards) or the bottom bar (upwards). */
    fun shade(top: Boolean): Drawable = GradientDrawable(
        if (top) GradientDrawable.Orientation.TOP_BOTTOM else GradientDrawable.Orientation.BOTTOM_TOP,
        // Nearly opaque behind the text, then fading out: readable on a bright picture too (mockup: 92 % at mid-height).
        if (top) {
            intArrayOf(Color.argb(225, 0, 0, 0), Color.argb(170, 0, 0, 0), Color.argb(60, 0, 0, 0), Color.TRANSPARENT)
        } else {
            intArrayOf(Color.argb(240, 0, 0, 0), Color.argb(235, 0, 0, 0), Color.argb(150, 0, 0, 0), Color.TRANSPARENT)
        },
    )

    /** Position or duration: « 54:12 », « 2:22:04 ». */
    fun clock(ms: Long): String {
        val s = (ms / 1000).coerceAtLeast(0)
        val h = s / 3600
        val m = (s % 3600) / 60
        val sec = s % 60
        return if (h > 0) String.format(Locale.ROOT, "%d:%02d:%02d", h, m, sec) else String.format(Locale.ROOT, "%d:%02d", m, sec)
    }
}

/**
 * Progress track of the mockup: dimmed rail, buffered part, played part in vermilion, square ivory scrubber.
 * Touch: dragging moves the scrubber, the seek happens on release. Remote: when the track has the focus, ← / →
 * move by 10 s (held down: by 30 s).
 */
@SuppressLint("ViewConstructor")
class TrackBar(ctx: Context) : View(ctx) {
    var duration = 0L
    private var position = 0L
    private var buffered = 0L
    /** Seek requested by the user (touch released, remote arrow). */
    var onSeek: ((Long) -> Unit)? = null
    /** Scrubber moving under the finger (time shown while dragging). */
    var onScrub: ((Long) -> Unit)? = null
    /** Any interaction: keeps the controls on screen. */
    var onInteract: (() -> Unit)? = null
    var dragging = false
        private set

    private val d = ctx.resources.displayMetrics.density
    private val rail = Paint().apply { color = Color.argb(56, 255, 255, 255) }
    private val buf = Paint().apply { color = Color.argb(77, 255, 255, 255) }
    private val played = Paint().apply { color = Ui.vermillon }
    private val knob = Paint().apply { color = Ui.ivory }
    private val ring = Paint().apply {
        color = Color.WHITE
        style = Paint.Style.STROKE
        strokeWidth = 3 * d
    }

    init {
        isFocusable = true
        isClickable = true
        minimumHeight = (28 * d).toInt()
    }

    fun update(positionMs: Long, bufferedMs: Long, durationMs: Long) {
        if (dragging) return
        position = positionMs
        buffered = bufferedMs
        duration = durationMs
        invalidate()
    }

    private fun fraction(ms: Long) = if (duration > 0) (ms.toFloat() / duration).coerceIn(0f, 1f) else 0f

    override fun onDraw(canvas: Canvas) {
        val h = (if (isFocused) 8 else 6) * d
        val pad = 12 * d
        val w = width - 2 * pad
        val cy = height / 2f
        canvas.drawRect(pad, cy - h / 2, pad + w, cy + h / 2, rail)
        canvas.drawRect(pad, cy - h / 2, pad + w * fraction(buffered), cy + h / 2, buf)
        val x = pad + w * fraction(position)
        canvas.drawRect(pad, cy - h / 2, x, cy + h / 2, played)
        val k = (if (isFocused || dragging) 11 else 8) * d
        canvas.drawRect(x - k, cy - k, x + k, cy + k, knob)
        if (isFocused) canvas.drawRect(x - k - 4 * d, cy - k - 4 * d, x + k + 4 * d, cy + k + 4 * d, ring)
    }

    private fun at(x: Float): Long {
        val pad = 12 * d
        val f = ((x - pad) / (width - 2 * pad)).coerceIn(0f, 1f)
        return (f * duration).toLong()
    }

    override fun onTouchEvent(e: MotionEvent): Boolean {
        if (duration <= 0) return false
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN, MotionEvent.ACTION_MOVE -> {
                parent?.requestDisallowInterceptTouchEvent(true)
                dragging = true
                position = at(e.x)
                onScrub?.invoke(position)
                onInteract?.invoke()
                invalidate()
            }
            MotionEvent.ACTION_UP -> {
                dragging = false
                position = at(e.x)
                onSeek?.invoke(position)
                invalidate()
            }
            MotionEvent.ACTION_CANCEL -> {
                dragging = false
                invalidate()
            }
        }
        return true
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean {
        if (duration > 0 && (keyCode == KeyEvent.KEYCODE_DPAD_LEFT || keyCode == KeyEvent.KEYCODE_DPAD_RIGHT)) {
            val step = if (event.repeatCount > 3) 30_000L else 10_000L
            position = (position + if (keyCode == KeyEvent.KEYCODE_DPAD_LEFT) -step else step).coerceIn(0, duration)
            onSeek?.invoke(position)
            onInteract?.invoke()
            invalidate()
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    override fun onFocusChanged(gainFocus: Boolean, direction: Int, previouslyFocusedRect: android.graphics.Rect?) {
        super.onFocusChanged(gainFocus, direction, previouslyFocusedRect)
        invalidate()
    }

    // TalkBack (ticket #160): announced as a seek bar with its position, moved 10 s by the scroll actions.
    override fun getAccessibilityClassName(): CharSequence = "android.widget.SeekBar"

    override fun onInitializeAccessibilityNodeInfo(info: AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        if (duration <= 0) return
        info.rangeInfo = AccessibilityNodeInfo.RangeInfo.obtain(
            AccessibilityNodeInfo.RangeInfo.RANGE_TYPE_INT, 0f, (duration / 1000).toFloat(), (position / 1000).toFloat(),
        )
        if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.R) {
            info.stateDescription = "${clock(position)} / ${clock(duration)}"
        } else {
            info.contentDescription = "${clock(position)} / ${clock(duration)}"
        }
        info.addAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_FORWARD)
        info.addAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_BACKWARD)
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        val step = when (action) {
            AccessibilityNodeInfo.ACTION_SCROLL_FORWARD -> 10_000L
            AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD -> -10_000L
            else -> return super.performAccessibilityAction(action, arguments)
        }
        if (duration <= 0) return false
        position = (position + step).coerceIn(0, duration)
        onSeek?.invoke(position)
        onInteract?.invoke()
        invalidate()
        return true
    }

    private fun clock(ms: Long): String {
        val s = ms / 1000
        return if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60)
    }
}

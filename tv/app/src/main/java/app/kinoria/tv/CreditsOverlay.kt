package app.kinoria.tv

import android.app.Activity
import android.graphics.Color
import android.os.Handler
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView

/**
 * Opening and end credits of an episode (tickets #142 and #150, mockup « Lecteur Kinoria », Série · générique and
 * Série · fin), only when the server knows them (introStart / introEnd / creditsStart, in seconds, -1 otherwise):
 * - during the opening credits, « Passer le générique » alone over the picture, focused on the TV: OK skips them;
 * - from the end credits on, the next episode card with its countdown and vermilion rule; without an action the next
 *   episode starts, « Voir le générique » or Back closes the card.
 */
internal class CreditsOverlay(
    private val ctx: Activity,
    private val tv: Boolean,
    private val lang: String,
    private val introStartMs: Long,
    private val introEndMs: Long,
    private val creditsMs: Long,
    private val nextTitle: String,
    private val handler: Handler,
    private val onSkip: (Long) -> Unit,
    /** byViewer: « Lire » pressed (false: the countdown ran out). */
    private val onNext: (byViewer: Boolean) -> Unit,
) {
    private fun t(fr: String, en: String) = tr(fr, en, lang)
    private fun dp(v: Int) = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), ctx.resources.displayMetrics).toInt()

    val skip: TextView = button(t("Passer le générique", "Skip intro"), primary = false) { onSkip(introEndMs) }
    val card: LinearLayout
    private val countdown: TextView
    private val rule: View
    private val play: TextView
    private var left = NEXT_IN
    private var cardClosed = false

    /** The film plays: told by update. */
    private var running = true

    /** The skip button is on screen. */
    var skipShown = false
        private set

    /** The next episode card is on screen. */
    var cardShown = false
        private set

    private val tick = object : Runnable {
        override fun run() {
            if (!cardShown) return
            // Paused (to read a name): the countdown waits.
            if (running) {
                left--
                refreshCountdown()
            }
            if (left <= 0) onNext(false) else handler.postDelayed(this, 1000)
        }
    }

    init {
        skip.visibility = View.GONE
        card = LinearLayout(ctx).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(Color.argb(242, 18, 18, 20))
            visibility = View.GONE
            isClickable = true
        }
        val track = FrameLayout(ctx).apply { setBackgroundColor(Ui.surface2) }
        rule = View(ctx).apply { setBackgroundColor(Ui.vermillon) }
        track.addView(rule, FrameLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT))
        card.addView(track, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(5)))
        val body = LinearLayout(ctx).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(14), dp(18), dp(16))
        }
        countdown = TextView(ctx).apply {
            textSize = 12f
            letterSpacing = 0.16f
            typeface = Ui.condensed
            setTextColor(Ui.muted)
        }
        body.addView(countdown)
        body.addView(TextView(ctx).apply {
            text = nextTitle
            textSize = 19f
            typeface = Ui.condensed
            setTextColor(Ui.ivory)
            maxLines = 2
            setPadding(0, dp(4), 0, dp(10))
        })
        val row = LinearLayout(ctx).apply { orientation = LinearLayout.HORIZONTAL }
        play = button(t("Lire", "Play"), primary = true) { onNext(true) }
        row.addView(play)
        row.addView(View(ctx), LinearLayout.LayoutParams(dp(10), 1))
        row.addView(button(t("Voir le générique", "Watch the credits"), primary = false) { closeCard() })
        body.addView(row)
        card.addView(body)
    }

    private fun button(label: String, primary: Boolean, onClick: () -> Unit) = TextView(ctx).apply {
        text = label.uppercase(if (french(lang)) java.util.Locale.FRENCH else java.util.Locale.ENGLISH)
        textSize = 15f
        letterSpacing = 0.08f
        typeface = Ui.condensed
        gravity = Gravity.CENTER
        setTextColor(if (primary) Ui.onVermillon else Ui.ivory)
        background = Ui.button(ctx, if (primary) Ui.vermillon else Color.argb(140, 7, 7, 8), if (primary) Color.TRANSPARENT else Ui.ivory, if (primary) 0 else 2)
        setPadding(dp(22), dp(14), dp(22), dp(14))
        isFocusable = true
        isClickable = true
        setOnClickListener { onClick() }
    }

    /** Lays the button and the card over the picture (above the controls). */
    fun attach(root: FrameLayout) {
        root.addView(skip, FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.END or Gravity.BOTTOM).apply {
            rightMargin = dp(if (tv) 48 else 20)
            bottomMargin = dp(if (tv) 72 else 110)
        })
        val w = (ctx.resources.displayMetrics.widthPixels * if (tv) 0.34 else 0.9).toInt()
        root.addView(card, FrameLayout.LayoutParams(w, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.END or Gravity.BOTTOM).apply {
            rightMargin = dp(if (tv) 40 else 12)
            bottomMargin = dp(if (tv) 40 else 16)
        })
    }

    /** Position of the playback, twice a second; controls: the player's controls are on screen; playing: not paused. */
    fun update(posMs: Long, controls: Boolean, playing: Boolean) {
        running = playing
        val inIntro = introStartMs >= 0 && introEndMs > introStartMs && posMs >= introStartMs && posMs < introEndMs - 1000
        val inCredits = creditsMs > 0 && nextTitle.isNotBlank() && posMs >= creditsMs
        if (!inCredits) {
            cardClosed = false
            left = NEXT_IN
        }
        val showCard = inCredits && !cardClosed
        if (showCard != cardShown) {
            cardShown = showCard
            card.visibility = if (showCard) View.VISIBLE else View.GONE
            handler.removeCallbacks(tick)
            if (showCard) {
                left = NEXT_IN
                refreshCountdown()
                if (tv) play.requestFocus()
                handler.postDelayed(tick, 1000)
            }
        }
        val showSkip = inIntro && !cardShown
        if (showSkip != skipShown) {
            skipShown = showSkip
            skip.visibility = if (showSkip) View.VISIBLE else View.GONE
            if (showSkip && tv && !controls) skip.requestFocus()
        }
    }

    fun closeCard() {
        cardClosed = true
        cardShown = false
        card.visibility = View.GONE
        handler.removeCallbacks(tick)
    }

    fun skipNow() = onSkip(introEndMs)

    fun release() = handler.removeCallbacks(tick)

    private fun refreshCountdown() {
        countdown.text = t("ÉPISODE SUIVANT · DANS $left S", "NEXT EPISODE · IN $left S")
        val done = (NEXT_IN - left.coerceAtLeast(0)).toFloat() / NEXT_IN
        rule.post {
            val parent = rule.parent as View
            rule.layoutParams = rule.layoutParams.apply { width = (parent.width * done).toInt() }
        }
    }

    private companion object {
        /** Countdown of the card, in seconds (mockup). */
        const val NEXT_IN = 8
    }
}

package app.kinoria.tv

import android.app.Activity
import android.graphics.BitmapFactory
import android.graphics.Color
import android.os.Handler
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.concurrent.thread

/**
 * Channel banner: logo, number and name, current programme and its progress, next one; refreshed every minute. A replay
 * (replayFrom, Unix seconds) shows the programme replayed and where it is watched.
 */
internal class LiveBanner(
    private val ctx: Activity,
    private val args: JSONObject,
    private val tv: Boolean,
    private val lang: String,
    private val uiLocale: Locale,
    private val headers: () -> Map<String, String>,
    private val handler: Handler,
    private val isDone: () -> Boolean,
) {
    private fun t(fr: String, en: String) = tr(fr, en, lang)
    private fun dp(v: Int) = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), ctx.resources.displayMetrics).toInt()
    private fun match() = FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)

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
    /** Replayed programme: how far behind the clock it is watched (0: live broadcast). */
    private val behindMs = args.optLong("replayFrom", 0).let { if (it > 0) System.currentTimeMillis() - it * 1000 else 0L }
    private val hm = SimpleDateFormat("HH:mm", Locale.ROOT)

    init {
        view = LinearLayout(ctx).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.BOTTOM
            background = Ui.shade(false)
            if (tv) setPadding(dp(40), dp(80), dp(40), dp(32)) else setPadding(dp(16), dp(56), dp(16), dp(14))
        }
        val logoBox = FrameLayout(ctx).apply { setBackgroundColor(Ui.surface2) }
        initials = TextView(ctx).apply {
            text = initialsOf(args.optString("title"))
            typeface = Ui.condensed
            textSize = 20f
            setTextColor(Ui.ivory)
            gravity = Gravity.CENTER
        }
        logo = ImageView(ctx).apply {
            scaleType = ImageView.ScaleType.FIT_CENTER
            setPadding(dp(8), dp(6), dp(8), dp(6))
            visibility = View.GONE
        }
        logoBox.addView(initials, match())
        logoBox.addView(logo, match())
        view.addView(logoBox, LinearLayout.LayoutParams(dp(112), dp(64)))

        val col = LinearLayout(ctx).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), 0, dp(16), 0)
        }
        val number = args.optInt("number", 0)
        col.addView(TextView(ctx).apply {
            text = (if (number > 0) "$number · " else "") + args.optString("title").uppercase(uiLocale)
            textSize = 12f
            letterSpacing = 0.14f
            typeface = Ui.condensed
            setTextColor(Ui.muted)
            maxLines = 1
        })
        programme = TextView(ctx).apply {
            typeface = Ui.condensedBlack
            textSize = if (tv) 26f else 20f
            setTextColor(Ui.ivory)
            maxLines = 1
        }
        col.addView(programme)
        bar = FrameLayout(ctx).apply { setBackgroundColor(Color.argb(56, 255, 255, 255)) }
        barFill = View(ctx).apply { setBackgroundColor(Ui.vermillon) }
        bar.addView(barFill, FrameLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT))
        col.addView(bar, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(5)).apply {
            topMargin = dp(8)
            bottomMargin = dp(6)
        })
        times = TextView(ctx).apply {
            textSize = 14f
            setTextColor(Color.argb(191, 245, 242, 233))
            maxLines = 1
        }
        col.addView(times)
        view.addView(col, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        if (tv) {
            view.addView(TextView(ctx).apply {
                text = t("CH+ / CH−  chaîne\nOK  infos\nMENU  audio", "CH+ / CH−  channel\nOK  info\nMENU  audio")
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
        val headers = headers()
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
                        ctx.runOnUiThread {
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
                ctx.runOnUiThread {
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
            handler.postDelayed({ if (!isDone()) fetchGuide(url, headers) }, 60_000)
        }
    }

    fun refresh() {
        programme.text = nowTitle.ifBlank { args.optString("title") }
        val nowMs = System.currentTimeMillis() - behindMs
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
        if (nextTitle.isNotBlank() && behindMs == 0L) {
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

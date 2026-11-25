package app.kinoria.tv

import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.KeyEvent
import android.view.WindowManager
import android.webkit.CookieManager
import android.widget.Toast
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread

/**
 * Lecteur natif (Media3) : lit le fichier d'origine servi par Kinoria (?direct=1), avec les décodeurs de la TV
 * (Dolby Vision, AC3 / E-AC3 / Atmos, sous-titres en image…), sans conversion par le serveur.
 *
 * Paramètres (JSON envoyé par la page) : url, title, subtitle, startMs, durationMs, progressUrl, episode, audioLang,
 * subtitleLang. La position est enregistrée toutes les 15 s et à la sortie ; le résultat (fin, erreur) revient à la page.
 */
@OptIn(markerClass = [UnstableApi::class])
class PlayerActivity : Activity() {
    private lateinit var view: PlayerView
    private var player: ExoPlayer? = null
    private lateinit var args: JSONObject
    private var cookie: String? = null
    private val handler = Handler(Looper.getMainLooper())
    private var started = false
    private var done = false
    private var retried = false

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
        }
        setContentView(view)

        val http = DefaultHttpDataSource.Factory()
            .setUserAgent("KinoriaTV")
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(30_000)
            .setReadTimeoutMs(60_000)
            .setDefaultRequestProperties(cookie?.let { mapOf("Cookie" to it) } ?: emptyMap())
        val p = ExoPlayer.Builder(this)
            .setMediaSourceFactory(DefaultMediaSourceFactory(http))
            .setSeekBackIncrementMs(10_000)
            .setSeekForwardIncrementMs(10_000)
            .setAudioAttributes(androidx.media3.common.AudioAttributes.DEFAULT, true)
            .build()
        // Langues préférées de la page (audio, sous-titres) ; sinon les pistes par défaut du fichier.
        val params = p.trackSelectionParameters.buildUpon()
        args.optString("audioLang").takeIf { it.isNotBlank() }?.let { params.setPreferredAudioLanguage(it) }
        args.optString("subtitleLang").takeIf { it.isNotBlank() && it != "off" }?.let { params.setPreferredTextLanguage(it) }
        p.trackSelectionParameters = params.build()

        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                if (state == Player.STATE_READY && !started) {
                    started = true
                    handler.postDelayed(tick, 15_000)
                }
                if (state == Player.STATE_ENDED) finishWith(JSONObject().put("ended", true))
            }

            override fun onPlayerError(error: PlaybackException) {
                // Réponse passagère du fournisseur (flux non reconnu, coupure réseau) : une seconde tentative avant
                // d'afficher l'erreur. Pas pour un refus explicite de Kinoria (connexion occupée…).
                val refused = error.cause is HttpDataSource.InvalidResponseCodeException
                val player = this@PlayerActivity.player
                if (!retried && !refused && player != null) {
                    retried = true
                    val at = player.currentPosition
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
        p.setMediaItem(MediaItem.fromUri(url))
        val start = args.optLong("startMs", 0)
        if (start > 0) p.seekTo(start)
        p.playWhenReady = true
        p.prepare()
        player = p

        val title = listOf(args.optString("title"), args.optString("subtitle")).filter { it.isNotBlank() }.joinToString(" · ")
        if (title.isNotBlank()) Toast.makeText(this, title, Toast.LENGTH_SHORT).show()
    }

    /** Message lisible : texte renvoyé par Kinoria (connexion occupée…), sinon l'erreur du lecteur. */
    private fun describe(e: PlaybackException): String {
        val cause = e.cause
        if (cause is HttpDataSource.InvalidResponseCodeException) {
            val body = String(cause.responseBody).trim()
            return body.ifBlank { "Erreur du serveur (HTTP ${cause.responseCode})." }
        }
        if (cause is HttpDataSource.HttpDataSourceException) return "Le serveur Kinoria ne répond pas."
        return "Lecture impossible : ${e.errorCodeName}"
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val p = player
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

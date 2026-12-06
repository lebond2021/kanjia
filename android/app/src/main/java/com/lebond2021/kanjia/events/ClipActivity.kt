package com.lebond2021.kanjia.events

import android.app.Activity
import android.os.Bundle
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.TextView
import androidx.media3.common.MediaItem
import androidx.media3.common.Player
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.ui.PlayerView
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.data.Urls

/**
 * Plays one event clip. The clip is a plain MP4 served by /api/events/{id}/clip,
 * but it needs the session token, so it goes through the same data source
 * factory the live tiles use.
 */
class ClipActivity : Activity() {

    private var player: ExoPlayer? = null
    private var view: PlayerView? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Prefs.init(this)
        val id = intent.getLongExtra("id", 0)
        val title = intent.getStringExtra("title").orEmpty()
        if (id <= 0 || Prefs.server.isEmpty() || Prefs.token.isEmpty()) {
            finish()
            return
        }

        val root = FrameLayout(this).apply { setBackgroundColor(getColor(R.color.bg)) }
        val pv = PlayerView(this).apply {
            useController = true
            setShowNextButton(false)
            setShowPreviousButton(false)
        }
        root.addView(pv, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)

        val caption = TextView(this).apply {
            text = title
            setTextColor(getColor(R.color.text))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            setPadding(dp(20), dp(12), dp(20), dp(12))
        }
        root.addView(caption, FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { gravity = Gravity.TOP or Gravity.START })
        setContentView(root)
        view = pv

        val dataSource = DefaultHttpDataSource.Factory()
            .setDefaultRequestProperties(mapOf("Authorization" to "Bearer ${Prefs.token}"))
            .setUserAgent("kanjia-android/1.0")
            .setConnectTimeoutMs(8_000)
            .setReadTimeoutMs(30_000)

        val p = ExoPlayer.Builder(this).build()
        player = p
        pv.player = p
        val url = Urls.normalize(Prefs.server) + "/api/events/$id/clip"
        p.setMediaSource(ProgressiveMediaSource.Factory(dataSource).createMediaSource(MediaItem.fromUri(url)))
        p.prepare()
        p.playWhenReady = true
        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                if (state == Player.STATE_ENDED) p.seekTo(0)
            }
        })
    }

    override fun onStart() {
        super.onStart()
        player?.playWhenReady = true
    }

    override fun onStop() {
        player?.playWhenReady = false
        super.onStop()
    }

    override fun onDestroy() {
        view?.player = null
        player?.release()
        player = null
        super.onDestroy()
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
}

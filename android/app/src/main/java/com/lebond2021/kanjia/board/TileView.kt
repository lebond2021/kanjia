package com.lebond2021.kanjia.board

import android.content.Context
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.widget.FrameLayout
import android.widget.TextView
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.hls.HlsMediaSource
import androidx.media3.ui.PlayerView
import com.lebond2021.kanjia.R

/**
 * One camera in the wall: a PlayerView, the lens name, and a state badge.
 * Playback is owned here so a tile can be moved between the grid and the
 * full-screen host without recreating the player.
 */
class TileView(context: Context) : FrameLayout(context) {

    val playerView = PlayerView(context)
    private val nameView = TextView(context)
    private val stateView = TextView(context)
    private val idle = TextView(context)
    private val soundView = TextView(context)

    /** True once the stream announces an audio track; a camera without a mic never will. */
    var hasAudio: Boolean = false
        private set

    var lensId: String = ""
        private set
    var lensName: String = ""
        private set
    var player: ExoPlayer? = null
        private set
    var onExpand: ((TileView) -> Unit)? = null
    var onPlaybackError: ((TileView) -> Unit)? = null
    var onReady: ((TileView) -> Unit)? = null

    private var listening: Player.Listener? = null

    // A tile that never reaches STATE_READY is stuck, not slow: the server only
    // waits six seconds for a keyframe. Watch it and hand it to the retry loop.
    private val handler = android.os.Handler(android.os.Looper.getMainLooper())
    private var watch: Runnable? = null

    private fun armWatch() {
        disarmWatch()
        val r = Runnable {
            if (player?.playbackState != Player.STATE_READY) {
                setState("重连中…", R.color.bad)
                onPlaybackError?.invoke(this)
            }
        }
        watch = r
        handler.postDelayed(r, 15_000)
    }

    private fun disarmWatch() {
        watch?.let { handler.removeCallbacks(it) }
        watch = null
    }

    init {
        setBackgroundColor(context.getColor(R.color.tile))
        outlineProvider = null

        playerView.useController = false
        playerView.setShutterBackgroundColor(context.getColor(R.color.tile))
        playerView.setKeepContentOnPlayerReset(true)
        addView(playerView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))

        idle.text = "等待画面"
        idle.setTextColor(context.getColor(R.color.dim))
        idle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
        idle.gravity = Gravity.CENTER
        addView(idle, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))

        nameView.setTextColor(Color.WHITE)
        nameView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
        nameView.setTypeface(nameView.typeface, Typeface.BOLD)
        nameView.setShadowLayer(6f, 0f, 1f, Color.BLACK)
        nameView.setPadding(dp(10), dp(6), dp(10), dp(6))
        addView(
            nameView,
            LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.BOTTOM or Gravity.START
                marginStart = dp(8)
                bottomMargin = dp(8)
            }
        )

        stateView.setTextColor(context.getColor(R.color.dim))
        stateView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
        stateView.setShadowLayer(6f, 0f, 1f, Color.BLACK)
        stateView.setPadding(dp(10), dp(4), dp(10), dp(4))
        addView(
            stateView,
            LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.TOP or Gravity.END
                marginEnd = dp(8)
                topMargin = dp(8)
            }
        )

        // A small speaker on the tiles that actually carry sound. Without it
        // there is no way to tell a muted camera from a deaf one.
        soundView.text = "\uD83D\uDD0A"
        soundView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
        soundView.setShadowLayer(6f, 0f, 1f, Color.BLACK)
        soundView.visibility = View.GONE
        addView(
            soundView,
            LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.TOP or Gravity.START
                marginStart = dp(10)
                topMargin = dp(8)
            }
        )

        isFocusable = true
        // Touch input puts the window in touch mode, where plain focusable views
        // cannot hold focus. A TV remote and a finger should both work.
        isFocusableInTouchMode = true
        isClickable = true
        // The tile is the focus stop, not the PlayerView inside it.
        descendantFocusability = FOCUS_BLOCK_DESCENDANTS
        playerView.isFocusable = false
        setOnClickListener { onExpand?.invoke(this) }
        onFocusChangeListener = OnFocusChangeListener { _, has ->
            background = GradientDrawable().apply {
                cornerRadius = dp(6).toFloat()
                setColor(context.getColor(R.color.tile))
                setStroke(dp(if (has) 3 else 1), context.getColor(if (has) R.color.accent else R.color.bg))
            }
        }
        background = GradientDrawable().apply {
            cornerRadius = dp(6).toFloat()
            setColor(context.getColor(R.color.tile))
            setStroke(dp(1), context.getColor(R.color.bg))
        }
    }

    fun bind(id: String, name: String) {
        lensId = id
        lensName = name
        nameView.text = name
        hasAudio = false
        soundView.visibility = View.GONE
    }

    fun setState(text: String, colorRes: Int) {
        stateView.text = text
        stateView.setTextColor(context.getColor(colorRes))
    }

    fun play(url: String, token: String, muted: Boolean) {
        stop()
        idle.visibility = View.GONE
        setState("连接中…", R.color.warn)
        val headers = mapOf("Authorization" to "Bearer $token")
        val source = DefaultHttpDataSource.Factory()
            .setDefaultRequestProperties(headers)
            .setConnectTimeoutMs(8_000)
            .setReadTimeoutMs(30_000)
            .setAllowCrossProtocolRedirects(true)
            .setUserAgent("kanjia-android/1.0")
        val media = HlsMediaSource.Factory(source)
            .setAllowChunklessPreparation(true)
            .createMediaSource(MediaItem.fromUri(url))

        val p = ExoPlayer.Builder(context).build()
        p.volume = if (muted) 0f else 1f
        p.playWhenReady = true
        p.setMediaSource(media)
        val listener = object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                when (state) {
                    Player.STATE_READY -> {
                        disarmWatch()
                        setState("直播", R.color.ok)
                        onReady?.invoke(this@TileView)
                    }
                    Player.STATE_BUFFERING -> setState("缓冲…", R.color.warn)
                    Player.STATE_ENDED -> onPlaybackError?.invoke(this@TileView)
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                setState("重连中…", R.color.bad)
                onPlaybackError?.invoke(this@TileView)
            }

            // The HLS playlist only lists an audio track when the camera has a
            // mic, so this is the honest signal -- not the mute switch.
            override fun onTracksChanged(tracks: Tracks) {
                val audio = tracks.groups.any { g ->
                    g.type == C.TRACK_TYPE_AUDIO && g.isSupported
                }
                if (audio == hasAudio) return
                hasAudio = audio
                soundView.visibility = if (audio) View.VISIBLE else View.GONE
            }
        }
        p.addListener(listener)
        listening = listener
        playerView.player = p
        player = p
        p.prepare()
        armWatch()
    }

    fun setMuted(muted: Boolean) {
        player?.volume = if (muted) 0f else 1f
    }

    fun stop() {
        disarmWatch()
        player?.let { p ->
            listening?.let { p.removeListener(it) }
            p.stop()
            p.release()
        }
        listening = null
        player = null
        playerView.player = null
    }

    fun showIdle(text: String) {
        idle.text = text
        idle.visibility = View.VISIBLE
        setState("", R.color.dim)
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
}

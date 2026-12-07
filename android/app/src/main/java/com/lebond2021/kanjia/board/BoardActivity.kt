package com.lebond2021.kanjia.board

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowManager
import android.widget.Button
import android.widget.CheckBox
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.RadioButton
import android.widget.RadioGroup
import android.widget.TextView
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.data.Api
import com.lebond2021.kanjia.data.ApiException
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.data.Urls
import com.lebond2021.kanjia.events.EventsActivity
import com.lebond2021.kanjia.login.LoginActivity
import com.lebond2021.kanjia.service.EventService
import org.json.JSONArray
import java.util.concurrent.Executors

private data class Lens(val id: String, val name: String)

class BoardActivity : Activity() {

    private val io = Executors.newSingleThreadExecutor()
    private val handler = Handler(Looper.getMainLooper())
    private val tiles = mutableListOf<TileView>()
    private val bound = mutableListOf<Lens>()
    private val retries = mutableMapOf<String, Int>()
    private val pending = mutableSetOf<String>()

    private lateinit var server: String
    private lateinit var token: String
    private lateinit var root: FrameLayout
    private lateinit var topBar: LinearLayout
    private lateinit var grid: LinearLayout
    private lateinit var fullHost: FrameLayout
    private lateinit var title: TextView
    private lateinit var soundBtn: Button
    private var expanded: TileView? = null
    private var expandedCell: FrameLayout? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Prefs.init(this)
        server = Prefs.server
        token = Prefs.token
        if (server.isEmpty() || token.isEmpty()) {
            toLogin()
            return
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        setContentView(build())
        askNotifications()
        if (Prefs.watch) EventService.start(this)
        loadLenses()
    }

    // Android 13+ needs an explicit grant before a notification is visible. The
    // stream still runs without it; it just cannot tell the user anything.
    private fun askNotifications() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        if (checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) ==
            android.content.pm.PackageManager.PERMISSION_GRANTED
        ) return
        requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS), 41)
    }

    override fun onStart() {
        super.onStart()
        if (bound.isNotEmpty()) bound.forEachIndexed { i, lens -> tiles.getOrNull(i)?.let { start(it, lens) } }
    }

    // On a TV the window hands focus to the first focusable view it finds, which
    // is the toolbar button. Take it back once, then leave it to the user.
    private var focusSeeded = false

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus && !focusSeeded && bound.isNotEmpty()) {
            focusSeeded = true
            tiles.first().requestFocus()
        }
    }

    // Touch mode leaves nothing focused; the first D-pad press should land on a
    // tile, not on whichever toolbar button the framework picked first.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action == KeyEvent.ACTION_DOWN && currentFocus == null && bound.isNotEmpty()) {
            when (event.keyCode) {
                KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN,
                KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT,
                KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER ->
                    tiles.first().requestFocus()
            }
        }
        return super.dispatchKeyEvent(event)
    }

    override fun onStop() {
        if (!isFinishing) {
            handler.removeCallbacksAndMessages(null)
            pending.clear()
            tiles.forEach { it.stop() }
        }
        super.onStop()
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        tiles.forEach { it.stop() }
        io.shutdownNow()
        super.onDestroy()
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK && expanded != null) {
            collapse()
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    // ---- layout -----------------------------------------------------------

    private fun build(): View {
        root = FrameLayout(this).apply { setBackgroundColor(getColor(R.color.bg)) }

        val column = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }

        topBar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(16), dp(8), dp(16), dp(8))
            setBackgroundColor(getColor(R.color.bg))
        }
        title = TextView(this).apply {
            text = "看家"
            setTextColor(getColor(R.color.text))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 18f)
            setTypeface(typeface, Typeface.BOLD)
        }
        topBar.addView(title, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        soundBtn = barButton("静音") { toggleSound() }
        topBar.addView(soundBtn)
        topBar.addView(barButton("事件") {
            startActivity(Intent(this, EventsActivity::class.java))
        })
        topBar.addView(barButton("刷新") { loadLenses() })
        topBar.addView(barButton("设置") { openSettings() })
        column.addView(topBar)

        grid = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(6), 0, dp(6), dp(6))
        }
        for (r in 0 until 2) {
            val row = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
            for (c in 0 until 2) {
                val cell = FrameLayout(this).apply {
                    layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, 1f).apply {
                        setMargins(dp(4), dp(4), dp(4), dp(4))
                    }
                }
                val tile = TileView(this)
                tile.bind("", "")
                tile.onExpand = { toggleFullscreen(it) }
                tile.onPlaybackError = { scheduleRetry(it) }
                tile.onReady = { retries.remove(it.lensId); pending.remove(it.lensId) }
                cell.addView(tile, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
                row.addView(cell)
                tiles.add(tile)
            }
            grid.addView(row, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f))
        }
        column.addView(grid, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f))

        root.addView(column, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)

        fullHost = FrameLayout(this).apply {
            visibility = View.GONE
            setBackgroundColor(getColor(R.color.bg))
        }
        root.addView(fullHost, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        return root
    }

    private fun barButton(label: String, onClick: () -> Unit): Button =
        Button(this).apply {
            text = label
            isAllCaps = false
            setTextColor(getColor(R.color.text))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            background = GradientDrawable().apply {
                cornerRadius = dp(8).toFloat()
                setColor(getColor(R.color.tile))
                setStroke(dp(1), getColor(R.color.dim))
            }
            minWidth = 0
            minimumWidth = 0
            setPadding(dp(14), dp(4), dp(14), dp(4))
            setOnClickListener { onClick() }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, dp(36)
            ).apply { marginStart = dp(8) }
        }

    // ---- data -------------------------------------------------------------

    private fun loadLenses() {
        title.text = "看家 · 正在读取镜头"
        io.execute {
            try {
                val res = Api(server, token).get("/api/cameras")
                val lenses = parseLenses(res)
                runOnUiThread { bind(lenses) }
            } catch (e: ApiException) {
                runOnUiThread {
                    if (e.status == 401) {
                        Prefs.clearSession()
                        toLogin()
                    } else {
                        title.text = "读取镜头失败：${e.message}"
                    }
                }
            } catch (t: Throwable) {
                runOnUiThread { title.text = "连不上 $server（${t.message ?: "网络错误"}）" }
            }
        }
    }

    private fun parseLenses(res: org.json.JSONObject): List<Lens> {
        val out = ArrayList<Lens>()
        val cams: JSONArray = res.optJSONArray("cameras") ?: return out
        for (i in 0 until cams.length()) {
            val cam = cams.optJSONObject(i) ?: continue
            val lenses = cam.optJSONArray("lenses") ?: continue
            for (j in 0 until lenses.length()) {
                val l = lenses.optJSONObject(j) ?: continue
                if (!l.optBoolean("enabled", true)) continue
                val id = l.optString("id")
                if (id.isEmpty()) continue
                out.add(Lens(id, l.optString("name", id)))
            }
        }
        return out
    }

    private fun bind(lenses: List<Lens>) {
        bound.clear()
        bound.addAll(lenses.take(tiles.size))
        title.text = "看家 · ${bound.size} 路 · $server"
        tiles.forEachIndexed { i, tile ->
            val lens = bound.getOrNull(i)
            if (lens == null) {
                tile.bind("", "")
                tile.showIdle("没有镜头")
                tile.isFocusable = false
            } else {
                tile.bind(lens.id, lens.name)
                tile.isFocusable = true
                start(tile, lens)
            }
        }
        if (bound.isNotEmpty()) grid.postDelayed({ tiles.first().requestFocus() }, 300)
        applySound()
    }

    // A wall of four live streams all playing their own microphone is an echo
    // chamber, and four audio decoders on a TV box is real work for nothing.
    // The grid stays silent; only the stream you are actually watching makes
    // sound, and only when the switch is on.
    private fun applySound() {
        val on = !Prefs.muted
        tiles.forEach { t -> t.setMuted(!(on && t === expanded)) }
        soundBtn.text = if (on) "🔊 有声" else "🔇 静音"
    }

    private fun toggleSound() {
        Prefs.muted = !Prefs.muted
        applySound()
    }

    private fun start(tile: TileView, lens: Lens) {
        val url = when {
            // negative height is the "auto" rung: hand the ladder to ExoPlayer
            // and let it switch variants on measured bandwidth
            Prefs.height < 0 -> Urls.master(server, lens.id)
            else -> Urls.hls(server, lens.id, Prefs.height)
        }
        tile.play(url, token, muted = true)
        applySound()
    }

    private fun restartAll() {
        bound.forEachIndexed { i, lens -> tiles.getOrNull(i)?.let { start(it, lens) } }
    }

    private fun scheduleRetry(tile: TileView) {
        val id = tile.lensId
        if (id.isEmpty() || !pending.add(id)) return
        val n = (retries[id] ?: 0) + 1
        retries[id] = n
        val delay = if (n <= 4) 1000L shl (n - 1) else 15_000L
        if (n <= 4) tile.setState("重连中…（$n）", R.color.bad) else tile.setState("离线，稍后重试", R.color.bad)
        handler.postDelayed({
            pending.remove(id)
            val lens = bound.firstOrNull { it.id == id } ?: return@postDelayed
            tiles.firstOrNull { it.lensId == id }?.let { start(it, lens) }
        }, delay)
    }

    // ---- fullscreen -------------------------------------------------------

    private fun toggleFullscreen(tile: TileView) {
        if (tile.lensId.isEmpty()) return
        if (expanded === tile) {
            collapse()
            return
        }
        collapse()
        val cell = tile.parent as? FrameLayout ?: return
        expandedCell = cell
        cell.removeView(tile)
        fullHost.addView(tile, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        fullHost.visibility = View.VISIBLE
        topBar.visibility = View.GONE
        expanded = tile
        hideSystemBars()
        applySound()
        tile.requestFocus()
    }

    private fun collapse() {
        val tile = expanded ?: return
        fullHost.removeView(tile)
        expandedCell?.addView(tile, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        fullHost.visibility = View.GONE
        topBar.visibility = View.VISIBLE
        expanded = null
        expandedCell = null
        showSystemBars()
        applySound()
        tile.requestFocus()
    }

    @Suppress("DEPRECATION")
    private fun hideSystemBars() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.insetsController?.hide(WindowInsets.Type.systemBars())
        } else {
            window.decorView.systemUiVisibility = (View.SYSTEM_UI_FLAG_FULLSCREEN
                or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY)
        }
    }

    @Suppress("DEPRECATION")
    private fun showSystemBars() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.insetsController?.show(WindowInsets.Type.systemBars())
        } else {
            window.decorView.systemUiVisibility = View.SYSTEM_UI_FLAG_VISIBLE
        }
    }

    // ---- settings ---------------------------------------------------------

    private fun openSettings() {
        val heights = intArrayOf(-1, 720, 1080, 0)
        val labels = arrayOf(
            "自动（按网速切换 480/720/1080）",
            "720p（省流量）",
            "1080p",
            "原画直通（HEVC，需要设备支持）",
        )
        var pick = heights.indexOf(Prefs.height).let { if (it < 0) 1 else it }

        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(8), dp(20), dp(8))
        }
        val group = RadioGroup(this)
        labels.forEachIndexed { i, s ->
            group.addView(RadioButton(this).apply {
                id = 1000 + i
                text = s
                isChecked = i == pick
                setTextColor(getColor(R.color.text))
            })
        }
        group.setOnCheckedChangeListener { _, checkedId -> pick = checkedId - 1000 }
        box.addView(group)

        val mute = CheckBox(this).apply {
            text = "全屏时出声（宫格始终静音）"
            isChecked = !Prefs.muted
            setTextColor(getColor(R.color.text))
        }
        box.addView(mute)

        val watch = CheckBox(this).apply {
            text = "后台事件提醒（常驻一条通知）"
            isChecked = Prefs.watch
            setTextColor(getColor(R.color.text))
        }
        box.addView(watch)

        AlertDialog.Builder(this)
            .setTitle("播放设置")
            .setView(box)
            .setPositiveButton("应用") { _, _ ->
                Prefs.height = heights[pick]
                Prefs.muted = !mute.isChecked
                Prefs.watch = watch.isChecked
                if (watch.isChecked) EventService.start(this) else EventService.stop(this)
                restartAll()
                applySound()
            }
            .setNegativeButton("取消", null)
            .setNeutralButton("换服务器") { _, _ ->
                Prefs.clearSession()
                startActivity(Intent(this, com.lebond2021.kanjia.discover.DiscoverActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP))
                finish()
            }
            .show()
    }

    private fun toLogin() {
        startActivity(Intent(this, LoginActivity::class.java))
        finish()
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
}

